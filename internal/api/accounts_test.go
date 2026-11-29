package api_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/api"
	"github.com/atikansari-ghr/BookmarksSync/internal/auth"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/notifications"
)

// fakeMailer adds invitation delivery to the real notification admin service.
type fakeMailer struct {
	*notifications.Service
	mu    sync.Mutex
	fail  bool
	sent  []string // links
	addrs []string
}

func (m *fakeMailer) EmailConfigured() bool { return true }
func (m *fakeMailer) SendInvitation(_ context.Context, to, link string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("smtp down")
	}
	m.sent, m.addrs = append(m.sent, link), append(m.addrs, to)
	return nil
}
func (m *fakeMailer) lastToken(t *testing.T) string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		t.Fatal("no invitation sent")
	}
	link := m.sent[len(m.sent)-1]
	prefix := origin + "/auth/invite#token="
	if !strings.HasPrefix(link, prefix) {
		t.Fatalf("invitation link %q does not use the configured origin and a fragment", link)
	}
	return strings.TrimPrefix(link, prefix)
}

func newMailerEnv(t *testing.T) (*tenv, *fakeMailer) {
	t.Helper()
	m := &fakeMailer{}
	e := newTEnvWithOptions(t, nil, nil, func(o *api.Options) {
		m.Service = o.Notifications.(*notifications.Service)
		o.Notifications = m
	})
	return e, m
}

func sessionFrom(t *testing.T, rec *httptest.ResponseRecorder) sess {
	t.Helper()
	var c string
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == auth.SessionCookieName {
			c = ck.Value
		}
	}
	if c == "" {
		t.Fatalf("no session cookie in %d %s", rec.Code, rec.Body.String())
	}
	return sess{cookie: c, csrf: decode(t, rec)["csrfToken"].(string)}
}

