package alerts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"
)

var (
	// ErrInvalid reports invalid input; nothing was changed.
	ErrInvalid = errors.New("alerts: invalid request")
	// ErrNotFound reports a missing alert, or one owned by another account.
	ErrNotFound = errors.New("alerts: not found")
)

// Sender delivers rendered messages. *notifications.Service implements it.
type Sender interface {
	// SendAlert sends to a user's verified channel ("email" or "telegram").
	SendAlert(ctx context.Context, channel, destination, subject, body string) error
	// SendOperational sends to the administrator's operational recipient
	// ("ops_email" or "ops_telegram").
	SendOperational(ctx context.Context, channel, subject, body string) error
}

// Options configures New. Zero values take defaults.
type Options struct {
	Now    func() time.Time
	Logger *slog.Logger
	Sender Sender // nil: in-app only
	// ProviderUnavailable reports whether err means a provider is not configured, so
	// the delivery is skipped instead of retried.
	ProviderUnavailable func(error) bool
	// PollInterval is how often the audit trail and the outbox are checked when
	// nothing wakes the worker (default 5s).
	PollInterval time.Duration
	// SendTimeout bounds one provider call (default 20s).
	SendTimeout time.Duration
}

// Event is an alert to raise.
type Event struct {
	Type   string
	UserID int64 // required for user-audience types
	// ActorID is the administrator whose action caused the event; types marked
	// ExcludeActor do not alert them.
	ActorID int64
	Params  Params
	// DedupeKey groups repeats within the cooldown into one alert (optional).
	DedupeKey string
}

// Service is safe for concurrent use. Run must be started for audit-derived alerts,
// queued alerts and email/Telegram delivery.
type Service struct {
	db     *sql.DB
	now    func() time.Time
	log    *slog.Logger
	sender Sender
	opts   Options
	queue  chan Event
	wake   chan struct{}

	dropped      atomic.Uint64
	sent         atomic.Uint64
	failed       atomic.Uint64
	lastCleanup  time.Time
	cleanupEvery time.Duration
}

// New returns a Service using db (migrated to version 0019 or later).
func New(db *sql.DB, opts Options) (*Service, error) {
	if db == nil {
		return nil, errors.New("alerts: database is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 5 * time.Second
	}
	if opts.SendTimeout <= 0 {
		opts.SendTimeout = 20 * time.Second
	}
	if opts.ProviderUnavailable == nil {
		opts.ProviderUnavailable = func(error) bool { return false }
	}
	return &Service{db: db, now: opts.Now, log: opts.Logger, sender: opts.Sender, opts: opts,
		queue: make(chan Event, 256), wake: make(chan struct{}, 1), cleanupEvery: time.Hour}, nil
}

// Settings are the administrator alert settings.
type Settings struct {
	InboxRetentionDays int `json:"inboxRetentionDays"`
	CooldownMinutes    int `json:"cooldownMinutes"`
	MaxAttempts        int `json:"maxAttempts"`
}

// DefaultSettings are the built-in settings.
func DefaultSettings() Settings {
	return Settings{InboxRetentionDays: 90, CooldownMinutes: 30, MaxAttempts: 5}
}

// Validate mirrors the database CHECK constraints.
func (s Settings) Validate() error {
	switch {
	case s.InboxRetentionDays < 1 || s.InboxRetentionDays > 3650:
		return fmt.Errorf("%w: inboxRetentionDays must be 1-3650", ErrInvalid)
	case s.CooldownMinutes < 0 || s.CooldownMinutes > 1440:
		return fmt.Errorf("%w: cooldownMinutes must be 0-1440", ErrInvalid)
	case s.MaxAttempts < 1 || s.MaxAttempts > 10:
		return fmt.Errorf("%w: maxAttempts must be 1-10", ErrInvalid)
	}
	return nil
}

// TypeSettings is one type's administrator configuration.
type TypeSettings struct {
	Type         string `json:"type"`
	Audience     string `json:"audience"`
	Severity     string `json:"severity"`
	OpsAvailable bool   `json:"opsAvailable"`
	Defaults
}

// AdminSettings is the full administrator view.
type AdminSettings struct {
	Settings
	Types []TypeSettings `json:"types"`
}

// TypeUpdate changes one type's administrator defaults.
type TypeUpdate struct {
	Type string `json:"type"`
	Defaults
}

func (s *Service) settings(ctx context.Context, q queryer) (Settings, error) {
	st := DefaultSettings()
	err := q.QueryRowContext(ctx, `SELECT inbox_retention_days,cooldown_minutes,max_attempts FROM alert_settings WHERE id=1`).
		Scan(&st.InboxRetentionDays, &st.CooldownMinutes, &st.MaxAttempts)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(), nil
	}
	return st, err
}

