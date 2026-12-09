// Package security blocks client addresses after repeated failed sign-ins, keeps a
// redacted security audit trail, and aggregates privacy-preserving traffic counts.
//
// Address handling: every decision uses the resolved client IP that network.Gate
// writes into RemoteAddr (trusted proxies honoured, forwarded headers otherwise
// ignored). IPv4 clients are tracked per address; IPv6 clients per /64, the usual
// allocation to one host or site, so rotating within a prefix does not evade a block.
//
// Failure counters live in memory (bounded); blocks are persisted in SQLite and
// cached in memory so the per-request check never touches the database. Blocks made
// or lifted from the CLI reach a running server within the refresh interval.
package security

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/network"
)

// Sign-in methods recorded with failures and successes.
const (
	MethodPassword      = "password"
	MethodReauth        = "reauth"
	MethodSecondFactor  = "second_factor"
	MethodAppCredential = "app_credential"
	MethodPasskey       = "passkey"
	MethodOIDC          = "oidc"
)

var validMethods = map[string]bool{MethodPassword: true, MethodReauth: true, MethodSecondFactor: true,
	MethodAppCredential: true, MethodPasskey: true, MethodOIDC: true}

var (
	// ErrInvalid reports invalid input; nothing was changed.
	ErrInvalid = errors.New("security: invalid request")
	// ErrNotFound reports a missing or already lifted block.
	ErrNotFound = errors.New("security: not found")
)

// Settings are the administrator-tunable protection settings.
type Settings struct {
	FailureThreshold     int  `json:"failureThreshold"`
	FailureWindowMinutes int  `json:"failureWindowMinutes"`
	BlockMinutes         int  `json:"blockMinutes"`
	AuditRetentionDays   int  `json:"auditRetentionDays"` // 0 keeps entries forever
	TrafficEnabled       bool `json:"trafficEnabled"`
	TrafficRetentionDays int  `json:"trafficRetentionDays"`
}

// DefaultSettings are the spec's proposed defaults: 20 failures within 60 minutes
// block the client address for 60 minutes; audit kept 365 days.
func DefaultSettings() Settings {
	return Settings{FailureThreshold: 20, FailureWindowMinutes: 60, BlockMinutes: 60, AuditRetentionDays: 365,
		TrafficEnabled: true, TrafficRetentionDays: 90}
}

// Validate mirrors the database CHECK constraints.
func (s Settings) Validate() error {
	switch {
	case s.FailureThreshold < 3 || s.FailureThreshold > 1000:
		return fmt.Errorf("%w: failureThreshold must be 3-1000", ErrInvalid)
	case s.FailureWindowMinutes < 1 || s.FailureWindowMinutes > 1440:
		return fmt.Errorf("%w: failureWindowMinutes must be 1-1440", ErrInvalid)
	case s.BlockMinutes < 1 || s.BlockMinutes > 43200:
		return fmt.Errorf("%w: blockMinutes must be 1-43200", ErrInvalid)
	case s.AuditRetentionDays < 0 || s.AuditRetentionDays > 3650:
		return fmt.Errorf("%w: auditRetentionDays must be 0-3650", ErrInvalid)
	case s.TrafficRetentionDays < 1 || s.TrafficRetentionDays > 730:
		return fmt.Errorf("%w: trafficRetentionDays must be 1-730", ErrInvalid)
	}
	return nil
}

// Options configures New. Zero values take defaults.
type Options struct {
	Now    func() time.Time
	Logger *slog.Logger
	// Lookup resolves country codes for audit entries and traffic counts (optional).
	Lookup network.CountryLookup
	// TrustedProxies lets the outer traffic recorder resolve the client of requests the
	// network gate refused; it must match the gate's configuration.
	TrustedProxies []netip.Prefix
	// MaxTrackedAddresses bounds in-memory failure counters (default 10000).
	MaxTrackedAddresses int
	// FailureAuditPerMinute bounds failed-sign-in audit rows written per minute across
	// all clients (default 300); excess failures are still counted and still block.
	FailureAuditPerMinute int
	// RefreshInterval is how often blocks are re-read from the database so CLI changes
	// reach a running server (default 15s).
	RefreshInterval time.Duration
	// OnTrafficFailure is told when traffic aggregates could not be saved (optional).
	// It must not block.
	OnTrafficFailure func(error)
}

type failWindow struct {
	start time.Time
	count int
	seq   uint64
}

type activeBlock struct {
	id      int64
	expires time.Time // zero: until lifted
}

// Service is safe for concurrent use.
type Service struct {
	db     *sql.DB
	now    func() time.Time
	log    *slog.Logger
	lookup network.CountryLookup
	opts   Options

	mu       sync.Mutex
	settings Settings
	failures map[string]*failWindow
	seq      uint64
	blocks   map[string]activeBlock

	auditMinute  int64 // unix minute of the failure-audit budget
	auditUsed    int
	auditDropped uint64

	traffic trafficCounts
	conns   connectionLog
}

