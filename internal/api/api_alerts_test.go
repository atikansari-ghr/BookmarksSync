package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAlertRoutesRequireSessionAndAdmin(t *testing.T) {
	e := newTEnv(t)
	alice := e.login(e.alice)
	if rec := e.do("GET", "/api/v1/me/alerts", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous inbox = %d", rec.Code)
	}
	if rec := e.do("GET", "/api/v1/admin/alerts", nil, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin settings = %d", rec.Code)
	}
	body := map[string]any{"inboxRetentionDays": 30, "cooldownMinutes": 10, "maxAttempts": 3}
	if rec := e.do("PUT", "/api/v1/admin/alerts", body, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin update = %d", rec.Code)
	}
}

func TestBlockAlertReachesAdminInboxOnly(t *testing.T) {
	e := newTEnv(t)
	const attacker = "203.0.113.66:5555"
	for i := range 20 {
		e.do("POST", "/api/v1/auth/login", map[string]string{"username": "alice", "password": "wrong guess"}, withRemote(attacker))
		if i == 9 {
			e.clock.Advance(16 * time.Minute)
		}
	}
	e.alerts.Step(context.Background())
	root := e.login(e.root)
	alice := e.login(e.alice)

	rec := e.do("GET", "/api/v1/me/alerts", nil, root.mods()...)
	body := decode(t, rec)
	items, _ := body["items"].([]any)
	if rec.Code != 200 || len(items) != 1 || body["unreadCount"].(float64) != 1 {
		t.Fatalf("root inbox = %d %s", rec.Code, rec.Body.String())
	}
	item := items[0].(map[string]any)
	if item["type"] != "failed_login_block" || !strings.Contains(item["message"].(string), "203.0.113.66") || strings.Contains(rec.Body.String(), "wrong guess") {
		t.Fatalf("alert = %v", item)
	}
	if rec := e.do("GET", "/api/v1/me/alerts", nil, alice.mods()...); !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("alice inbox = %s", rec.Body.String())
	}
	id := int64(item["id"].(float64))
	// Alice cannot touch root's alert.
	if rec := e.do("DELETE", "/api/v1/me/alerts/"+itoa(id), nil, alice.mods()...); rec.Code != http.StatusNotFound {
		t.Fatalf("alice delete = %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/me/alerts/read", map[string]any{"ids": []int64{id}}, alice.mods()...); !strings.Contains(rec.Body.String(), `"updated":0`) {
		t.Fatalf("alice mark read = %s", rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/me/alerts/read", map[string]any{"all": true}, root.mods()...); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"unreadCount":0`) {
		t.Fatalf("mark all = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/me/alerts?unread=true", nil, root.mods()...); !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("unread filter = %s", rec.Body.String())
	}
	if rec := e.do("DELETE", "/api/v1/me/alerts/"+itoa(id), nil, root.mods()...); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", rec.Code)
	}
	if rec := e.do("GET", "/api/v1/me/alerts?limit=0", nil, root.mods()...); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad limit = %d", rec.Code)
	}
}