func (s *Service) typeDefaults(ctx context.Context, q queryer) (map[string]Defaults, error) {
	out := make(map[string]Defaults, len(catalog))
	for _, d := range catalog {
		out[d.Type] = d.Defaults
	}
	rows, err := q.QueryContext(ctx, `SELECT alert_type,enabled,in_app,email,telegram,ops FROM alert_type_defaults`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		var en, ia, em, tg, ops int
		if err := rows.Scan(&t, &en, &ia, &em, &tg, &ops); err != nil {
			return nil, err
		}
		if d, ok := byType[t]; ok {
			out[t] = Defaults{Enabled: en == 1, InApp: ia == 1, Email: em == 1, Telegram: tg == 1, Ops: ops == 1 && d.OpsAllowed}
		}
	}
	return out, rows.Err()
}

// AdminSettings returns the settings and every type's defaults.
func (s *Service) AdminSettings(ctx context.Context) (AdminSettings, error) {
	st, err := s.settings(ctx, s.db)
	if err != nil {
		return AdminSettings{}, err
	}
	defs, err := s.typeDefaults(ctx, s.db)
	if err != nil {
		return AdminSettings{}, err
	}
	out := AdminSettings{Settings: st, Types: make([]TypeSettings, 0, len(catalog))}
	for _, d := range catalog {
		out.Types = append(out.Types, TypeSettings{Type: d.Type, Audience: d.Audience, Severity: d.Severity, OpsAvailable: d.OpsAllowed, Defaults: defs[d.Type]})
	}
	return out, nil
}

