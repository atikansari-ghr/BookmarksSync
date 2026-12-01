package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// Regular users must never see administrator guides: not in the index, not in search
// titles or snippets, and not through the article or image routes.
func TestHelpIsRoleSafe(t *testing.T) {
	e := newTEnv(t)
	root, alice := e.login(e.root), e.login(e.alice)

	if rec := e.do("GET", "/api/v1/help", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous index: %d", rec.Code)
	}
	rec := e.do("GET", "/api/v1/help", nil, alice.mods()...)
	if rec.Code != 200 {
		t.Fatalf("user index: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"audience":"admin"`) || decode(t, rec)["admin"] != false {
		t.Fatalf("user index lists administrator guides: %s", rec.Body.String())
	}
	rec = e.do("GET", "/api/v1/help", nil, root.mods()...)
	if !strings.Contains(rec.Body.String(), `"audience":"admin"`) || decode(t, rec)["admin"] != true {
		t.Fatalf("admin index lacks administrator guides: %s", rec.Body.String())
	}

	// "maxmind" appears only in an administrator guide.
	rec = e.do("GET", "/api/v1/help/search?q=maxmind", nil, alice.mods()...)
	if rec.Code != 200 || strings.Contains(strings.ToLower(rec.Body.String()), "maxmind") || strings.Contains(rec.Body.String(), `"admin"`) {
		t.Fatalf("user search leaked administrator content: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do("GET", "/api/v1/help/search?q=maxmind", nil, root.mods()...)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"slug":"network-access"`) {
		t.Fatalf("admin search: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/help/search?q="+strings.Repeat("a", 201), nil, alice.mods()...); rec.Code != 400 {
		t.Fatalf("long query: %d", rec.Code)
	}

	if rec := e.do("GET", "/api/v1/help/admin/articles/network-access", nil, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("user reads admin article: %d", rec.Code)
	}
	if rec := e.do("GET", "/api/v1/help/admin/images/anything.png", nil, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("user reads admin image: %d", rec.Code)
	}
	rec = e.do("GET", "/api/v1/help/admin/articles/network-access", nil, root.mods()...)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Keep this change") {
		t.Fatalf("admin article: %d", rec.Code)
	}
	rec = e.do("GET", "/api/v1/help/user/articles/account-security", nil, alice.mods()...)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Only administrators can change") {
		t.Fatalf("user article: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", "/api/v1/help/user/articles/..%2Fadmin%2Fusers", nil, alice.mods()...); rec.Code != 404 {
		t.Fatalf("traversal: %d", rec.Code)
	}
	if rec := e.do("GET", "/api/v1/help/user/articles/missing", nil, alice.mods()...); rec.Code != 404 {
		t.Fatalf("missing: %d", rec.Code)
	}
}

// A user article never links its reader to an administrator topic through "related".
func TestHelpRelatedHidesAdminTopicsFromUsers(t *testing.T) {
	e := newTEnv(t)
	alice := e.login(e.alice)
	for _, slug := range []string{"getting-started", "sign-in", "bookmarks", "sharing", "floccus", "account-security", "notifications"} {
		rec := e.do("GET", "/api/v1/help/user/articles/"+slug, nil, alice.mods()...)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", slug, rec.Code)
		}
		related, _ := decode(t, rec)["related"].([]any)
		for _, r := range related {
			if r.(map[string]any)["audience"] == "admin" {
				t.Fatalf("%s: related lists an administrator guide for a user", slug)
			}
		}
	}
}
