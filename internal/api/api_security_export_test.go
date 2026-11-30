package api_test

import (
	"encoding/csv"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSecurityExportsAreProtectedAuditedAndRedacted(t *testing.T) {
	e := newTEnv(t)
	// Some audit and traffic data: a failed sign-in with a typed username that must
	// never reach the export, and a successful one.
	e.do("POST", "/api/v1/auth/login", map[string]string{"username": "secret-typed-name", "password": "wrong guess"}, withRemote("203.0.113.66:5555"))
	alice := e.login(e.alice)
	root := e.login(e.root)

	for _, path := range []string{"/api/v1/admin/security/audit/export", "/api/v1/admin/security/traffic/export"} {
		if rec := e.do("GET", path, nil, alice.mods()...); rec.Code != http.StatusForbidden {
			t.Errorf("non-admin %s = %d", path, rec.Code)
		}
		if rec := e.do("GET", path, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous %s = %d", path, rec.Code)
		}
		if rec := e.do("GET", path+"?days=0&hours=0", nil, root.mods()...); rec.Code != http.StatusBadRequest {
			t.Errorf("invalid range %s = %d", path, rec.Code)
		}
	}

	rec := e.do("GET", "/api/v1/admin/security/audit/export?days=7", nil, root.mods()...)
	if rec.Code != 200 {
		t.Fatalf("audit export = %d %s", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || !strings.HasPrefix(h.Get("Content-Disposition"), `attachment; filename="bookmarksync-audit-`) ||
		h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("audit export headers = %v", h)
	}
	body := rec.Body.String()
	if strings.Contains(body, "secret-typed-name") || strings.Contains(body, pass) {
		t.Fatalf("audit export leaked a typed username or password:\n%s", body)
	}
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(rows) < 3 || strings.Join(rows[0], ",") != "id,time_utc,event,outcome,method,actor_id,target_type,target_id,client_ip,country" {
		t.Fatalf("audit csv = %v %v", rows, err)
	}
	events := map[string]bool{}
	for _, r := range rows[1:] {
		events[r[2]] = true
	}
	if !events["login_failed"] || !events["login_succeeded"] || !events["audit_exported"] {
		t.Fatalf("audit export events = %v", events)
	}

	rec = e.do("GET", "/api/v1/admin/security/traffic/export?hours=24", nil, root.mods()...)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "hour_utc,category,status_class,country,decision,requests\n") {
		t.Fatalf("traffic export = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "/api/") || strings.Contains(rec.Body.String(), "?") {
		t.Fatalf("traffic export contains paths:\n%s", rec.Body.String())
	}

	// Both exports were audited.
	list := decode(t, e.do("GET", "/api/v1/admin/security/audit?event=traffic_exported", nil, root.mods()...))
	if items, _ := list["items"].([]any); len(items) != 1 {
		t.Fatalf("traffic export not audited: %v", list)
	}

	// A stale session must confirm its password first.
	e.clock.Advance(6 * time.Minute)
	for _, path := range []string{"/api/v1/admin/security/audit/export", "/api/v1/admin/security/traffic/export"} {
		stale := e.do("GET", path, nil, root.mods()...)
		if stale.Code != http.StatusForbidden || errCode(t, stale) != "reauthentication_required" {
			t.Fatalf("stale %s = %d %s", path, stale.Code, stale.Body.String())
		}
	}
}
