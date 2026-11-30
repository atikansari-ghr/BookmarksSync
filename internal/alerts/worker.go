package alerts

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/security"
)

// EventTemporaryLogin is the audit event for a temporary-password sign-in.
const EventTemporaryLogin = security.EventTemporaryLogin

// Audit events recorded by the access-policy API, its expiry loop and the GeoIP
// updater that raise alerts.
const (
	EventPolicyConfirmed  = "network_policy_confirmed"
	EventPolicyRolledBack = "network_policy_rolled_back"
	EventGeoIPFailed      = "geoip_update_failed"
)

const (
	auditBatch    = 200
	deliveryBatch = 20
)

// Run processes queued events, new audit rows and due deliveries until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(s.opts.PollInterval)
	defer ticker.Stop()
	for {
		s.Step(ctx)
		select {
		case <-ctx.Done():
			s.drain(context.WithoutCancel(ctx))
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// Step runs one round of work. Run calls it; tests call it directly.
func (s *Service) Step(ctx context.Context) {
	s.drain(ctx)
	for i := 0; i < 10; i++ { // bounded: at most 2000 audit rows per round
		n, err := s.processAudit(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Error("alerts: audit processing failed", "error", err.Error())
			}
			break
		}
		if n < auditBatch {
			break
		}
	}
	if err := s.deliverDue(ctx); err != nil && ctx.Err() == nil {
		s.log.Error("alerts: delivery failed", "error", err.Error())
	}
	if now := s.now(); now.Sub(s.lastCleanup) >= s.cleanupEvery {
		if err := s.cleanup(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("alerts: retention cleanup failed", "error", err.Error())
		} else {
			s.lastCleanup = now
		}
	}
}

func (s *Service) drain(ctx context.Context) {
	for {
		select {
		case ev := <-s.queue:
			if err := s.Emit(ctx, ev); err != nil {
				s.dropped.Add(1)
				s.log.Error("alerts: raise failed", "type", ev.Type, "error", err.Error())
			}
		default:
			return
		}
	}
}

type auditRow struct {
	id, actor, target  int64
	event, ip, country string
}

// processAudit turns new security audit rows into alerts. The cursor moves past each
// row once its alerts are written, so a crash repeats at most one row (and the
// cooldown folds that repeat).
func (s *Service) processAudit(ctx context.Context) (int, error) {
	var cursor int64
	if err := s.db.QueryRowContext(ctx, `SELECT last_audit_id FROM alert_cursor WHERE id=1`).Scan(&cursor); err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,event,COALESCE(actor_id,0),COALESCE(target_id,0),COALESCE(client_ip,''),COALESCE(country,'') FROM security_audit
		WHERE id>? ORDER BY id LIMIT ?`, cursor, auditBatch)
	if err != nil {
		return 0, err
	}
	var batch []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.id, &r.event, &r.actor, &r.target, &r.ip, &r.country); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, r)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if len(batch) == 0 {
		return 0, nil
	}
	for _, r := range batch {
		raised, err := s.handleAudit(ctx, r)
		if err != nil {
			return 0, err
		}
		if raised {
			if _, err := s.db.ExecContext(ctx, `UPDATE alert_cursor SET last_audit_id=? WHERE id=1`, r.id); err != nil {
				return 0, err
			}
		}
	}
	// Rows that raise nothing (failed sign-ins) are passed in one write.
	if _, err := s.db.ExecContext(ctx, `UPDATE alert_cursor SET last_audit_id=? WHERE id=1`, batch[len(batch)-1].id); err != nil {
		return 0, err
	}
	return len(batch), nil
}

func (s *Service) handleAudit(ctx context.Context, r auditRow) (bool, error) {
	country := ""
	if validCountry(r.country) {
		country = r.country
	}
	switch r.event {
	case security.EventIPBlocked:
		addr, failures, err := s.block(ctx, r.target)
		if err != nil || addr == "" {
			return false, err
		}
		return true, s.emitLogged(ctx, Event{Type: TypeFailedLoginBlock, Params: Params{IP: addr, Country: country, Count: failures}, DedupeKey: addr})
	case security.EventIPBlockCreated, security.EventIPUnblocked:
		addr, _, err := s.block(ctx, r.target)
		if err != nil || addr == "" {
			return false, err
		}
		action := "created"
		if r.event == security.EventIPUnblocked {
			action = "lifted"
		}
		return true, s.emitLogged(ctx, Event{Type: TypeIPBlockChanged, ActorID: r.actor, Params: Params{IP: addr, Action: action}, DedupeKey: action + ":" + addr})
	case security.EventSettingsUpdated:
		return true, s.emitLogged(ctx, Event{Type: TypeSecuritySettingsChanged, ActorID: r.actor})
	case EventTemporaryLogin:
		if r.target <= 0 {
			return false, nil
		}
		return true, s.emitLogged(ctx, Event{Type: TypeTemporaryAccessLogin, Params: Params{Account: r.target}, DedupeKey: "user:" + itoa(r.target)})
	case security.EventLoginSucceeded:
		return true, s.loginLocation(ctx, r, country)
	case EventPolicyConfirmed:
		return true, s.emitLogged(ctx, Event{Type: TypeAccessPolicyChanged, ActorID: r.actor, Params: Params{Action: "confirmed"}, DedupeKey: "audit:" + itoa(r.id)})
	case EventPolicyRolledBack:
		return true, s.emitLogged(ctx, Event{Type: TypeAccessPolicyChanged, Params: Params{Action: "rolled_back"}, DedupeKey: "audit:" + itoa(r.id)})
	case EventGeoIPFailed:
		trigger := "scheduled"
		if r.actor > 0 {
			trigger = "manual"
		}
		return true, s.emitLogged(ctx, Event{Type: TypeGeoIPUpdateFailed, Params: Params{Trigger: trigger}, DedupeKey: "geoip"})
	}
	return false, nil
}

// emitLogged raises an alert; invalid events are logged and skipped so one bad row
// cannot stall the cursor.
func (s *Service) emitLogged(ctx context.Context, ev Event) error {
	err := s.Emit(ctx, ev)
	if errors.Is(err, ErrInvalid) {
		s.log.Warn("alerts: skipped invalid alert", "type", ev.Type, "error", err.Error())
		return nil
	}
	return err
}

func (s *Service) block(ctx context.Context, id int64) (string, int, error) {
	if id <= 0 {
		return "", 0, nil
	}
	var addr string
	var failures int
	err := s.db.QueryRowContext(ctx, `SELECT address,failures FROM ip_blocks WHERE id=?`, id).Scan(&addr, &failures)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return addr, failures, err
}

// loginLocation records where a user signed in and raises new-country / new-address
// alerts. A user's first location of a kind is recorded silently: there is nothing
// to compare it with, and alerting would flood every account after an upgrade.
func (s *Service) loginLocation(ctx context.Context, r auditRow, country string) error {
	if r.actor <= 0 {
		return nil
	}
	ipKey := ""
	if ip, err := netip.ParseAddr(r.ip); err == nil {
		ipKey = security.AddressKey(ip)
	}
	newCountry, err := s.seen(ctx, r.actor, "country", country)
	if err != nil {
		return err
	}
	newIP, err := s.seen(ctx, r.actor, "ip", ipKey)
	if err != nil {
		return err
	}
	if newCountry {
		if err := s.emitLogged(ctx, Event{Type: TypeNewLoginCountry, UserID: r.actor, Params: Params{Country: country, IP: ipKey}, DedupeKey: country}); err != nil {
			return err
		}
	}
	if newIP {
		return s.emitLogged(ctx, Event{Type: TypeNewLoginIP, UserID: r.actor, Params: Params{IP: ipKey, Country: country}, DedupeKey: ipKey})
	}
	return nil
}

// seen records value and reports whether it is new for a user who already had at
// least one location of that kind.
func (s *Service) seen(ctx context.Context, userID int64, kind, value string) (bool, error) {
	if value == "" {
		return false, nil
	}
	now := s.now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE login_locations SET last_seen_at=? WHERE user_id=? AND kind=? AND value=?`, now, userID, kind, value)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return false, tx.Commit()
	}
	var prior int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM login_locations WHERE user_id=? AND kind=?`, userID, kind).Scan(&prior); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO login_locations(user_id,kind,value,first_seen_at,last_seen_at) VALUES (?,?,?,?,?)`, userID, kind, value, now, now); err != nil {
		return false, err
	}
	// Bound per-user history: keep the 200 most recently seen addresses.
	if kind == "ip" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM login_locations WHERE user_id=? AND kind='ip' AND value NOT IN
			(SELECT value FROM login_locations WHERE user_id=? AND kind='ip' ORDER BY last_seen_at DESC LIMIT 200)`, userID, userID); err != nil {
			return false, err
		}
	}
	return prior > 0, tx.Commit()
}

type delivery struct {
	id, userID int64
	alertType  string
	params     string
	channel    string
	attempts   int
	created    int64
}

// deliverDue sends due email/Telegram messages. Destinations are read at send time;
// failures retry with backoff up to the configured attempts.
func (s *Service) deliverDue(ctx context.Context) error {
	if s.sender == nil {
		return nil
	}
	st, err := s.settings(ctx, s.db)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,COALESCE(user_id,0),alert_type,params,channel,attempts,created_at FROM alert_deliveries
		WHERE status='pending' AND next_attempt_at<=? ORDER BY next_attempt_at,id LIMIT ?`, s.now().UnixMilli(), deliveryBatch)
	if err != nil {
		return err
	}
	var due []delivery
	for rows.Next() {
		var d delivery
		if err := rows.Scan(&d.id, &d.userID, &d.alertType, &d.params, &d.channel, &d.attempts, &d.created); err != nil {
			rows.Close()
			return err
		}
		due = append(due, d)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return nil
		}
		s.deliverOne(ctx, st, d)
	}
	return nil
}

