package security_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/network"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
	"github.com/atikansari-ghr/BookmarksSync/internal/version"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type countries map[string]string

func (c countries) LookupCountry(ip netip.Addr) (string, error) { return c[ip.String()], nil }

type env struct {
	t     *testing.T
	db    *database.DB
	clock *clock
	svc   *security.Service
}

func newEnv(t *testing.T, opts security.Options) *env {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "sec.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := &clock{t: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
	if opts.Now == nil {
		opts.Now = c.Now
	}
	svc, err := security.New(context.Background(), db.SQL(), opts)
	if err != nil {
		t.Fatal(err)
	}
	// Users 1 ("root") and 2 ("alice") exist so audit actor references are valid.
	ids := identity.New(db.SQL(), identity.WithPasswordCost(8*1024, 1, 1))
	for _, name := range []string{"root", "alice"} {
		if _, err := ids.CreateUser(context.Background(), name, "correct horse battery", name == "root"); err != nil {
			t.Fatal(err)
		}
	}
	return &env{t: t, db: db, clock: c, svc: svc}
}

func (e *env) reopen(opts security.Options) *security.Service {
	e.t.Helper()
	opts.Now = e.clock.Now
	svc, err := security.New(context.Background(), e.db.SQL(), opts)
	if err != nil {
		e.t.Fatal(err)
	}
	return svc
}

func req(addr string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	r.RemoteAddr = addr
	return r
}

func fail(svc *security.Service, addr string, n int) {
	for range n {
		svc.RecordFailure(context.Background(), req(addr), security.MethodPassword)
	}
}

func ip(s string) netip.Addr { return netip.MustParseAddr(s) }

func TestDefaultsMatchSpec(t *testing.T) {
	e := newEnv(t, security.Options{})
	if got, want := e.svc.Settings(), security.DefaultSettings(); got != want {
		t.Fatalf("settings = %+v, want %+v", got, want)
	}
	if d := security.DefaultSettings(); d.FailureThreshold != 20 || d.FailureWindowMinutes != 60 || d.BlockMinutes != 60 || d.AuditRetentionDays != 365 {
		t.Fatalf("defaults drifted from spec: %+v", d)
	}
}

func TestThresholdBlocksAddressAndBlockExpires(t *testing.T) {
	e := newEnv(t, security.Options{})
	fail(e.svc, "203.0.113.7:4000", 19)
	if e.svc.Blocked(ip("203.0.113.7")) {
		t.Fatal("blocked below threshold")
	}
	fail(e.svc, "203.0.113.7:4001", 1)
	if !e.svc.Blocked(ip("203.0.113.7")) {
		t.Fatal("not blocked at threshold")
	}
	if e.svc.Blocked(ip("203.0.113.8")) {
		t.Fatal("neighbour address blocked")
	}
	blocks, err := e.svc.ListBlocks(context.Background(), false, 10)
	if err != nil || len(blocks) != 1 || blocks[0].Reason != "failed_logins" || blocks[0].Failures != 20 || blocks[0].Address != "203.0.113.7" {
		t.Fatalf("blocks = %+v, %v", blocks, err)
	}
	if want := e.clock.Now().Add(time.Hour); blocks[0].ExpiresAt == nil || !blocks[0].ExpiresAt.Equal(want) {
		t.Fatalf("expires = %v, want %v", blocks[0].ExpiresAt, want)
	}
	e.clock.Add(59 * time.Minute)
	if !e.svc.Blocked(ip("203.0.113.7")) {
		t.Fatal("block lifted early")
	}
	e.clock.Add(time.Minute)
	if e.svc.Blocked(ip("203.0.113.7")) {
		t.Fatal("block did not expire")
	}
	// The counter restarted at the block, so one more failure does not re-block.
	fail(e.svc, "203.0.113.7:1", 1)
	if e.svc.Blocked(ip("203.0.113.7")) {
		t.Fatal("re-blocked after a single failure")
	}
}

func TestFailuresOutsideWindowDoNotAccumulate(t *testing.T) {
	e := newEnv(t, security.Options{})
	fail(e.svc, "198.51.100.1:1", 19)
	e.clock.Add(61 * time.Minute)
	fail(e.svc, "198.51.100.1:1", 19)
	if e.svc.Blocked(ip("198.51.100.1")) {
		t.Fatal("failures from an expired window were counted")
	}
	if got := e.svc.FailureCount(ip("198.51.100.1")); got != 19 {
		t.Fatalf("count = %d, want 19", got)
	}
}