func TestInvitationOverHTTP(t *testing.T) {
	e, m := newMailerEnv(t)
	root := e.login(e.root)
	rec := e.do("POST", "/api/v1/admin/users", map[string]any{"username": "carol", "fullName": "Carol Example", "method": "invitation", "email": "carol@example.com"}, root.mods()...)
	if rec.Code != 201 {
		t.Fatalf("invite: %d %s", rec.Code, rec.Body.String())
	}
	body := decode(t, rec)
	inv, _ := body["invitation"].(map[string]any)
	if body["state"] != "pending" || body["active"] != false || inv["delivery"] != "sent" || inv["state"] != "open" || body["temporaryPassword"] != nil {
		t.Fatalf("invite response = %v", body)
	}
	if strings.Contains(rec.Body.String(), "bmi1.") {
		t.Fatal("the invitation token was shown to the administrator")
	}
	token := m.lastToken(t)
	if strings.Contains(e.logs.String(), token) {
		t.Fatal("the invitation token was logged")
	}
	// A pending account cannot sign in.
	if rec := e.do("POST", "/api/v1/auth/login", map[string]string{"username": "carol", "password": pass}); rec.Code != 401 {
		t.Fatalf("pending login: %d", rec.Code)
	}
	// Inspect is read-only and repeatable; a cross-origin call is refused.
	for i := 0; i < 2; i++ {
		rec := e.do("POST", "/api/v1/auth/invitation/inspect", map[string]string{"token": token})
		if rec.Code != 200 || decode(t, rec)["username"] != "carol" {
			t.Fatalf("inspect: %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := e.do("POST", "/api/v1/auth/invitation/inspect", map[string]string{"token": token}, withHeader("Origin", "https://evil.example")); rec.Code != 403 {
		t.Fatalf("cross-origin inspect: %d", rec.Code)
	}
	rec = e.do("POST", "/api/v1/auth/invitation/accept", map[string]string{"token": token, "password": "carol's own passphrase"})
	if rec.Code != 200 {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body.String())
	}
	carol := sessionFrom(t, rec)
	if rec := e.do("GET", "/api/v1/me", nil, carol.mods()...); rec.Code != 200 || decode(t, rec)["email"] != "carol@example.com" {
		t.Fatalf("me after accept: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/auth/invitation/accept", map[string]string{"token": token, "password": "carol's own passphrase"}); rec.Code != 404 || errCode(t, rec) != "invitation_invalid" {
		t.Fatalf("replay: %d %s", rec.Code, rec.Body.String())
	}
}

func TestInvitationRequiresEmailAndReportsDeliveryFailure(t *testing.T) {
	plain := newTEnv(t)
	root := plain.login(plain.root)
	rec := plain.do("POST", "/api/v1/admin/users", map[string]any{"username": "carol", "method": "invitation", "email": "carol@example.com"}, root.mods()...)
	if rec.Code != 409 || errCode(t, rec) != "email_not_configured" {
		t.Fatalf("no email configured: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := plain.ids.GetUser(context.Background(), "carol"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatal("an account was created without a way to deliver the invitation")
	}

	e, m := newMailerEnv(t)
	root = e.login(e.root)
	m.fail = true
	rec = e.do("POST", "/api/v1/admin/users", map[string]any{"username": "carol", "method": "invitation", "email": "carol@example.com"}, root.mods()...)
	if rec.Code != 201 || decode(t, rec)["invitation"].(map[string]any)["delivery"] != "failed" {
		t.Fatalf("failed delivery: %d %s", rec.Code, rec.Body.String())
	}
	id := int64(decode(t, rec)["id"].(float64))
	path := "/api/v1/admin/users/" + itoa(id)
	m.fail = false
	rec = e.do("POST", path+"/invitation", map[string]any{"email": "carol@example.org"}, root.mods()...)
	if rec.Code != 200 || decode(t, rec)["invitation"].(map[string]any)["delivery"] != "sent" || m.addrs[len(m.addrs)-1] != "carol@example.org" {
		t.Fatalf("resend: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do("GET", "/api/v1/admin/users?state=pending", nil, root.mods()...)
	users := decode(t, rec)["users"].([]any)
	if rec.Code != 200 || len(users) != 1 || users[0].(map[string]any)["invitation"].(map[string]any)["email"] != "carol@example.org" {
		t.Fatalf("pending list: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("DELETE", path+"/invitation", nil, root.mods()...); rec.Code != 204 {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("PATCH", path, map[string]any{"active": true}, root.mods()...); rec.Code != 409 || errCode(t, rec) != "account_pending" {
		t.Fatalf("activating pending: %d %s", rec.Code, rec.Body.String())
	}
	// Explicitly switching to a temporary password activates the account.
	rec = e.do("POST", path+"/temporary-password", nil, root.mods()...)
	if rec.Code != 200 || len(decode(t, rec)["temporaryPassword"].(string)) != 20 {
		t.Fatalf("switch to temporary password: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", path+"/invitation", map[string]any{}, root.mods()...); rec.Code != 409 || errCode(t, rec) != "account_not_pending" {
		t.Fatalf("resend after activation: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTemporaryPasswordRestrictsTheSessionOverHTTP(t *testing.T) {
	e := newTEnv(t)
	root := e.login(e.root)
	rec := e.do("POST", "/api/v1/admin/users", map[string]any{"username": "carol", "fullName": "Carol", "method": "temporary"}, root.mods()...)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	body := decode(t, rec)
	temp, _ := body["temporaryPassword"].(string)
	if len(temp) != 20 || body["passwordChangeRequired"] != true || body["state"] != "active" || body["fullName"] != "Carol" {
		t.Fatalf("create response = %v", body)
	}
	if strings.Contains(e.logs.String(), temp) {
		t.Fatal("temporary password was logged")
	}
	rec = e.do("POST", "/api/v1/auth/login", map[string]string{"username": "carol", "password": temp})
	if rec.Code != 200 || decode(t, rec)["passwordChangeRequired"] != true {
		t.Fatalf("temporary login: %d %s", rec.Code, rec.Body.String())
	}
	restricted := sessionFrom(t, rec)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/me"}, {"GET", "/api/v1/bookmarks"}, {"POST", "/api/v1/me/tokens"},
		{"POST", "/api/v1/me/connections"}, {"GET", "/api/v1/auth/sessions"}, {"GET", "/api/v1/auth/connect?flow=x"},
		{"POST", "/api/v1/auth/reauthenticate"}, {"PATCH", "/api/v1/me/password"},
	} {
		rec := e.do(c.method, c.path, map[string]any{}, restricted.mods()...)
		if rec.Code != 403 || errCode(t, rec) != "password_change_required" {
			t.Errorf("%s %s from enrollment session: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do("GET", "/api/v1/auth/session", nil, restricted.mods()...); rec.Code != 200 || decode(t, rec)["passwordChangeRequired"] != true {
		t.Fatalf("session state: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/auth/enrollment/password", map[string]string{"newPassword": temp}, restricted.mods()...); rec.Code != 400 || errCode(t, rec) != "same_password" {
		t.Fatalf("same password: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do("POST", "/api/v1/auth/enrollment/password", map[string]string{"newPassword": "carol's own passphrase"}, restricted.mods()...)
	if rec.Code != 200 || decode(t, rec)["passwordChangeRequired"] != false {
		t.Fatalf("complete enrollment: %d %s", rec.Code, rec.Body.String())
	}
	full := sessionFrom(t, rec)
	if rec := e.do("GET", "/api/v1/me", nil, full.mods()...); rec.Code != 200 {
		t.Fatalf("me after enrollment: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/auth/session", nil, restricted.mods()...); rec.Code != 401 {
		t.Fatalf("old enrollment session: %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/auth/enrollment/password", map[string]string{"newPassword": "another passphrase!"}, full.mods()...); rec.Code != 409 || errCode(t, rec) != "enrollment_not_required" {
		t.Fatalf("enrollment from ordinary session: %d %s", rec.Code, rec.Body.String())
	}
	// Regular users cannot issue temporary passwords or edit profiles.
	alice := e.login(e.alice)
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/v1/admin/users/" + itoa(e.bob.ID) + "/temporary-password"},
		{"PATCH", "/api/v1/admin/users/" + itoa(e.alice.ID) + "/profile"},
		{"POST", "/api/v1/admin/users/" + itoa(e.bob.ID) + "/invitation"},
	} {
		if rec := e.do(c.method, c.path, map[string]any{"fullName": "x"}, alice.mods()...); rec.Code != 403 || errCode(t, rec) != "admin_required" {
			t.Errorf("%s %s as user: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
}

func TestProfileRenameRequiresConnectionAcknowledgement(t *testing.T) {
	e := newTEnv(t)
	root := e.login(e.root)
	_, secret, err := e.ids.CreateCredential(context.Background(), identity.NewCredential{UserID: e.bob.ID, Mode: identity.ModeEdit})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/admin/users/" + itoa(e.bob.ID) + "/profile"
	rec := e.do("PATCH", path, map[string]any{"username": "robert"}, root.mods()...)
	if rec.Code != 409 || errCode(t, rec) != "rename_affects_connections" || decode(t, rec)["connectionCount"] != float64(1) {
		t.Fatalf("unacknowledged rename: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("PATCH", path, map[string]any{"fullName": "Robert Example"}, root.mods()...); rec.Code != 200 || decode(t, rec)["fullName"] != "Robert Example" {
		t.Fatalf("full name only: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do("PATCH", path, map[string]any{"username": "robert", "acknowledgeConnectionImpact": true}, root.mods()...)
	if rec.Code != 200 || decode(t, rec)["username"] != "robert" || decode(t, rec)["connectionsNeedUpdate"] != float64(1) {
		t.Fatalf("acknowledged rename: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := e.ids.Authenticate(context.Background(), "robert", secret); err != nil {
		t.Fatalf("credential with new name: %v", err)
	}
	if rec := e.do("PATCH", path, map[string]any{"username": "ALICE", "acknowledgeConnectionImpact": true}, root.mods()...); rec.Code != 409 || errCode(t, rec) != "conflict" {
		t.Fatalf("case collision: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/admin/users?q=robert&role=user", nil, root.mods()...); rec.Code != 200 || len(decode(t, rec)["users"].([]any)) != 1 {
		t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/admin/users?role=owner", nil, root.mods()...); rec.Code != 400 {
		t.Fatalf("bad role filter: %d", rec.Code)
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
