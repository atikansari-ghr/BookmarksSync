package api_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func withRemote(addr string) mod { return func(r *http.Request) { r.RemoteAddr = addr } }

func TestSecurityRoutesRequireAdmin(t *testing.T) {
	e := newTEnv(t)
	alice := e.login(e.alice)
	for _, rt := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/security/settings"}, {"GET", "/api/v1/admin/security/blocks"},
		{"GET", "/api/v1/admin/security/audit"}, {"GET", "/api/v1/admin/security/traffic"},
	} {
		if rec := e.do(rt.method, rt.path, nil, alice.mods()...); rec.Code != http.StatusForbidden {
			t.Errorf("non-admin %s %s = %d", rt.method, rt.path, rec.Code)
		}
	}
	if rec := e.do("GET", "/api/v1/admin/security/settings", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous settings = %d", rec.Code)
	}
}

func TestFailedLoginsBlockAddressUntilAdminUnblocks(t *testing.T) {
	e := newTEnv(t)
	const attacker = "203.0.113.66:5555"
	for i := range 20 {
		rec := e.do("POST", "/api/v1/auth/login", map[string]string{"username": "alice", "password": "wrong guess"}, withRemote(attacker))
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt %d = %d %s", i, rec.Code, rec.Body.String())
		}
		if rec.Code == http.StatusTooManyRequests {
			// The existing per-user+peer limiter (10 per 15 minutes) is stronger and kept;
			// spread attempts over usernames so the address-level threshold is reached.
			t.Fatalf("attempt %d rate limited before the address threshold", i)
		}
		if i == 9 {
			e.clock.Advance(16 * time.Minute) // past the existing limiter window, inside the 60-minute block window
		}
	}
	// Even the right password, and every other route, is refused from the address.
	for _, path := range []string{"/api/v1/auth/login", "/api/v1/version"} {
		method := "GET"
		var body any
		if path == "/api/v1/auth/login" {
			method, body = "POST", map[string]string{"username": "alice", "password": pass}
		}
		rec := e.do(method, path, body, withRemote(attacker))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access_denied") {
			t.Fatalf("blocked %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	// Alice signs in from her own address: no account lockout.
	alice := e.login(e.alice)
	_ = alice
	root := e.login(e.root)
	list := e.do("GET", "/api/v1/admin/security/blocks", nil, root.mods()...)
	body := decode(t, list)
	items := body["items"].([]any)
	if list.Code != 200 || len(items) != 1 || items[0].(map[string]any)["address"] != "203.0.113.66" || body["yourAddress"] != "192.0.2.1" {
		t.Fatalf("blocks = %d %s", list.Code, list.Body.String())
	}
	id := int64(items[0].(map[string]any)["id"].(float64))
	if rec := e.do("DELETE", "/api/v1/admin/security/blocks/"+itoa(id), nil, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin unblock = %d", rec.Code)
	}
	if rec := e.do("DELETE", "/api/v1/admin/security/blocks/"+itoa(id), nil, root.mods()...); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"active":false`) {
		t.Fatalf("unblock = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("DELETE", "/api/v1/admin/security/blocks/"+itoa(id), nil, root.mods()...); rec.Code != 404 {
		t.Fatalf("second unblock = %d", rec.Code)
	}
	e.clock.Advance(16 * time.Minute)
	if rec := e.do("POST", "/api/v1/auth/login", map[string]string{"username": "alice", "password": pass}, withRemote(attacker)); rec.Code != 200 {
		t.Fatalf("login after unblock = %d %s", rec.Code, rec.Body.String())
	}

	audit := e.do("GET", "/api/v1/admin/security/audit?limit=100", nil, root.mods()...)
	text := audit.Body.String()
	if audit.Code != 200 || !strings.Contains(text, `"event":"ip_blocked"`) || !strings.Contains(text, `"event":"ip_unblocked"`) || !strings.Contains(text, `"event":"login_failed"`) {
		t.Fatalf("audit = %d %s", audit.Code, text)
	}
	if strings.Contains(text, "wrong guess") || strings.Contains(text, `"alice"`) || strings.Contains(text, pass) {
		t.Fatal("audit exposed submitted credentials")
	}
	if rec := e.do("GET", "/api/v1/admin/security/audit?event=ip_unblocked", nil, root.mods()...); !strings.Contains(rec.Body.String(), `"actorId":`+itoa(e.root.ID)) {
		t.Fatalf("unblock not attributed to the admin: %s", rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/admin/security/audit?limit=0", nil, root.mods()...); rec.Code != 400 {
		t.Fatalf("bad audit limit = %d", rec.Code)
	}
}

func TestManualBlocksAndSelfBlockGuard(t *testing.T) {
	e := newTEnv(t)
	root := e.login(e.root)
	if rec := e.do("POST", "/api/v1/admin/security/blocks", map[string]any{"address": "192.0.2.1", "minutes": 0}, root.mods()...); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "own_address") {
		t.Fatalf("self block = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/admin/security/blocks", map[string]any{"address": "10.0.0.0/8", "minutes": 0}, root.mods()...); rec.Code != 400 {
		t.Fatalf("CIDR block = %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/admin/security/blocks", map[string]any{"address": "198.51.100.9"}, root.mods()...); rec.Code != 400 {
		t.Fatalf("missing minutes = %d", rec.Code)
	}
	rec := e.do("POST", "/api/v1/admin/security/blocks", map[string]any{"address": "198.51.100.9", "minutes": 30, "note": "port scan"}, root.mods()...)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"reason":"manual"`) {
		t.Fatalf("manual block = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/version", nil, withRemote("198.51.100.9:1")); rec.Code != 403 {
		t.Fatalf("manually blocked client = %d", rec.Code)
	}
	e.clock.Advance(31 * time.Minute)
	if rec := e.do("GET", "/api/v1/version", nil, withRemote("198.51.100.9:1")); rec.Code != 200 {
		t.Fatalf("expired manual block still enforced: %d", rec.Code)
	}
}

func TestSecuritySettingsAndTraffic(t *testing.T) {
	e := newTEnv(t)
	root := e.login(e.root)
	rec := e.do("GET", "/api/v1/admin/security/settings", nil, root.mods()...)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"failureThreshold":20`) || !strings.Contains(rec.Body.String(), `"auditKeptForever":false`) {
		t.Fatalf("settings = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("PUT", "/api/v1/admin/security/settings", map[string]any{"failureThreshold": 20}, root.mods()...); rec.Code != 400 {
		t.Fatalf("partial settings = %d", rec.Code)
	}
	bad := map[string]any{"failureThreshold": 1, "failureWindowMinutes": 60, "blockMinutes": 60, "auditRetentionDays": 0, "trafficEnabled": true, "trafficRetentionDays": 30}
	if rec := e.do("PUT", "/api/v1/admin/security/settings", bad, root.mods()...); rec.Code != 400 {
		t.Fatalf("invalid settings = %d", rec.Code)
	}
	good := map[string]any{"failureThreshold": 5, "failureWindowMinutes": 30, "blockMinutes": 120, "auditRetentionDays": 0, "trafficEnabled": true, "trafficRetentionDays": 30}
	if rec := e.do("PUT", "/api/v1/admin/security/settings", good, root.mods()...); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"auditKeptForever":true`) {
		t.Fatalf("update settings = %d %s", rec.Code, rec.Body.String())
	}
	e.clock.Advance(10 * time.Minute) // outside the recent-auth window
	if rec := e.do("PUT", "/api/v1/admin/security/settings", good, root.mods()...); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
		t.Fatalf("stale session changed settings: %d", rec.Code)
	}
	traffic := e.do("GET", "/api/v1/admin/security/traffic?hours=2", nil, root.mods()...)
	text := traffic.Body.String()
	if traffic.Code != 200 || !strings.Contains(text, `"key":"auth"`) || !strings.Contains(text, `"key":"admin"`) || !strings.Contains(text, `"recordedRequests"`) {
		t.Fatalf("traffic = %d %s", traffic.Code, text)
	}
	if strings.Contains(text, "/api/v1") || strings.Contains(text, "192.0.2.1") {
		t.Fatalf("traffic exposed raw paths or addresses: %s", text)
	}
	if rec := e.do("GET", "/api/v1/admin/security/traffic?hours=0", nil, root.mods()...); rec.Code != 400 {
		t.Fatalf("bad hours = %d", rec.Code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