// UpdateAdminSettings stores settings and the listed types' defaults in one
// transaction. Types not listed keep their configuration.
func (s *Service) UpdateAdminSettings(ctx context.Context, st Settings, types []TypeUpdate) (AdminSettings, error) {
	if err := st.Validate(); err != nil {
		return AdminSettings{}, err
	}
	seen := map[string]bool{}
	for _, u := range types {
		d, ok := byType[u.Type]
		if !ok || seen[u.Type] {
			return AdminSettings{}, fmt.Errorf("%w: unknown or repeated alert type", ErrInvalid)
		}
		if u.Ops && !d.OpsAllowed {
			return AdminSettings{}, fmt.Errorf("%w: %s cannot be sent to operational recipients", ErrInvalid, u.Type)
		}
		seen[u.Type] = true
	}
	now := s.now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AdminSettings{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO alert_settings(id,inbox_retention_days,cooldown_minutes,max_attempts,updated_at) VALUES (1,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET inbox_retention_days=excluded.inbox_retention_days,cooldown_minutes=excluded.cooldown_minutes,max_attempts=excluded.max_attempts,updated_at=excluded.updated_at`,
		st.InboxRetentionDays, st.CooldownMinutes, st.MaxAttempts, now); err != nil {
		return AdminSettings{}, err
	}
	for _, u := range types {
		if _, err := tx.ExecContext(ctx, `INSERT INTO alert_type_defaults(alert_type,enabled,in_app,email,telegram,ops,updated_at) VALUES (?,?,?,?,?,?,?)
			ON CONFLICT(alert_type) DO UPDATE SET enabled=excluded.enabled,in_app=excluded.in_app,email=excluded.email,telegram=excluded.telegram,ops=excluded.ops,updated_at=excluded.updated_at`,
			u.Type, b2i(u.Enabled), b2i(u.InApp), b2i(u.Email), b2i(u.Telegram), b2i(u.Ops), now); err != nil {
			return AdminSettings{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return AdminSettings{}, err
	}
	return s.AdminSettings(ctx)
}

// Preference is one type as a user sees it.
type Preference struct {
	Type     string `json:"type"`
	Audience string `json:"audience"`
	Severity string `json:"severity"`
	// Available is false when an administrator turned the type off.
	Available bool `json:"available"`
	// Custom is true when the user changed this type; otherwise the values are the
	// administrator defaults.
	Custom   bool `json:"custom"`
	InApp    bool `json:"inApp"`
	Email    bool `json:"email"`
	Telegram bool `json:"telegram"`
}

// PreferenceUpdate sets one type's channels for the signed-in user.
type PreferenceUpdate struct {
	Type     string `json:"type"`
	InApp    bool   `json:"inApp"`
	Email    bool   `json:"email"`
	Telegram bool   `json:"telegram"`
}

type channelPrefs struct{ inApp, email, telegram bool }

func visible(d *Def, isAdmin bool) bool { return d.Audience == AudienceUser || isAdmin }

// Preferences lists the types visible to the user (administrator types only for
// administrators) with the effective channels.
func (s *Service) Preferences(ctx context.Context, userID int64, isAdmin bool) ([]Preference, error) {
	defs, err := s.typeDefaults(ctx, s.db)
	if err != nil {
		return nil, err
	}
	custom, err := s.userPrefs(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	out := []Preference{}
	for i := range catalog {
		d := &catalog[i]
		if !visible(d, isAdmin) {
			continue
		}
		def := defs[d.Type]
		p := Preference{Type: d.Type, Audience: d.Audience, Severity: d.Severity, Available: def.Enabled, InApp: def.InApp, Email: def.Email, Telegram: def.Telegram}
		if c, ok := custom[d.Type]; ok {
			p.Custom, p.InApp, p.Email, p.Telegram = true, c.inApp, c.email, c.telegram
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Service) userPrefs(ctx context.Context, q queryer, userID int64) (map[string]channelPrefs, error) {
	rows, err := q.QueryContext(ctx, `SELECT alert_type,in_app,email,telegram FROM alert_preferences WHERE user_id=?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]channelPrefs{}
	for rows.Next() {
		var t string
		var ia, em, tg int
		if err := rows.Scan(&t, &ia, &em, &tg); err != nil {
			return nil, err
		}
		out[t] = channelPrefs{ia == 1, em == 1, tg == 1}
	}
	return out, rows.Err()
}

// SetPreferences stores the user's choices for the listed types.
func (s *Service) SetPreferences(ctx context.Context, userID int64, isAdmin bool, updates []PreferenceUpdate) error {
	if userID <= 0 || len(updates) == 0 || len(updates) > len(catalog) {
		return fmt.Errorf("%w: preferences are required", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, u := range updates {
		d, ok := byType[u.Type]
		if !ok || seen[u.Type] || !visible(d, isAdmin) {
			return fmt.Errorf("%w: unknown or repeated alert type", ErrInvalid)
		}
		seen[u.Type] = true
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, u := range updates {
		if _, err := tx.ExecContext(ctx, `INSERT INTO alert_preferences(user_id,alert_type,in_app,email,telegram) VALUES (?,?,?,?,?)
			ON CONFLICT(user_id,alert_type) DO UPDATE SET in_app=excluded.in_app,email=excluded.email,telegram=excluded.telegram`,
			userID, u.Type, b2i(u.InApp), b2i(u.Email), b2i(u.Telegram)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SyncLegacyPreferences mirrors the older "security alerts" and "sharing alerts"
// switches onto the email and Telegram choices of the matching alert types, keeping
// their in-app choice.
func (s *Service) SyncLegacyPreferences(ctx context.Context, userID int64, security, sharing bool) error {
	for t, on := range map[string]bool{TypeAccountSecurity: security, TypeSharing: sharing} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO alert_preferences(user_id,alert_type,in_app,email,telegram) VALUES (?,?,1,?,?)
			ON CONFLICT(user_id,alert_type) DO UPDATE SET email=excluded.email,telegram=excluded.telegram`, userID, t, b2i(on), b2i(on)); err != nil {
			return err
		}
	}
	return nil
}

// Queue raises an alert asynchronously. Callers use it after their own change is
// committed; it never blocks and drops (counted) only when the bounded queue is full.
func (s *Service) Queue(ev Event) bool {
	if s == nil {
		return false
	}
	if _, ok := byType[ev.Type]; !ok || ev.Params.Validate() != nil {
		return false
	}
	select {
	case s.queue <- ev:
		s.signal()
		return true
	default:
		s.dropped.Add(1)
		return false
	}
}

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Emit raises an alert synchronously: it writes in-app alerts and queues email and
// Telegram deliveries for every recipient in one transaction. Repeats with the same
// type and dedupe key within the cooldown are folded into the existing alert and send
// nothing new.
func (s *Service) Emit(ctx context.Context, ev Event) error {
	d, ok := byType[ev.Type]
	if !ok {
		return fmt.Errorf("%w: unknown alert type", ErrInvalid)
	}
	if err := ev.Params.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(ev.DedupeKey) > 80 {
		return fmt.Errorf("%w: dedupe key too long", ErrInvalid)
	}
	if d.Audience == AudienceUser && ev.UserID <= 0 {
		return fmt.Errorf("%w: user id required", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := s.settings(ctx, tx)
	if err != nil {
		return err
	}
	defs, err := s.typeDefaults(ctx, tx)
	if err != nil {
		return err
	}
	def := defs[d.Type]
	if !def.Enabled {
		return nil
	}
	recipients, err := s.recipients(ctx, tx, d, ev)
	if err != nil {
		return err
	}
	now := s.now()
	nowMs := now.UnixMilli()
	since := now.Add(-time.Duration(st.CooldownMinutes) * time.Minute).UnixMilli()
	params := ev.Params.encode()
	queued := false
	for _, uid := range recipients {
		prefs, err := s.userPrefs(ctx, tx, uid)
		if err != nil {
			return err
		}
		cp := channelPrefs{def.InApp, def.Email, def.Telegram}
		if c, ok := prefs[d.Type]; ok {
			cp = c
		}
		if !cp.inApp && !cp.email && !cp.telegram {
			continue
		}
		if st.CooldownMinutes > 0 {
			res, err := tx.ExecContext(ctx, `UPDATE alerts SET occurrences=occurrences+1,last_seen_at=?,read_at=NULL
				WHERE id=(SELECT id FROM alerts WHERE user_id=? AND alert_type=? AND dedupe_key=? AND last_seen_at>=? ORDER BY id DESC LIMIT 1)`,
				nowMs, uid, d.Type, ev.DedupeKey, since)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				continue
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO alerts(user_id,alert_type,severity,dedupe_key,params,in_app,created_at,last_seen_at) VALUES (?,?,?,?,?,?,?,?)`,
			uid, d.Type, d.Severity, ev.DedupeKey, params, b2i(cp.inApp), nowMs, nowMs)
		if err != nil {
			return err
		}
		alertID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for channel, on := range map[string]bool{ChannelEmail: cp.email, ChannelTelegram: cp.telegram} {
			if !on || s.sender == nil {
				continue
			}
			var verified int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM notification_channels WHERE user_id=? AND kind=?`, uid, channel).Scan(&verified); err != nil {
				return err
			}
			if verified == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO alert_deliveries(alert_id,user_id,alert_type,dedupe_key,params,channel,status,next_attempt_at,created_at) VALUES (?,?,?,?,?,?,'pending',?,?)`,
				alertID, uid, d.Type, ev.DedupeKey, params, channel, nowMs, nowMs); err != nil {
				return err
			}
			queued = true
		}
	}
	if def.Ops && d.OpsAllowed && s.sender != nil {
		var recent int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM alert_deliveries WHERE user_id IS NULL AND alert_type=? AND dedupe_key=? AND created_at>=?`,
			d.Type, ev.DedupeKey, since).Scan(&recent); err != nil {
			return err
		}
		if recent == 0 || st.CooldownMinutes == 0 {
			for _, channel := range []string{"ops_email", "ops_telegram"} {
				if _, err := tx.ExecContext(ctx, `INSERT INTO alert_deliveries(alert_id,user_id,alert_type,dedupe_key,params,channel,status,next_attempt_at,created_at) VALUES (NULL,NULL,?,?,?,?,'pending',?,?)`,
					d.Type, ev.DedupeKey, params, channel, nowMs, nowMs); err != nil {
					return err
				}
			}
			queued = true
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if queued {
		s.signal()
	}
	return nil
}

// recipients resolves who receives an alert. User alerts go only to that active
// account; administrator alerts to every active administrator except, for some
// types, the one who acted.
func (s *Service) recipients(ctx context.Context, q queryer, d *Def, ev Event) ([]int64, error) {
	if d.Audience == AudienceUser {
		var active int
		err := q.QueryRowContext(ctx, `SELECT active FROM users WHERE id=?`, ev.UserID).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) || err == nil && active != 1 {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return []int64{ev.UserID}, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT id FROM users WHERE is_admin=1 AND active=1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if d.ExcludeActor && id == ev.ActorID {
			continue
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Item is an in-app alert as returned to its owner.
type Item struct {
	ID          int64     `json:"id"`
	Type        string    `json:"type"`
	Severity    string    `json:"severity"`
	Title       string    `json:"title"`
	Message     string    `json:"message"`
	Params      Params    `json:"params"`
	Occurrences int       `json:"occurrences"`
	CreatedAt   time.Time `json:"createdAt"`
	LastSeenAt  time.Time `json:"lastSeenAt"`
	Read        bool      `json:"read"`
}

// ListQuery pages a user's inbox newest first. BeforeID is exclusive.
type ListQuery struct {
	Limit      int
	BeforeID   int64
	UnreadOnly bool
	Type       string
}

// List returns the user's own in-app alerts.
func (s *Service) List(ctx context.Context, userID int64, q ListQuery) ([]Item, error) {
	if q.Limit < 1 || q.Limit > 200 || q.BeforeID < 0 {
		return nil, fmt.Errorf("%w: invalid list query", ErrInvalid)
	}
	if q.Type != "" {
		if _, ok := byType[q.Type]; !ok {
			return nil, fmt.Errorf("%w: unknown alert type", ErrInvalid)
		}
	}
	var sb strings.Builder
	args := []any{userID}
	sb.WriteString(`SELECT id,alert_type,severity,params,occurrences,created_at,last_seen_at,read_at FROM alerts WHERE user_id=? AND in_app=1`)
	if q.BeforeID > 0 {
		sb.WriteString(` AND id<?`)
		args = append(args, q.BeforeID)
	}
	if q.UnreadOnly {
		sb.WriteString(` AND read_at IS NULL`)
	}
	if q.Type != "" {
		sb.WriteString(` AND alert_type=?`)
		args = append(args, q.Type)
	}
	sb.WriteString(` ORDER BY id DESC LIMIT ?`)
	args = append(args, q.Limit)
	rows, err := s.db.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var it Item
		var params string
		var created, last int64
		var read sql.NullInt64
		if err := rows.Scan(&it.ID, &it.Type, &it.Severity, &params, &it.Occurrences, &created, &last, &read); err != nil {
			return nil, err
		}
		it.Params = decodeParams(params)
		it.Title, it.Message = Render(it.Type, it.Params)
		it.CreatedAt, it.LastSeenAt, it.Read = time.UnixMilli(created).UTC(), time.UnixMilli(last).UTC(), read.Valid
		out = append(out, it)
	}
	return out, rows.Err()
}

// UnreadCount returns the number of unread in-app alerts.
func (s *Service) UnreadCount(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alerts WHERE user_id=? AND in_app=1 AND read_at IS NULL`, userID).Scan(&n)
	return n, err
}

// MarkRead marks the listed alerts (or all when all is true) as read and returns how
// many changed. Ids owned by other accounts are ignored.
func (s *Service) MarkRead(ctx context.Context, userID int64, ids []int64, all bool) (int, error) {
	now := s.now().UnixMilli()
	if all {
		if len(ids) > 0 {
			return 0, fmt.Errorf("%w: give ids or all, not both", ErrInvalid)
		}
		res, err := s.db.ExecContext(ctx, `UPDATE alerts SET read_at=? WHERE user_id=? AND in_app=1 AND read_at IS NULL`, now, userID)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return int(n), nil
	}
	if len(ids) == 0 || len(ids) > 200 {
		return 0, fmt.Errorf("%w: 1-200 ids are required", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	total := 0
	for _, id := range ids {
		if id <= 0 {
			return 0, fmt.Errorf("%w: invalid id", ErrInvalid)
		}
		res, err := tx.ExecContext(ctx, `UPDATE alerts SET read_at=? WHERE id=? AND user_id=? AND in_app=1 AND read_at IS NULL`, now, id, userID)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		total += int(n)
	}
	return total, tx.Commit()
}

// Delete removes one of the user's own alerts.
func (s *Service) Delete(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM alerts WHERE id=? AND user_id=? AND in_app=1`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}