func TestBlocksSurviveRestartAndCountersDoNot(t *testing.T) {
	e := newEnv(t, security.Options{})
	fail(e.svc, "192.0.2.10:1", 20)
	fail(e.svc, "192.0.2.11:1", 10)
	restarted := e.reopen(security.Options{})
	if !restarted.Blocked(ip("192.0.2.10")) {
		t.Fatal("block lost on restart")
	}
	if restarted.FailureCount(ip("192.0.2.11")) != 0 {
		t.Fatal("in-memory counters are documented as reset on restart")
	}
	e.clock.Add(time.Hour)
	if restarted.Blocked(ip("192.0.2.10")) {
		t.Fatal("restored block did not expire")
	}
}

func TestIPv6IsGroupedPerSlash64(t *testing.T) {
	e := newEnv(t, security.Options{})
	for i := range 20 {
		addr := netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 0, 1, 0, 2, 0, 0, 0, 0, 0, 0, 0, byte(i + 1)})
		e.svc.RecordFailure(context.Background(), req("["+addr.String()+"]:443"), security.MethodPassword)
	}
	if !e.svc.Blocked(ip("2001:db8:1:2::ffff")) {
		t.Fatal("rotating within a /64 evaded the block")
	}
	if e.svc.Blocked(ip("2001:db8:1:3::1")) {
		t.Fatal("another /64 was blocked")
	}
	blocks, _ := e.svc.ListBlocks(context.Background(), false, 10)
	if len(blocks) != 1 || blocks[0].Address != "2001:db8:1:2::/64" {
		t.Fatalf("blocks = %+v", blocks)
	}
	// IPv4-mapped IPv6 is the IPv4 client.
	fail(e.svc, "[::ffff:203.0.113.50]:1", 20)
	if !e.svc.Blocked(ip("203.0.113.50")) {
		t.Fatal("IPv4-mapped client not normalized")
	}
}

func TestLoopbackIsNeverAutoBlocked(t *testing.T) {
	e := newEnv(t, security.Options{})
	fail(e.svc, "127.0.0.1:5000", 50)
	fail(e.svc, "[::1]:5000", 50)
	if e.svc.Blocked(ip("127.0.0.1")) || e.svc.Blocked(ip("::1")) {
		t.Fatal("loopback was blocked automatically")
	}
}

// A shared NAT address is blocked as one client, but an attacker guessing a victim's
// username elsewhere cannot lock the victim out, and a success on the NAT does not
// clear the attacker's failures.
func TestVictimLockoutResistanceAndSharedNAT(t *testing.T) {
	e := newEnv(t, security.Options{})
	fail(e.svc, "203.0.113.99:1", 19) // attacker guessing "alice"
	e.svc.RecordSuccess(context.Background(), req("203.0.113.99:2"), security.MethodPassword, 1)
	if got := e.svc.FailureCount(ip("203.0.113.99")); got != 19 {
		t.Fatalf("success reset failures to %d", got)
	}
	fail(e.svc, "203.0.113.99:3", 1)
	if !e.svc.Blocked(ip("203.0.113.99")) {
		t.Fatal("attacker address not blocked")
	}
	if e.svc.Blocked(ip("198.51.100.20")) {
		t.Fatal("victim's own network was blocked")
	}
}

func TestFailureStateIsBounded(t *testing.T) {
	e := newEnv(t, security.Options{MaxTrackedAddresses: 50})
	for i := range 500 {
		addr := netip.AddrFrom4([4]byte{10, 1, byte(i >> 8), byte(i)})
		e.svc.RecordFailure(context.Background(), req(addr.String()+":1"), security.MethodAppCredential)
	}
	if n := e.svc.TrackedAddresses(); n > 50 {
		t.Fatalf("tracked %d addresses, cap 50", n)
	}
}

func TestFailureAuditIsRateLimitedButStillBlocks(t *testing.T) {
	e := newEnv(t, security.Options{FailureAuditPerMinute: 5})
	fail(e.svc, "203.0.113.1:1", 20)
	if !e.svc.Blocked(ip("203.0.113.1")) {
		t.Fatal("audit budget prevented the block")
	}
	items, err := e.svc.ListAudit(context.Background(), security.AuditQuery{Limit: 100, Event: security.EventLoginFailed})
	if err != nil || len(items) != 5 {
		t.Fatalf("failure audit rows = %d (%v), want 5", len(items), err)
	}
	if blocked, _ := e.svc.ListAudit(context.Background(), security.AuditQuery{Limit: 10, Event: security.EventIPBlocked}); len(blocked) != 1 {
		t.Fatalf("ip_blocked audit rows = %d, want 1 (never rate limited)", len(blocked))
	}
	if e.svc.Stats().FailureAuditDrops != 15 {
		t.Fatalf("drops = %d", e.svc.Stats().FailureAuditDrops)
	}
}

