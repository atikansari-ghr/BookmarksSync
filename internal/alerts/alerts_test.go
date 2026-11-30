package alerts_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/alerts"
	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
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

var errUnavailable = errors.New("not configured")

type sent struct{ channel, dest, subject, body string }

type fakeSender struct {
	mu      sync.Mutex
	msgs    []sent
	failN   int // fail this many sends first
	missing map[string]bool
}

func (f *fakeSender) SendAlert(_ context.Context, channel, dest, subject, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.missing[channel] {
		return errUnavailable
	}
	if f.failN > 0 {
		f.failN--
		return errors.New("provider down")
	}
	f.msgs = append(f.msgs, sent{channel, dest, subject, body})
	return nil
}

func (f *fakeSender) SendOperational(ctx context.Context, channel, subject, body string) error {
	f.mu.Lock()
	missing := f.missing[channel]
	f.mu.Unlock()
	if missing {
		return errUnavailable
	}
	return f.SendAlert(ctx, channel, "ops", subject, body)
}

func (f *fakeSender) all() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.msgs...)
}

type countries map[string]string

func (c countries) LookupCountry(ip netip.Addr) (string, error) { return c[ip.String()], nil }

type env struct {
	t      *testing.T
	db     *database.DB
	clock  *clock
	sender *fakeSender
	svc    *alerts.Service
	sec    *security.Service
	admin  int64
	admin2 int64
	alice  int64
	bob    int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, clock: &clock{t: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}, sender: &fakeSender{missing: map[string]bool{}}}
	e.admin = e.user("root", true)
	e.admin2 = e.user("ops", true)
	e.alice = e.user("alice", false)
	e.bob = e.user("bob", false)
	e.sec, err = security.New(ctx, db.SQL(), security.Options{Now: e.clock.Now, Lookup: countries{"203.0.113.7": "DE", "198.51.100.9": "FR", "198.51.100.10": "FR", "192.0.2.50": "US"}})
	if err != nil {
		t.Fatal(err)
	}
	e.svc, err = alerts.New(db.SQL(), alerts.Options{Now: e.clock.Now, Sender: e.sender, ProviderUnavailable: func(err error) bool { return errors.Is(err, errUnavailable) }})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) user(name string, admin bool) int64 {
	e.t.Helper()
	a := 0
	if admin {
		a = 1
	}
	res, err := e.db.SQL().Exec(`INSERT INTO users(username,password_hash,is_admin,active,created_at) VALUES (?,?,?,1,0)`, name, "x", a)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (e *env) channel(uid int64, kind, dest string) {
	e.t.Helper()
	if _, err := e.db.SQL().Exec(`INSERT INTO notification_channels(user_id,kind,destination,verified_at) VALUES (?,?,?,0)`, uid, kind, dest); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) inbox(uid int64) []alerts.Item {
	e.t.Helper()
	items, err := e.svc.List(context.Background(), uid, alerts.ListQuery{Limit: 100})
	if err != nil {
		e.t.Fatal(err)
	}
	return items
}

func (e *env) login(uid int64, ip string) {
	r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	r.RemoteAddr = ip + ":1234"
	e.sec.RecordSuccess(context.Background(), r, security.MethodPassword, uid)
}

func (e *env) fail(ip string) {
	r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	r.RemoteAddr = ip + ":1234"
	e.sec.RecordFailure(context.Background(), r, security.MethodPassword)
}

func TestFailedLoginBlockAlertsAdminsAndOperationalRecipients(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		e.fail("203.0.113.7")
	}
	e.svc.Step(ctx)
	for _, uid := range []int64{e.admin, e.admin2} {
		items := e.inbox(uid)
		if len(items) != 1 || items[0].Type != alerts.TypeFailedLoginBlock || items[0].Params.IP != "203.0.113.7" || items[0].Params.Count != 20 || items[0].Params.Country != "DE" {
			t.Fatalf("admin %d inbox = %+v", uid, items)
		}
		if !strings.Contains(items[0].Message, "203.0.113.7 (DE)") || items[0].Severity != alerts.SeverityWarning {
			t.Fatalf("message = %q", items[0].Message)
		}
	}
	if items := e.inbox(e.alice); len(items) != 0 {
		t.Fatalf("regular user received admin alert: %+v", items)
	}
	msgs := e.sender.all()
	if len(msgs) != 2 || msgs[0].dest != "ops" || msgs[1].dest != "ops" || !strings.HasPrefix(msgs[0].subject, "BookmarksSync: Address blocked") {
		t.Fatalf("ops messages = %+v", msgs)
	}
	// Running again does not repeat anything: the cursor moved past the rows.
	e.svc.Step(ctx)
	if len(e.inbox(e.admin)) != 1 || len(e.sender.all()) != 2 {
		t.Fatal("audit rows processed twice")
	}
}

