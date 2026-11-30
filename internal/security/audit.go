package security

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Audit event codes written by this package. Other features may record further
// events through Record; names must be lower-case letters and underscores.
const (
	EventLoginSucceeded  = "login_succeeded"
	EventLoginFailed     = "login_failed"
	EventIPBlocked       = "ip_blocked"
	EventIPBlockCreated  = "ip_block_created"
	EventIPUnblocked     = "ip_unblocked"
	EventSettingsUpdated = "security_settings_updated"
	EventTemporaryLogin  = "temporary_login_succeeded"
)

// Audit outcomes.
const (
	OutcomeSuccess = "success"
	OutcomeFailure = "failure"
	OutcomeDenied  = "denied"
)

// Event is one audit record. Only codes, numeric identifiers and the client address
// are accepted, so callers cannot attach usernames, secrets or request content.
type Event struct {
	Event      string
	Outcome    string
	Method     string // optional sign-in method
	ActorID    int64  // signed-in user acting; 0 when anonymous or local
	TargetType string // user | ip_block | system, optional
	TargetID   int64
	IP         netip.Addr
}

// AuditEntry is an audit record as returned to administrators.
type AuditEntry struct {
	ID         int64     `json:"id"`
	CreatedAt  time.Time `json:"createdAt"`
	Event      string    `json:"event"`
	Outcome    string    `json:"outcome"`
	Method     string    `json:"method,omitempty"`
	ActorID    int64     `json:"actorId,omitempty"`
	TargetType string    `json:"targetType,omitempty"`
	TargetID   int64     `json:"targetId,omitempty"`
	ClientIP   string    `json:"clientIp,omitempty"`
	Country    string    `json:"country,omitempty"`
}

// AuditQuery filters ListAudit. BeforeID pages backwards (exclusive).
type AuditQuery struct {
	Limit    int
	BeforeID int64
	Event    string
	Outcome  string
}

func validEventName(name string) bool {
	if len(name) < 3 || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && r != '_' {
			return false
		}
	}
	return true
}

func validOutcome(o string) bool {
	return o == OutcomeSuccess || o == OutcomeFailure || o == OutcomeDenied
}