func TestManualBlockUnblockAndCLIReload(t *testing.T) {
	e := newEnv(t, security.Options{})
	ctx := context.Background()
	for _, bad := range []string{"", "example.com", "10.0.0.0/8", "2001:db8::/48", "fe80::1%eth0"} {
		if _, err := e.svc.CreateBlock(ctx, 1, bad, 0, ""); !errors.Is(err, security.ErrInvalid) {
			t.Errorf("CreateBlock(%q) = %v, want ErrInvalid", bad, err)
		}
	}
	if _, err := e.svc.CreateBlock(ctx, 1, "203.0.113.5", 0, "bad\nnote"); !errors.Is(err, security.ErrInvalid) {
		t.Fatalf("control character in note accepted: %v", err)
	}
	b, err := e.svc.CreateBlock(ctx, 0, "203.0.113.5", 0, "scanner")
	if err != nil || b.ExpiresAt != nil || !b.Active || b.Reason != "manual" {
		t.Fatalf("manual block = %+v, %v", b, err)
	}
	e.clock.Add(1000 * time.Hour)
	if !e.svc.Blocked(ip("203.0.113.5")) {
		t.Fatal("permanent manual block expired")
	}
	// A second process (the CLI) lifts the block; the server sees it after Reload.
	cli := e.reopen(security.Options{})
	if _, err := cli.Unblock(ctx, 0, b.ID); err != nil {
		t.Fatal(err)
	}
	if !e.svc.Blocked(ip("203.0.113.5")) {
		t.Fatal("cache changed without a reload")
	}
	if err := e.svc.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if e.svc.Blocked(ip("203.0.113.5")) {
		t.Fatal("CLI unblock not applied after reload")
	}
	if _, err := e.svc.Unblock(ctx, 1, b.ID); !errors.Is(err, security.ErrNotFound) {
		t.Fatalf("second unblock = %v, want ErrNotFound", err)
	}
	fail(e.svc, "198.51.100.7:1", 20)
	fail(e.svc, "198.51.100.8:1", 20)
	if n, err := cli.UnblockAll(ctx, 0); err != nil || n != 2 {
		t.Fatalf("UnblockAll = %d, %v", n, err)
	}
	events, _ := e.svc.ListAudit(ctx, security.AuditQuery{Limit: 50, Event: security.EventIPUnblocked})
	if len(events) != 3 {
		t.Fatalf("unblock audit rows = %d, want 3", len(events))
	}
}

func TestAuditIsRedactedAndRetained(t *testing.T) {
	e := newEnv(t, security.Options{Lookup: countries{"203.0.113.9": "sa"}})
	ctx := context.Background()
	r := req("203.0.113.9:1")
	r.SetBasicAuth("alice-typed-name", "secret-password")
	e.svc.RecordFailure(ctx, r, security.MethodAppCredential)
	e.svc.RecordSuccess(ctx, req("203.0.113.9:2"), security.MethodPassword, 2)
	items, err := e.svc.ListAudit(ctx, security.AuditQuery{Limit: 10})
	if err != nil || len(items) != 2 {
		t.Fatalf("audit = %+v, %v", items, err)
	}
	if items[0].Event != security.EventLoginSucceeded || items[0].ActorID != 2 || items[0].Country != "SA" || items[0].ClientIP != "203.0.113.9" {
		t.Fatalf("success entry = %+v", items[0])
	}
	if items[1].Event != security.EventLoginFailed || items[1].Method != security.MethodAppCredential || items[1].ActorID != 0 {
		t.Fatalf("failure entry = %+v", items[1])
	}
	var dump string
	if err := e.db.SQL().QueryRow(`SELECT group_concat(event||COALESCE(client_ip,'')||COALESCE(country,'')||COALESCE(method,''), ' ') FROM security_audit`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, "alice") || strings.Contains(dump, "secret") {
		t.Fatal("audit stored submitted credentials")
	}
	if err := e.svc.Record(ctx, security.Event{Event: "Bad Event", Outcome: security.OutcomeSuccess}); !errors.Is(err, security.ErrInvalid) {
		t.Fatalf("free-form event accepted: %v", err)
	}

	// Retention: entries older than the window are purged; 0 keeps everything.
	st := e.svc.Settings()
	st.AuditRetentionDays = 0
	if _, err := e.svc.UpdateSettings(ctx, 1, st); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(4000 * 24 * time.Hour)
	if n, err := e.svc.Purge(ctx, 10); err != nil || n != 0 {
		t.Fatalf("purge with retention 0 removed %d (%v)", n, err)
	}
	st.AuditRetentionDays = 30
	if _, err := e.svc.UpdateSettings(ctx, 1, st); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Purge(ctx, 10); err != nil {
		t.Fatal(err)
	}
	left, _ := e.svc.ListAudit(ctx, security.AuditQuery{Limit: 10})
	if len(left) != 1 || left[0].Event != security.EventSettingsUpdated {
		t.Fatalf("after purge = %+v, want only the fresh settings change", left)
	}
}