func TestHistoricalAuditRowsDoNotRaiseAlerts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Simulate an upgrade: audit rows written before 0019 ran. Reset the cursor to the
	// value the migration would compute, then add a newer row.
	res, _ := db.SQL().Exec(`INSERT INTO users(username,password_hash,is_admin,active,created_at) VALUES ('root','x',1,1,0)`)
	admin, _ := res.LastInsertId()
	db.SQL().Exec(`INSERT INTO ip_blocks(address,reason,failures,created_at,expires_at) VALUES ('192.0.2.1','failed_logins',20,1,2)`)
	db.SQL().Exec(`INSERT INTO security_audit(created_at,event,outcome,target_type,target_id) VALUES (1,'ip_blocked','success','ip_block',1)`)
	db.SQL().Exec(`UPDATE alert_cursor SET last_audit_id=(SELECT MAX(id) FROM security_audit)`)
	svc, _ := alerts.New(db.SQL(), alerts.Options{})
	svc.Step(ctx)
	items, _ := svc.List(ctx, admin, alerts.ListQuery{Limit: 10})
	if len(items) != 0 {
		t.Fatalf("historical audit raised alerts: %+v", items)
	}
}

func TestNewLoginCountryBaselineAndAlert(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.channel(e.alice, "email", "alice@example.test")
	e.login(e.alice, "203.0.113.7") // first ever: baseline, silent
	e.svc.Step(ctx)
	if items := e.inbox(e.alice); len(items) != 0 {
		t.Fatalf("first sign-in alerted: %+v", items)
	}
	e.login(e.alice, "203.0.113.7") // same place
	e.login(e.alice, "198.51.100.9")
	e.svc.Step(ctx)
	items := e.inbox(e.alice)
	if len(items) != 1 || items[0].Type != alerts.TypeNewLoginCountry || items[0].Params.Country != "FR" {
		t.Fatalf("inbox = %+v", items)
	}
	// New address alerts are off by default.
	for _, it := range items {
		if it.Type == alerts.TypeNewLoginIP {
			t.Fatal("new-address alert raised while off by default")
		}
	}
	msgs := e.sender.all()
	if len(msgs) != 1 || msgs[0].channel != "email" || msgs[0].dest != "alice@example.test" || !strings.Contains(msgs[0].body, "FR") {
		t.Fatalf("messages = %+v", msgs)
	}
	// Bob never receives Alice's alerts.
	if len(e.inbox(e.bob)) != 0 {
		t.Fatal("cross-user alert")
	}
}

func TestNewLoginIPWhenEnabled(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetPreferences(ctx, e.alice, false, []alerts.PreferenceUpdate{{Type: alerts.TypeNewLoginIP, InApp: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateAdminSettings(ctx, alerts.DefaultSettings(), []alerts.TypeUpdate{{Type: alerts.TypeNewLoginIP, Defaults: alerts.Defaults{Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	e.login(e.alice, "198.51.100.9")
	e.login(e.alice, "198.51.100.10") // same country, new address
	e.login(e.alice, "2001:db8:1:2::1")
	e.login(e.alice, "2001:db8:1:2::99") // same /64
	e.svc.Step(ctx)
	var ips []string
	for _, it := range e.inbox(e.alice) {
		if it.Type == alerts.TypeNewLoginIP {
			ips = append(ips, it.Params.IP)
		}
	}
	if len(ips) != 2 || ips[0] != "2001:db8:1:2::/64" || ips[1] != "198.51.100.10" {
		t.Fatalf("new address alerts = %v", ips)
	}
}

func TestCooldownFoldsRepeats(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.channel(e.alice, "telegram", "12345")
	if err := e.svc.SetPreferences(ctx, e.alice, false, []alerts.PreferenceUpdate{{Type: alerts.TypeAccountSecurity, InApp: true, Telegram: true}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeAccountSecurity, UserID: e.alice}); err != nil {
			t.Fatal(err)
		}
		e.clock.Add(time.Minute)
	}
	e.svc.Step(ctx)
	items := e.inbox(e.alice)
	if len(items) != 1 || items[0].Occurrences != 3 {
		t.Fatalf("inbox = %+v", items)
	}
	if n := len(e.sender.all()); n != 1 {
		t.Fatalf("sent %d messages, want 1", n)
	}
	// After the cooldown a new alert and message follow.
	e.clock.Add(31 * time.Minute)
	e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeAccountSecurity, UserID: e.alice})
	e.svc.Step(ctx)
	if len(e.inbox(e.alice)) != 2 || len(e.sender.all()) != 2 {
		t.Fatal("alert after cooldown not raised")
	}
}

func TestRetriesAreBoundedAndOutageDoesNotBlock(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.channel(e.alice, "email", "alice@example.test")
	e.svc.SetPreferences(ctx, e.alice, false, []alerts.PreferenceUpdate{{Type: alerts.TypeSharing, InApp: true, Email: true}})
	e.sender.failN = 100
	if err := e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeSharing, UserID: e.alice}); err != nil {
		t.Fatal(err) // provider state never fails raising the alert
	}
	for i := 0; i < 10; i++ {
		e.svc.Step(ctx)
		e.clock.Add(3 * time.Hour)
	}
	st, err := e.svc.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Failed != 1 || st.Pending != 0 || st.ByChannel["email"]["failed"] != 1 {
		t.Fatalf("stats = %+v", st)
	}
	var attempts int
	e.db.SQL().QueryRow(`SELECT attempts FROM alert_deliveries`).Scan(&attempts)
	if attempts != 5 {
		t.Fatalf("attempts = %d, want 5", attempts)
	}
	if len(e.inbox(e.alice)) != 1 {
		t.Fatal("in-app alert missing during outage")
	}
}

func TestRetrySucceedsAfterBackoff(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.channel(e.alice, "email", "alice@example.test")
	e.svc.SetPreferences(ctx, e.alice, false, []alerts.PreferenceUpdate{{Type: alerts.TypeSharing, InApp: true, Email: true}})
	e.sender.failN = 1
	e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeSharing, UserID: e.alice})
	e.svc.Step(ctx)
	e.svc.Step(ctx) // not yet due
	if len(e.sender.all()) != 0 {
		t.Fatal("retried before backoff")
	}
	e.clock.Add(61 * time.Second)
	e.svc.Step(ctx)
	if len(e.sender.all()) != 1 {
		t.Fatal("retry not delivered")
	}
}