// New loads settings and active blocks from db.
func New(ctx context.Context, db *sql.DB, opts Options) (*Service, error) {
	if db == nil {
		return nil, errors.New("security: database is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.MaxTrackedAddresses <= 0 {
		opts.MaxTrackedAddresses = 10000
	}
	if opts.FailureAuditPerMinute <= 0 {
		opts.FailureAuditPerMinute = 300
	}
	if opts.RefreshInterval <= 0 {
		opts.RefreshInterval = 15 * time.Second
	}
	s := &Service{db: db, now: opts.Now, log: opts.Logger, lookup: opts.Lookup, opts: opts,
		failures: map[string]*failWindow{}, blocks: map[string]activeBlock{}, traffic: newTrafficCounts(), conns: newConnectionLog(opts.Now())}
	settings, err := s.loadSettings(ctx)
	if err != nil {
		return nil, err
	}
	s.settings = settings
	if err := s.Reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// AddressKey normalizes ip for blocking: IPv4 as-is, IPv6 as its /64 prefix.
func AddressKey(ip netip.Addr) string {
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}

// ParseAddress accepts an IPv4 address, an IPv6 address or an IPv6 /64 prefix and
// returns its block key.
func ParseAddress(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if p, err := netip.ParsePrefix(raw); err == nil {
		if p.Addr().Is4() && p.Bits() == 32 || p.Addr().Is6() && !p.Addr().Is4In6() && p.Bits() == 64 {
			return AddressKey(p.Addr()), nil
		}
		return "", fmt.Errorf("%w: only a single IPv4 address or an IPv6 /64 can be blocked", ErrInvalid)
	}
	ip, err := netip.ParseAddr(raw)
	if err != nil || ip.Zone() != "" {
		return "", fmt.Errorf("%w: invalid IP address", ErrInvalid)
	}
	return AddressKey(ip), nil
}

// ClientIP returns the resolved client IP that network.Gate wrote into RemoteAddr.
func ClientIP(r *http.Request) netip.Addr {
	if r == nil {
		return netip.Addr{}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return ip.Unmap().WithZone("")
}

// Settings returns the current settings.
func (s *Service) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

func (s *Service) loadSettings(ctx context.Context) (Settings, error) {
	var st Settings
	var traffic int
	err := s.db.QueryRowContext(ctx, `SELECT failure_threshold,failure_window_minutes,block_minutes,audit_retention_days,traffic_enabled,traffic_retention_days FROM security_settings WHERE id=1`).
		Scan(&st.FailureThreshold, &st.FailureWindowMinutes, &st.BlockMinutes, &st.AuditRetentionDays, &traffic, &st.TrafficRetentionDays)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("security: load settings: %w", err)
	}
	st.TrafficEnabled = traffic == 1
	return st, nil
}

// UpdateSettings validates and stores new settings and audits the change.
func (s *Service) UpdateSettings(ctx context.Context, actorID int64, st Settings) (Settings, error) {
	if err := st.Validate(); err != nil {
		return Settings{}, err
	}
	traffic := 0
	if st.TrafficEnabled {
		traffic = 1
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO security_settings(id,failure_threshold,failure_window_minutes,block_minutes,audit_retention_days,traffic_enabled,traffic_retention_days,updated_at)
		VALUES (1,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET failure_threshold=excluded.failure_threshold,failure_window_minutes=excluded.failure_window_minutes,
		block_minutes=excluded.block_minutes,audit_retention_days=excluded.audit_retention_days,traffic_enabled=excluded.traffic_enabled,
		traffic_retention_days=excluded.traffic_retention_days,updated_at=excluded.updated_at`,
		st.FailureThreshold, st.FailureWindowMinutes, st.BlockMinutes, st.AuditRetentionDays, traffic, st.TrafficRetentionDays, s.now().UnixMilli()); err != nil {
		return Settings{}, err
	}
	s.mu.Lock()
	s.settings = st
	s.mu.Unlock()
	s.audit(ctx, Event{Event: EventSettingsUpdated, Outcome: OutcomeSuccess, ActorID: actorID, TargetType: "system"})
	return st, nil
}

// Blocked reports whether ip has an active block. It never touches the database.
func (s *Service) Blocked(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	key := AddressKey(ip)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blockedLocked(key, s.now())
}

func (s *Service) blockedLocked(key string, now time.Time) bool {
	b, ok := s.blocks[key]
	if !ok {
		return false
	}
	if !b.expires.IsZero() && !now.Before(b.expires) {
		delete(s.blocks, key)
		return false
	}
	return true
}

// RecordFailure counts a failed sign-in from the request's client and blocks the
// address once the threshold is reached within the window. Counting is per client
// address, never per account, so guessing a victim's username cannot lock the victim
// out from their own network. Loopback clients are counted and audited but never
// blocked automatically: they are the host itself or a local reverse proxy that is not
// configured as trusted, and blocking them would refuse every visitor and the
// container health check.
func (s *Service) RecordFailure(ctx context.Context, r *http.Request, method string) {
	if s == nil {
		return
	}
	ip := ClientIP(r)
	if !ip.IsValid() || !validMethods[method] {
		return
	}
	ctx = context.WithoutCancel(ctx)
	key := AddressKey(ip)
	now := s.now()

	s.mu.Lock()
	st := s.settings
	window := time.Duration(st.FailureWindowMinutes) * time.Minute
	w := s.failures[key]
	if w == nil || !now.Before(w.start.Add(window)) {
		if w == nil {
			s.makeRoomLocked(now, window)
		}
		w = &failWindow{start: now}
		s.failures[key] = w
	}
	w.count++
	s.seq++
	w.seq = s.seq
	count := w.count
	block := count >= st.FailureThreshold && !ip.IsLoopback() && !s.blockedLocked(key, now)
	var expires time.Time
	if block {
		delete(s.failures, key)
		expires = now.Add(time.Duration(st.BlockMinutes) * time.Minute)
		s.blocks[key] = activeBlock{expires: expires} // effective before the database write
	}
	writeAudit := s.failureAuditBudgetLocked(now)
	s.mu.Unlock()

	if writeAudit {
		s.audit(ctx, Event{Event: EventLoginFailed, Outcome: OutcomeFailure, Method: method, IP: ip})
	}
	if !block {
		return
	}
	id, err := s.insertBlock(ctx, key, "failed_logins", count, "", 0, now, expires)
	if err != nil {
		s.log.Error("security: persist automatic block failed; block kept in memory", "error", err.Error())
		return
	}
	s.mu.Lock()
	if b, ok := s.blocks[key]; ok && b.id == 0 {
		b.id = id
		s.blocks[key] = b
	}
	s.mu.Unlock()
	s.log.Warn("client address blocked after failed sign-ins", "address", key, "failures", count, "until", expires.UTC().Format(time.RFC3339))
	s.audit(ctx, Event{Event: EventIPBlocked, Outcome: OutcomeSuccess, TargetType: "ip_block", TargetID: id, IP: ip})
}

// RecordSuccess audits a completed interactive sign-in. Routine sync requests are not
// interactive sign-ins and are not recorded. A success does not reset the address's
// failure counter: on shared NAT one person's success must not clear an attacker's
// failures.
func (s *Service) RecordSuccess(ctx context.Context, r *http.Request, method string, userID int64) {
	if s == nil || !validMethods[method] {
		return
	}
	s.audit(context.WithoutCancel(ctx), Event{Event: EventLoginSucceeded, Outcome: OutcomeSuccess, Method: method, ActorID: userID, TargetType: "user", TargetID: userID, IP: ClientIP(r)})
}

// RecordTemporaryLogin audits a sign-in with an administrator-issued temporary
// password. The alerts package turns it into a notice for administrators.
func (s *Service) RecordTemporaryLogin(ctx context.Context, r *http.Request, userID int64) {
	if s == nil || userID <= 0 {
		return
	}
	s.audit(context.WithoutCancel(ctx), Event{Event: EventTemporaryLogin, Outcome: OutcomeSuccess, Method: MethodPassword, ActorID: userID, TargetType: "user", TargetID: userID, IP: ClientIP(r)})
}

func (s *Service) failureAuditBudgetLocked(now time.Time) bool {
	minute := now.Unix() / 60
	if minute != s.auditMinute {
		s.auditMinute, s.auditUsed = minute, 0
	}
	if s.auditUsed >= s.opts.FailureAuditPerMinute {
		s.auditDropped++
		return false
	}
	s.auditUsed++
	return true
}

// makeRoomLocked keeps the failure table under MaxTrackedAddresses: expired windows
// go first, then the least recently updated.
func (s *Service) makeRoomLocked(now time.Time, window time.Duration) {
	if len(s.failures) < s.opts.MaxTrackedAddresses {
		return
	}
	for k, w := range s.failures {
		if !now.Before(w.start.Add(window)) {
			delete(s.failures, k)
		}
	}
	for len(s.failures) >= s.opts.MaxTrackedAddresses {
		var oldest string
		var oldestSeq uint64
		for k, w := range s.failures {
			if oldest == "" || w.seq < oldestSeq {
				oldest, oldestSeq = k, w.seq
			}
		}
		delete(s.failures, oldest)
	}
}

// TrackedAddresses reports how many failure counters are held in memory.
func (s *Service) TrackedAddresses() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.failures)
}

// FailureCount reports the failures counted for ip in its current window.
func (s *Service) FailureCount(ip netip.Addr) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.failures[AddressKey(ip)]
	if w == nil || !s.now().Before(w.start.Add(time.Duration(s.settings.FailureWindowMinutes)*time.Minute)) {
		return 0
	}
	return w.count
}