func TestSettingsValidation(t *testing.T) {
	e := newEnv(t, security.Options{})
	for _, st := range []security.Settings{
		{FailureThreshold: 2, FailureWindowMinutes: 60, BlockMinutes: 60, AuditRetentionDays: 1, TrafficRetentionDays: 1},
		{FailureThreshold: 20, FailureWindowMinutes: 0, BlockMinutes: 60, AuditRetentionDays: 1, TrafficRetentionDays: 1},
		{FailureThreshold: 20, FailureWindowMinutes: 60, BlockMinutes: 0, AuditRetentionDays: 1, TrafficRetentionDays: 1},
		{FailureThreshold: 20, FailureWindowMinutes: 60, BlockMinutes: 60, AuditRetentionDays: -1, TrafficRetentionDays: 1},
		{FailureThreshold: 20, FailureWindowMinutes: 60, BlockMinutes: 60, AuditRetentionDays: 1, TrafficRetentionDays: 0},
	} {
		if _, err := e.svc.UpdateSettings(context.Background(), 1, st); !errors.Is(err, security.ErrInvalid) {
			t.Errorf("UpdateSettings(%+v) = %v", st, err)
		}
	}
	st := security.Settings{FailureThreshold: 5, FailureWindowMinutes: 10, BlockMinutes: 30, AuditRetentionDays: 0, TrafficEnabled: false, TrafficRetentionDays: 7}
	if _, err := e.svc.UpdateSettings(context.Background(), 1, st); err != nil {
		t.Fatal(err)
	}
	if got := e.reopen(security.Options{}).Settings(); got != st {
		t.Fatalf("persisted settings = %+v", got)
	}
	fail(e.svc, "203.0.113.70:1", 5)
	if !e.svc.Blocked(ip("203.0.113.70")) {
		t.Fatal("new threshold not applied")
	}
}