func TestAlertPreferencesAndAdminSettingsOverHTTP(t *testing.T) {
	e := newTEnv(t)
	alice := e.login(e.alice)
	rec := e.do("GET", "/api/v1/me/alerts/preferences", nil, alice.mods()...)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "failed_login_block") || !strings.Contains(rec.Body.String(), "new_login_country") {
		t.Fatalf("alice prefs = %d %s", rec.Code, rec.Body.String())
	}
	bad := map[string]any{"preferences": []map[string]any{{"type": "failed_login_block", "inApp": true, "email": false, "telegram": false}}}
	if rec := e.do("PUT", "/api/v1/me/alerts/preferences", bad, alice.mods()...); rec.Code != http.StatusBadRequest {
		t.Fatalf("admin type for user = %d", rec.Code)
	}
	good := map[string]any{"preferences": []map[string]any{{"type": "new_login_ip", "inApp": true, "email": true, "telegram": false}}}
	rec = e.do("PUT", "/api/v1/me/alerts/preferences", good, alice.mods()...)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"type":"new_login_ip","audience":"user","severity":"info","available":false,"custom":true,"inApp":true,"email":true`) {
		t.Fatalf("save prefs = %d %s", rec.Code, rec.Body.String())
	}
	// The older switches stay in step with the per-type choices.
	if rec := e.do("PATCH", "/api/v1/me/notifications", map[string]any{"securityAlerts": true, "sharingAlerts": false}, alice.mods()...); rec.Code != 200 {
		t.Fatalf("legacy patch = %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do("GET", "/api/v1/me/alerts/preferences", nil, alice.mods()...)
	if !strings.Contains(rec.Body.String(), `"type":"account_security","audience":"user","severity":"info","available":true,"custom":true,"inApp":true,"email":true,"telegram":true`) {
		t.Fatalf("legacy sync = %s", rec.Body.String())
	}

	root := e.login(e.root)
	rec = e.do("GET", "/api/v1/admin/alerts", nil, root.mods()...)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"inboxRetentionDays":90`) || !strings.Contains(rec.Body.String(), `"delivery"`) {
		t.Fatalf("admin settings = %d %s", rec.Code, rec.Body.String())
	}
	update := map[string]any{"inboxRetentionDays": 30, "cooldownMinutes": 10, "maxAttempts": 3,
		"types": []map[string]any{{"type": "new_login_ip", "enabled": true, "inApp": true, "email": false, "telegram": false, "ops": false}}}
	rec = e.do("PUT", "/api/v1/admin/alerts", update, root.mods()...)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"inboxRetentionDays":30`) {
		t.Fatalf("admin update = %d %s", rec.Code, rec.Body.String())
	}
	update["maxAttempts"] = 0
	if rec := e.do("PUT", "/api/v1/admin/alerts", update, root.mods()...); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid admin update = %d", rec.Code)
	}
}

func TestAccountChangesRaiseInAppAlerts(t *testing.T) {
	e := newTEnv(t)
	alice := e.login(e.alice)
	root := e.login(e.root)
	// An administrator action on Alice's account: other admins and Alice are told, the
	// acting admin is not.
	rec := e.do("POST", "/api/v1/admin/users/"+itoa(e.alice.ID)+"/factor-reset", map[string]any{"totp": true}, root.mods()...)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("factor reset = %d %s", rec.Code, rec.Body.String())
	}
	e.alerts.Step(context.Background())
	if body := e.do("GET", "/api/v1/me/alerts", nil, root.mods()...).Body.String(); strings.Contains(body, "admin_account_change") {
		t.Fatalf("acting admin alerted: %s", body)
	}
	alice = e.login(e.alice) // the reset ended Alice's sessions
	if body := e.do("GET", "/api/v1/me/alerts", nil, alice.mods()...).Body.String(); !strings.Contains(body, "account_security") {
		t.Fatalf("alice not alerted: %s", body)
	}
}

func TestTemporaryPasswordSignInAlertsAdmins(t *testing.T) {
	e := newTEnv(t)
	root := e.login(e.root)
	rec := e.do("POST", "/api/v1/admin/users", map[string]any{"username": "carol", "fullName": "Carol", "method": "temporary"}, root.mods()...)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	body := decode(t, rec)
	temp, _ := body["temporaryPassword"].(string)
	carolID := int64(body["id"].(float64))
	if rec := e.do("POST", "/api/v1/auth/login", map[string]string{"username": "carol", "password": temp}); rec.Code != 200 {
		t.Fatalf("temporary login: %d %s", rec.Code, rec.Body.String())
	}
	e.alerts.Step(context.Background())
	got := e.do("GET", "/api/v1/me/alerts?type=temporary_access_login", nil, root.mods()...).Body.String()
	if !strings.Contains(got, `"account":`+itoa(carolID)) || strings.Contains(got, "Carol") || strings.Contains(got, temp) {
		t.Fatalf("admin inbox = %s", got)
	}
}