// Record validates and stores ev.
func (s *Service) Record(ctx context.Context, ev Event) error {
	if !validEventName(ev.Event) || !validOutcome(ev.Outcome) || ev.Method != "" && !validMethods[ev.Method] ||
		ev.ActorID < 0 || ev.TargetID < 0 {
		return fmt.Errorf("%w: invalid audit event", ErrInvalid)
	}
	switch ev.TargetType {
	case "":
		if ev.TargetID != 0 {
			return fmt.Errorf("%w: target id without type", ErrInvalid)
		}
	case "user", "ip_block":
		if ev.TargetID <= 0 {
			return fmt.Errorf("%w: target id required", ErrInvalid)
		}
	case "system":
		if ev.TargetID != 0 {
			return fmt.Errorf("%w: system target takes no id", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: invalid target type", ErrInvalid)
	}
	var method, actor, ttype, tid, ip, country any
	if ev.Method != "" {
		method = ev.Method
	}
	if ev.ActorID > 0 {
		actor = ev.ActorID
	}
	if ev.TargetType != "" {
		ttype = ev.TargetType
	}
	if ev.TargetID > 0 {
		tid = ev.TargetID
	}
	if ev.IP.IsValid() {
		addr := ev.IP.Unmap().WithZone("")
		ip = addr.String()
		if c := s.country(addr); c != "" {
			country = c
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO security_audit(created_at,event,outcome,method,actor_id,target_type,target_id,client_ip,country) VALUES (?,?,?,?,?,?,?,?,?)`,
		s.now().UnixMilli(), ev.Event, ev.Outcome, method, actor, ttype, tid, ip, country)
	return err
}

// audit records ev and logs (without failing the caller) when that is impossible.
func (s *Service) audit(ctx context.Context, ev Event) {
	if err := s.Record(ctx, ev); err != nil {
		s.log.Error("security: audit write failed", "event", ev.Event, "error", err.Error())
	}
}

// country returns an upper-case ISO code or "" when unknown or unavailable.
func (s *Service) country(ip netip.Addr) string {
	if s.lookup == nil || !ip.IsValid() {
		return ""
	}
	c, err := s.lookup.LookupCountry(ip)
	if err != nil {
		return ""
	}
	c = strings.ToUpper(strings.TrimSpace(c))
	if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
		return ""
	}
	return c
}

// ListAudit returns entries newest first.
func (s *Service) ListAudit(ctx context.Context, q AuditQuery) ([]AuditEntry, error) {
	if q.Limit < 1 || q.Limit > 500 {
		return nil, fmt.Errorf("%w: limit must be 1-500", ErrInvalid)
	}
	if q.Event != "" && !validEventName(q.Event) || q.Outcome != "" && !validOutcome(q.Outcome) || q.BeforeID < 0 {
		return nil, fmt.Errorf("%w: invalid filter", ErrInvalid)
	}
	sqlq := `SELECT id,created_at,event,outcome,COALESCE(method,''),COALESCE(actor_id,0),COALESCE(target_type,''),COALESCE(target_id,0),COALESCE(client_ip,''),COALESCE(country,'') FROM security_audit WHERE 1=1`
	args := []any{}
	if q.BeforeID > 0 {
		sqlq += ` AND id < ?`
		args = append(args, q.BeforeID)
	}
	if q.Event != "" {
		sqlq += ` AND event = ?`
		args = append(args, q.Event)
	}
	if q.Outcome != "" {
		sqlq += ` AND outcome = ?`
		args = append(args, q.Outcome)
	}
	sqlq += ` ORDER BY id DESC LIMIT ?`
	args = append(args, q.Limit)
	rows, err := s.db.QueryContext(ctx, sqlq, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.Event, &e.Outcome, &e.Method, &e.ActorID, &e.TargetType, &e.TargetID, &e.ClientIP, &e.Country); err != nil {
			return nil, err
		}
		e.CreatedAt = time.UnixMilli(at).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuthOutcomes counts sign-in audit events in [since, until), by method and
// outcome, for the traffic summary.
func (s *Service) AuthOutcomes(ctx context.Context, since, until time.Time) (map[string]map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(method,'unknown'),outcome,COUNT(*) FROM security_audit WHERE event IN (?,?) AND created_at >= ? AND created_at < ? GROUP BY 1,2`,
		EventLoginSucceeded, EventLoginFailed, since.UnixMilli(), until.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int64{}
	for rows.Next() {
		var method, outcome string
		var n int64
		if err := rows.Scan(&method, &outcome, &n); err != nil {
			return nil, err
		}
		if out[method] == nil {
			out[method] = map[string]int64{}
		}
		out[method][outcome] = n
	}
	return out, rows.Err()
}

// purgeBatch is the most rows one cleanup statement deletes, so cleanup never holds a
// long write transaction.
const purgeBatch = 1000

// Purge deletes audit entries, traffic aggregates and finished blocks older than the
// configured retention, in bounded batches (at most maxBatches per table). It reports
// the rows removed.
func (s *Service) Purge(ctx context.Context, maxBatches int) (int64, error) {
	st := s.Settings()
	now := s.now()
	var total int64
	del := func(query string, cutoff int64) error {
		for i := 0; i < maxBatches; i++ {
			res, err := s.db.ExecContext(ctx, query, cutoff, purgeBatch)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			total += n
			if n < purgeBatch {
				return nil
			}
		}
		return nil
	}
	if st.AuditRetentionDays > 0 {
		cutoff := now.AddDate(0, 0, -st.AuditRetentionDays).UnixMilli()
		if err := del(`DELETE FROM security_audit WHERE id IN (SELECT id FROM security_audit WHERE created_at < ? LIMIT ?)`, cutoff); err != nil {
			return total, err
		}
		// Finished blocks follow the audit retention; active blocks are never purged.
		if err := del(`DELETE FROM ip_blocks WHERE id IN (SELECT id FROM ip_blocks WHERE created_at < ?1 AND (lifted_at IS NOT NULL OR (expires_at IS NOT NULL AND expires_at <= ?1)) LIMIT ?2)`, cutoff); err != nil {
			return total, err
		}
	}
	trafficCutoff := now.AddDate(0, 0, -st.TrafficRetentionDays).UnixMilli()
	if err := del(`DELETE FROM traffic_hourly WHERE (hour,category,status_class,country,decision) IN (SELECT hour,category,status_class,country,decision FROM traffic_hourly WHERE hour < ? LIMIT ?)`, trafficCutoff); err != nil {
		return total, err
	}
	return total, nil
}