func (s *Service) deliverOne(ctx context.Context, st Settings, d delivery) {
	finish := func(status, code string) {
		var c any
		if code != "" {
			c = code
		}
		if _, err := s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE alert_deliveries SET status=?,last_error=?,attempts=?,finished_at=? WHERE id=?`,
			status, c, d.attempts, s.now().UnixMilli(), d.id); err != nil {
			s.log.Error("alerts: delivery status write failed", "error", err.Error())
		}
	}
	subject, body := renderExternal(d.alertType, decodeParams(d.params), time.UnixMilli(d.created).UTC().Format(time.RFC3339))
	sendCtx, cancel := context.WithTimeout(ctx, s.opts.SendTimeout)
	defer cancel()
	var err error
	switch d.channel {
	case ChannelEmail, ChannelTelegram:
		dest, code, lerr := s.destination(ctx, d)
		if lerr != nil {
			s.log.Error("alerts: destination lookup failed", "error", lerr.Error())
			return // stays pending; retried next round
		}
		if code != "" {
			finish("skipped", code)
			return
		}
		err = s.sender.SendAlert(sendCtx, d.channel, dest, subject, body)
	default:
		err = s.sender.SendOperational(sendCtx, d.channel, subject, body)
	}
	d.attempts++
	switch {
	case err == nil:
		s.sent.Add(1)
		finish("sent", "")
	case s.opts.ProviderUnavailable(err):
		finish("skipped", "provider_unavailable")
	case d.attempts >= st.MaxAttempts:
		s.failed.Add(1)
		finish("failed", "provider_failed")
	default:
		next := s.now().Add(backoff(d.attempts)).UnixMilli()
		if _, uerr := s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE alert_deliveries SET attempts=?,next_attempt_at=?,last_error='provider_failed' WHERE id=?`, d.attempts, next, d.id); uerr != nil {
			s.log.Error("alerts: delivery retry write failed", "error", uerr.Error())
		}
	}
}