func TestUnconfiguredProviderIsSkippedNotRetried(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.sender.missing["ops_email"] = true
	e.sender.missing["ops_telegram"] = true
	for i := 0; i < 20; i++ {
		e.fail("192.0.2.50")
	}
	e.svc.Step(ctx)
	st, _ := e.svc.Stats(ctx)
	if st.Skipped != 2 || st.Pending != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestRemovedChannelAndDisabledPreferenceSkipDelivery(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.channel(e.alice, "email", "alice@example.test")
	e.channel(e.alice, "telegram", "777")
	e.svc.SetPreferences(ctx, e.alice, false, []alerts.PreferenceUpdate{{Type: alerts.TypeSharing, InApp: true, Email: true, Telegram: true}})
	e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeSharing, UserID: e.alice})
	// Before the worker runs: the email channel is removed and Telegram turned off.
	e.db.SQL().Exec(`DELETE FROM notification_channels WHERE user_id=? AND kind='email'`, e.alice)
	e.svc.SetPreferences(ctx, e.alice, false, []alerts.PreferenceUpdate{{Type: alerts.TypeSharing, InApp: true, Email: true}})
	e.svc.Step(ctx)
	if len(e.sender.all()) != 0 {
		t.Fatalf("sent = %+v", e.sender.all())
	}
	rows, _ := e.db.SQL().Query(`SELECT channel,last_error FROM alert_deliveries ORDER BY channel`)
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var c, l string
		rows.Scan(&c, &l)
		got[c] = l
	}
	if got["email"] != "no_channel" || got["telegram"] != "disabled" {
		t.Fatalf("skip codes = %v", got)
	}
}