// handler builds the production middleware order around a trivial route.
func handler(svc *security.Service, gate *network.Gate) http.Handler {
	return server.NewHandler(server.Options{Version: version.Info{Version: "test"}, Ready: okReady{}, NetworkAccess: gate,
		Protect: svc.Enforce, Observe: svc.Observe,
		Register: func(r server.Registrar) {
			r.Handle("GET /api/v1/ping", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
			r.Handle("GET /index.php/apps/bookmarks/public/rest/v2/bookmark", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
		}})
}

type okReady struct{}

func (okReady) Ping(context.Context) error { return nil }

func get(h http.Handler, path, remote string, headers ...string) int {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.RemoteAddr = remote
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestEnforceBlocksEveryRouteThroughTrustedProxyAndManagementNetworks(t *testing.T) {
	look := countries{"203.0.113.20": "SA", "198.51.100.30": "SA", "10.9.0.5": ""}
	e := newEnv(t, security.Options{Lookup: look})
	gate := &network.Gate{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/32")}, ManagementCIDRs: []netip.Prefix{netip.MustParsePrefix("10.9.0.0/16")}, Lookup: look}
	h := handler(e.svc, gate)
	if code := get(h, "/api/v1/ping", "10.0.0.1:1", "X-Forwarded-For", "203.0.113.20"); code != 204 {
		t.Fatalf("allowed client = %d", code)
	}
	// Failures arrive with the resolved client in RemoteAddr (rewritten by the gate).
	fail(e.svc, "203.0.113.20:0", 20)
	for _, path := range []string{"/api/v1/ping", "/healthz", "/index.php/apps/bookmarks/public/rest/v2/bookmark", "/"} {
		if code := get(h, path, "10.0.0.1:1", "X-Forwarded-For", "203.0.113.20"); code != http.StatusForbidden {
			t.Errorf("blocked client %s = %d, want 403", path, code)
		}
	}
	if code := get(h, "/api/v1/ping", "10.0.0.1:1", "X-Forwarded-For", "198.51.100.30"); code != 204 {
		t.Fatalf("other client behind the same proxy = %d; the proxy itself must not be blocked", code)
	}
	fail(e.svc, "10.9.0.5:0", 20)
	if code := get(h, "/api/v1/ping", "10.9.0.5:1"); code != http.StatusForbidden {
		t.Fatalf("management network bypassed an abuse block: %d", code)
	}
}

func TestTrafficAggregatesAreLowCardinality(t *testing.T) {
	look := countries{"203.0.113.40": "SA", "198.51.100.41": "US", "203.0.113.42": "IN"}
	e := newEnv(t, security.Options{Lookup: look})
	ctx := context.Background()
	if err := e.db.SQL().QueryRow(`SELECT 1`).Err(); err != nil {
		t.Fatal(err)
	}
	gate := &network.Gate{Lookup: look, LoadPolicy: func(context.Context) (network.Policy, error) { return network.DefaultPolicy(), nil }}
	h := handler(e.svc, gate)
	get(h, "/api/v1/ping?q=private-search", "203.0.113.40:1")
	get(h, "/api/v1/ping", "198.51.100.41:1") // US: refused by the country gate
	get(h, "/index.php/apps/bookmarks/public/rest/v2/bookmark", "203.0.113.42:1")
	fail(e.svc, "203.0.113.42:0", 20)
	get(h, "/api/v1/ping", "203.0.113.42:1")
	sum, err := e.svc.Traffic(ctx, e.clock.Now().Add(-time.Hour), e.clock.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Total != 4 || sum.SyncErrors != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	want := map[string]int64{security.DecisionAllowed: 2, security.DecisionDeniedNetwork: 1, security.DecisionDeniedBlock: 1}
	for _, c := range sum.ByDecision {
		if want[c.Key] != c.Requests {
			t.Errorf("decision %s = %d, want %d", c.Key, c.Requests, want[c.Key])
		}
	}
	var countryUS bool
	for _, c := range sum.ByCountry {
		countryUS = countryUS || c.Key == "US"
	}
	if !countryUS {
		t.Fatalf("country of a gate-refused request missing: %+v", sum.ByCountry)
	}
	var dump string
	if err := e.db.SQL().QueryRow(`SELECT group_concat(category||status_class||country||decision, ' ') FROM traffic_hourly`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, "private") || strings.Contains(dump, "ping") || strings.Contains(dump, "203.0.113") {
		t.Fatalf("traffic stored high-cardinality data: %s", dump)
	}
	if e.svc.Stats().RecordedRequests != 4 {
		t.Fatalf("recorder stats = %+v", e.svc.Stats())
	}

	st := e.svc.Settings()
	st.TrafficEnabled = false
	if _, err := e.svc.UpdateSettings(ctx, 1, st); err != nil {
		t.Fatal(err)
	}
	get(h, "/api/v1/ping", "203.0.113.40:1")
	if e.svc.Stats().RecordedRequests != 4 {
		t.Fatal("disabled analytics still counted requests")
	}
}

func TestCategory(t *testing.T) {
	for path, want := range map[string]string{
		"/healthz": "health", "/api/v1/admin/users": "admin", "/api/v1/auth/login": "auth", "/index.php/login/v2": "auth",
		"/api/v1/bookmarks": "api", "/index.php/apps/bookmarks/public/rest/v2/folder": "sync", "/ocs/v2.php/cloud/capabilities": "sync",
		"/": "ui", "/bookmarks/12": "ui", "/index.php/other": "other",
	} {
		if got := security.Category(path); got != want {
			t.Errorf("Category(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]string{"203.0.113.1": "203.0.113.1", " 203.0.113.1/32 ": "203.0.113.1", "2001:db8:1:2::5": "2001:db8:1:2::/64", "2001:db8:1:2::/64": "2001:db8:1:2::/64", "::ffff:198.51.100.1": "198.51.100.1"} {
		got, err := security.ParseAddress(in)
		if err != nil || got != want {
			t.Errorf("ParseAddress(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