// destination returns the user's verified address for the channel, or a skip code
// when the account is inactive, the channel was removed or the user turned the
// channel off for this type after the alert was raised.
func (s *Service) destination(ctx context.Context, d delivery) (string, string, error) {
	var active int
	err := s.db.QueryRowContext(ctx, `SELECT active FROM users WHERE id=?`, d.userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || err == nil && active != 1 {
		return "", "inactive", nil
	}
	if err != nil {
		return "", "", err
	}
	var on int
	err = s.db.QueryRowContext(ctx, `SELECT CASE ? WHEN 'email' THEN email ELSE telegram END FROM alert_preferences WHERE user_id=? AND alert_type=?`, d.channel, d.userID, d.alertType).Scan(&on)
	if err == nil && on == 0 {
		return "", "disabled", nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	var dest string
	err = s.db.QueryRowContext(ctx, `SELECT destination FROM notification_channels WHERE user_id=? AND kind=?`, d.userID, d.channel).Scan(&dest)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "no_channel", nil
	}
	return dest, "", err
}

// backoff is 1, 4, 16, 64 minutes, capped at 2 hours.
func backoff(attempts int) time.Duration {
	d := time.Minute
	for i := 1; i < attempts; i++ {
		d *= 4
		if d >= 2*time.Hour {
			return 2 * time.Hour
		}
	}
	return d
}

// cleanup applies inbox retention and removes finished deliveries after 30 days.
func (s *Service) cleanup(ctx context.Context) error {
	st, err := s.settings(ctx, s.db)
	if err != nil {
		return err
	}
	now := s.now()
	cutoff := now.Add(-time.Duration(st.InboxRetentionDays) * 24 * time.Hour).UnixMilli()
	for {
		res, err := s.db.ExecContext(ctx, `DELETE FROM alerts WHERE id IN (SELECT id FROM alerts WHERE last_seen_at<? LIMIT 1000)`, cutoff)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n < 1000 {
			break
		}
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM alert_deliveries WHERE status<>'pending' AND created_at<?`, now.Add(-30*24*time.Hour).UnixMilli())
	return err
}

// DeliveryStats summarizes outbox state without recipients or message content.
type DeliveryStats struct {
	Pending int    `json:"pending"`
	Sent    int    `json:"sent"`
	Failed  int    `json:"failed"`
	Skipped int    `json:"skipped"`
	Dropped uint64 `json:"droppedSinceStart"`
	// ByChannel counts deliveries in the last 30 days per channel and status.
	ByChannel map[string]map[string]int `json:"byChannel"`
}

// Stats returns outbox counts for the last 30 days.
func (s *Service) Stats(ctx context.Context) (DeliveryStats, error) {
	out := DeliveryStats{Dropped: s.dropped.Load(), ByChannel: map[string]map[string]int{}}
	rows, err := s.db.QueryContext(ctx, `SELECT channel,status,COUNT(*) FROM alert_deliveries WHERE created_at>=? GROUP BY channel,status`, s.now().Add(-30*24*time.Hour).UnixMilli())
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var ch, status string
		var n int
		if err := rows.Scan(&ch, &status, &n); err != nil {
			return out, err
		}
		if out.ByChannel[ch] == nil {
			out.ByChannel[ch] = map[string]int{}
		}
		out.ByChannel[ch][status] = n
		switch status {
		case "pending":
			out.Pending += n
		case "sent":
			out.Sent += n
		case "failed":
			out.Failed += n
		case "skipped":
			out.Skipped += n
		}
	}
	return out, rows.Err()
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