func TestAdminCanDisableTypeAndActorIsExcluded(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.sec.UpdateSettings(ctx, e.admin, security.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	e.svc.Step(ctx)
	if len(e.inbox(e.admin)) != 0 {
		t.Fatal("actor alerted about own change")
	}
	if items := e.inbox(e.admin2); len(items) != 1 || items[0].Type != alerts.TypeSecuritySettingsChanged {
		t.Fatalf("other admin inbox = %+v", items)
	}
	if _, err := e.svc.UpdateAdminSettings(ctx, alerts.DefaultSettings(), []alerts.TypeUpdate{{Type: alerts.TypeFailedLoginBlock, Defaults: alerts.Defaults{Enabled: false}}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		e.fail("203.0.113.7")
	}
	e.svc.Step(ctx)
	if len(e.inbox(e.admin2)) != 1 || len(e.sender.all()) != 0 {
		t.Fatal("disabled type still raised")
	}
}

func TestOpsNotAllowedForBackupTypes(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.UpdateAdminSettings(context.Background(), alerts.DefaultSettings(), []alerts.TypeUpdate{{Type: alerts.TypeBackupFailure, Defaults: alerts.Defaults{Enabled: true, Ops: true}}})
	if !errors.Is(err, alerts.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestUserCannotSetAdminTypesOrReadOthersAlerts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	err := e.svc.SetPreferences(ctx, e.alice, false, []alerts.PreferenceUpdate{{Type: alerts.TypeFailedLoginBlock, InApp: true}})
	if !errors.Is(err, alerts.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	prefs, _ := e.svc.Preferences(ctx, e.alice, false)
	for _, p := range prefs {
		if p.Audience != alerts.AudienceUser {
			t.Fatalf("user sees admin type %s", p.Type)
		}
	}
	e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeSharing, UserID: e.alice})
	id := e.inbox(e.alice)[0].ID
	if n, _ := e.svc.MarkRead(ctx, e.bob, []int64{id}, false); n != 0 {
		t.Fatal("bob marked alice's alert")
	}
	if err := e.svc.Delete(ctx, e.bob, id); !errors.Is(err, alerts.ErrNotFound) {
		t.Fatalf("bob delete err = %v", err)
	}
	if n, _ := e.svc.MarkRead(ctx, e.alice, nil, true); n != 1 {
		t.Fatal("mark all read")
	}
	if c, _ := e.svc.UnreadCount(ctx, e.alice); c != 0 {
		t.Fatalf("unread = %d", c)
	}
}

func TestPaginationAndRetention(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st := alerts.DefaultSettings()
	st.CooldownMinutes = 0
	st.InboxRetentionDays = 1
	if _, err := e.svc.UpdateAdminSettings(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeSharing, UserID: e.alice})
	}
	page1, _ := e.svc.List(ctx, e.alice, alerts.ListQuery{Limit: 3})
	page2, _ := e.svc.List(ctx, e.alice, alerts.ListQuery{Limit: 3, BeforeID: page1[2].ID})
	if len(page1) != 3 || len(page2) != 2 || page2[0].ID >= page1[2].ID {
		t.Fatalf("pages = %d, %d", len(page1), len(page2))
	}
	e.clock.Add(25 * time.Hour)
	e.svc.Step(ctx)
	if len(e.inbox(e.alice)) != 0 {
		t.Fatal("retention did not remove old alerts")
	}
}

func TestLegacyPreferencesMapToAlertTypes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SyncLegacyPreferences(ctx, e.alice, true, false); err != nil {
		t.Fatal(err)
	}
	prefs, _ := e.svc.Preferences(ctx, e.alice, false)
	got := map[string]alerts.Preference{}
	for _, p := range prefs {
		got[p.Type] = p
	}
	if !got[alerts.TypeAccountSecurity].Email || !got[alerts.TypeAccountSecurity].Telegram || got[alerts.TypeSharing].Email || !got[alerts.TypeSharing].InApp {
		t.Fatalf("prefs = %+v", got)
	}
}

func TestQueueIsBoundedAndValidated(t *testing.T) {
	e := newEnv(t)
	if e.svc.Queue(alerts.Event{Type: "nope"}) {
		t.Fatal("unknown type queued")
	}
	if e.svc.Queue(alerts.Event{Type: alerts.TypeFailedLoginBlock, Params: alerts.Params{IP: "<script>"}}) {
		t.Fatal("invalid params queued")
	}
	ok := 0
	for i := 0; i < 300; i++ {
		if e.svc.Queue(alerts.Event{Type: alerts.TypeSharing, UserID: e.alice}) {
			ok++
		}
	}
	if ok != 256 {
		t.Fatalf("queued %d, want 256", ok)
	}
	e.svc.Step(context.Background())
	st, _ := e.svc.Stats(context.Background())
	if st.Dropped != 44 {
		t.Fatalf("dropped = %d", st.Dropped)
	}
}

func TestInactiveUsersReceiveNothing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.db.SQL().Exec(`UPDATE users SET active=0 WHERE id=?`, e.admin2)
	e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeBackupFailure, Params: alerts.Params{Trigger: "manual"}})
	e.svc.Emit(ctx, alerts.Event{Type: alerts.TypeSharing, UserID: e.admin2})
	if len(e.inbox(e.admin2)) != 0 {
		t.Fatal("inactive account received alerts")
	}
	if items := e.inbox(e.admin); len(items) != 1 || items[0].Severity != alerts.SeverityCritical || !strings.Contains(items[0].Message, "manual backup") {
		t.Fatalf("admin inbox = %+v", items)
	}
}

func TestMessagesContainOnlyTemplatedText(t *testing.T) {
	for _, d := range alerts.Types() {
		title, msg := alerts.Render(d.Type, alerts.Params{IP: "192.0.2.1", Country: "DE", Count: 3, Account: 7})
		if title == "" || msg == "" || strings.ContainsAny(title+msg, "<>\x00") {
			t.Fatalf("%s renders %q / %q", d.Type, title, msg)
		}
	}
	for _, bad := range []alerts.Params{{IP: "evil.example"}, {Country: "de"}, {Country: "DEU"}, {Action: "drop"}, {Count: -1}, {IP: "2001:db8::1/48"}, {IP: "198.51.100.7/24"}} {
		if bad.Validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
