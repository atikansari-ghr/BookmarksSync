package api_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

func tagBookmark(t *testing.T, e *tenv, id int64, tags ...string) {
	t.Helper()
	sc, err := e.bm.PrivateScope(context.Background(), e.alice.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.bm.UpdateBookmark(context.Background(), sc, id, bookmarks.BookmarkUpdate{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
}

func TestTagManagerRoutes(t *testing.T) {
	e := newTEnv(t)
	f := favSetup(t, e) // visible: in a folder shared view-only with bob; hidden: private
	tagBookmark(t, e, f.visible, "work", "Work")
	tagBookmark(t, e, f.hidden, "work", "secret")
	alice := e.login(e.alice)

	got := decode(t, e.do("GET", "/api/v1/tags", nil, alice.mods()...))
	if got["total"].(float64) != 3 || got["hasMore"].(bool) || len(got["tags"].([]any)) != 3 {
		t.Fatalf("GET /tags = %v", got)
	}
	got = decode(t, e.do("GET", "/api/v1/tags?q=WOR&limit=1", nil, alice.mods()...))
	if got["total"].(float64) != 2 || !got["hasMore"].(bool) || got["limit"].(float64) != 1 {
		t.Fatalf("GET /tags?q=WOR&limit=1 = %v", got)
	}
	if rec := e.do("GET", "/api/v1/tags?limit=-1", nil, alice.mods()...); rec.Code != 400 {
		t.Fatalf("negative limit: %d", rec.Code)
	}

	// Preview, then rename.
	rec := e.do("POST", "/api/v1/tags/rename", map[string]any{"from": "work", "to": "job", "preview": true}, alice.mods()...)
	if rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	if got := decode(t, rec); got["affected"].(float64) != 2 || got["preview"] != true || got["scope"] != "private" {
		t.Fatalf("preview = %v", got)
	}
	got = decode(t, e.do("POST", "/api/v1/tags/rename", map[string]any{"from": "work", "to": "job"}, alice.mods()...))
	if got["affected"].(float64) != 2 || got["preview"] != false {
		t.Fatalf("rename = %v", got)
	}
	// Collision is 409; bad bodies are 400.
	if rec := e.do("POST", "/api/v1/tags/rename", map[string]any{"from": "Work", "to": "job"}, alice.mods()...); rec.Code != 409 {
		t.Fatalf("collision: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/tags/rename", map[string]any{"from": "job", "to": ""}, alice.mods()...); rec.Code != 400 {
		t.Fatalf("empty name: %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/tags/rename", map[string]any{"from": "job", "to": "x", "extra": 1}, alice.mods()...); rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	got = decode(t, e.do("POST", "/api/v1/tags/merge", map[string]any{"sources": []string{"Work", "secret"}, "target": "job"}, alice.mods()...))
	if got["affected"].(float64) != 2 {
		t.Fatalf("merge = %v", got)
	}
	got = decode(t, e.do("POST", "/api/v1/tags/assign", map[string]any{"bookmarkIds": []int64{f.visible, f.hidden}, "add": []string{"x"}, "remove": []string{"job"}}, alice.mods()...))
	if got["affected"].(float64) != 2 {
		t.Fatalf("assign = %v", got)
	}
	got = decode(t, e.do("POST", "/api/v1/tags/delete", map[string]any{"tags": []string{"x"}}, alice.mods()...))
	if got["affected"].(float64) != 2 {
		t.Fatalf("delete = %v", got)
	}
	// Bookmarks survive.
	if ids := listIDs(t, e, "/api/v1/bookmarks", alice.mods()...); len(ids) != 2 {
		t.Fatalf("bookmarks after tag delete = %v", ids)
	}

	// Bob (view-only share) can list the share's tags but not change or preview them,
	// and cannot reach alice's hidden bookmark.
	tagBookmark(t, e, f.visible, "shared-tag")
	bob := e.login(e.bob)
	q := fmt.Sprintf("?share=%d", f.share)
	got = decode(t, e.do("GET", "/api/v1/tags"+q, nil, bob.mods()...))
	if got["total"].(float64) != 1 {
		t.Fatalf("bob share tags = %v", got)
	}
	for _, body := range []map[string]any{
		{"from": "shared-tag", "to": "y"},
		{"from": "shared-tag", "to": "y", "preview": true},
	} {
		if rec := e.do("POST", "/api/v1/tags/rename"+q, body, bob.mods()...); rec.Code != 403 {
			t.Fatalf("viewer rename %v: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	// A read-only token cannot use tag actions at all.
	ro := e.token(e.alice, identity.ScopeBookmarksRead)
	if rec := e.do("POST", "/api/v1/tags/delete", map[string]any{"tags": []string{"shared-tag"}}, withBearer(ro)); rec.Code != 403 {
		t.Fatalf("read-only token delete: %d", rec.Code)
	}
}

func TestTagAssignInEditShareRejectsHiddenIDs(t *testing.T) {
	e := newTEnv(t)
	f := favSetup(t, e)
	ctx := context.Background()
	if _, err := e.bm.UpdateShare(ctx, e.alice.ID, f.share, identity.ModeEdit); err != nil {
		t.Fatal(err)
	}
	bob := e.login(e.bob)
	q := fmt.Sprintf("?share=%d", f.share)
	rec := e.do("POST", "/api/v1/tags/assign"+q, map[string]any{"bookmarkIds": []int64{f.visible, f.hidden}, "add": []string{"x"}}, bob.mods()...)
	if rec.Code != 404 {
		t.Fatalf("mixed hidden selection: %d %s", rec.Code, rec.Body.String())
	}
	got := decode(t, e.do("POST", "/api/v1/tags/assign"+q, map[string]any{"bookmarkIds": []int64{f.visible}, "add": []string{"x"}}, bob.mods()...))
	if got["affected"].(float64) != 1 || got["scope"] != "share" {
		t.Fatalf("share assign = %v", got)
	}
}

func TestShortcutRoutes(t *testing.T) {
	e := newTEnv(t)
	f := favSetup(t, e)
	alice := e.login(e.alice)
	bob := e.login(e.bob)

	rec := e.do("POST", "/api/v1/shortcuts", map[string]any{"alias": "vis", "kind": "bookmark", "bookmarkId": f.visible}, alice.mods()...)
	if rec.Code != 201 {
		t.Fatalf("create bookmark shortcut: %d %s", rec.Code, rec.Body.String())
	}
	fixed := decode(t, rec)
	if fixed["url"] != "https://visible.test/" || fixed["available"] != true || fixed["template"] != nil {
		t.Fatalf("fixed = %v", fixed)
	}
	rec = e.do("POST", "/api/v1/shortcuts", map[string]any{"alias": "wiki", "name": "Wikipedia", "kind": "search", "template": "https://en.wikipedia.org/w/index.php?search={query}"}, alice.mods()...)
	if rec.Code != 201 {
		t.Fatalf("create search shortcut: %d %s", rec.Code, rec.Body.String())
	}
	wikiID := int64(decode(t, rec)["id"].(float64))
	if rec := e.do("POST", "/api/v1/shortcuts", map[string]any{"alias": "WIKI", "kind": "search", "template": "https://x.test/?q={query}"}, alice.mods()...); rec.Code != 409 {
		t.Fatalf("alias collision: %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/shortcuts", map[string]any{"alias": "js", "kind": "search", "template": "javascript:{query}"}, alice.mods()...); rec.Code != 400 {
		t.Fatalf("javascript template: %d", rec.Code)
	}
	// Bob can't bind alice's private bookmark, but can bind the one shared with him.
	if rec := e.do("POST", "/api/v1/shortcuts", map[string]any{"alias": "h", "kind": "bookmark", "bookmarkId": f.hidden}, bob.mods()...); rec.Code != 404 {
		t.Fatalf("bob binds hidden: %d", rec.Code)
	}
	rec = e.do("POST", "/api/v1/shortcuts", map[string]any{"alias": "team", "kind": "bookmark", "bookmarkId": f.visible}, bob.mods()...)
	if rec.Code != 201 {
		t.Fatalf("bob binds shared: %d %s", rec.Code, rec.Body.String())
	}
	bobCut := int64(decode(t, rec)["id"].(float64))

	got := decode(t, e.do("GET", "/api/v1/shortcuts", nil, alice.mods()...))
	if len(got["shortcuts"].([]any)) != 2 {
		t.Fatalf("list = %v", got)
	}
	got = decode(t, e.do("GET", "/api/v1/shortcuts?q=pedia", nil, alice.mods()...))
	if len(got["shortcuts"].([]any)) != 1 {
		t.Fatalf("filtered list = %v", got)
	}

	launch := func(s sess, input string) map[string]any {
		t.Helper()
		rec := e.do("POST", "/api/v1/shortcuts/launch", map[string]any{"input": input}, s.mods()...)
		if rec.Code != 200 {
			t.Fatalf("launch %q: %d %s", input, rec.Code, rec.Body.String())
		}
		return decode(t, rec)
	}
	if l := launch(alice, "wiki open shortest path"); l["status"] != "ok" || l["url"] != "https://en.wikipedia.org/w/index.php?search=open+shortest+path" {
		t.Fatalf("wiki launch = %v", l)
	}
	if l := launch(alice, "wiki"); l["status"] != "missing_query" || l["url"] != nil {
		t.Fatalf("missing query = %v", l)
	}
	if l := launch(alice, "VIS now"); l["status"] != "ok" || l["url"] != "https://visible.test/" || l["queryIgnored"] != true {
		t.Fatalf("fixed launch = %v", l)
	}
	if rec := e.do("POST", "/api/v1/shortcuts/launch", map[string]any{"input": "nope"}, alice.mods()...); rec.Code != 404 {
		t.Fatalf("unknown alias: %d", rec.Code)
	}
	// Bob's aliases are separate: "wiki" is not his.
	if rec := e.do("POST", "/api/v1/shortcuts/launch", map[string]any{"input": "wiki x"}, bob.mods()...); rec.Code != 404 {
		t.Fatalf("bob launches alice's alias: %d", rec.Code)
	}
	// Revoking the share disables bob's shortcut without exposing the URL or title.
	if err := e.bm.RevokeShare(context.Background(), e.alice.ID, f.shared, e.bob.ID); err != nil {
		t.Fatal(err)
	}
	got = decode(t, e.do("GET", fmt.Sprintf("/api/v1/shortcuts/%d", bobCut), nil, bob.mods()...))
	if got["available"] != false || got["url"] != nil || got["bookmarkTitle"] != nil {
		t.Fatalf("revoked shortcut = %v", got)
	}
	if l := launch(bob, "team"); l["status"] != "unavailable" || l["url"] != nil {
		t.Fatalf("revoked launch = %v", l)
	}

	// Per-user isolation for get/patch/delete.
	wiki := fmt.Sprintf("/api/v1/shortcuts/%d", wikiID)
	for _, m := range []string{"GET", "PATCH", "DELETE"} {
		var body any
		if m == "PATCH" {
			body = map[string]any{"name": "x"}
		}
		if rec := e.do(m, wiki, body, bob.mods()...); rec.Code != 404 {
			t.Fatalf("bob %s alice's shortcut: %d", m, rec.Code)
		}
	}
	got = decode(t, e.do("PATCH", wiki, map[string]any{"alias": "w", "template": "https://en.wikipedia.org/wiki/Special:Search/{query}"}, alice.mods()...))
	if got["alias"] != "w" {
		t.Fatalf("patch = %v", got)
	}
	if rec := e.do("PATCH", wiki, map[string]any{"bookmarkId": f.visible}, alice.mods()...); rec.Code != 400 {
		t.Fatalf("kind change: %d", rec.Code)
	}
	if rec := e.do("DELETE", wiki, nil, alice.mods()...); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := e.do("GET", wiki, nil, alice.mods()...); rec.Code != 404 {
		t.Fatalf("deleted get: %d", rec.Code)
	}
	// A read-only token can list and launch but not create.
	ro := e.token(e.alice, identity.ScopeBookmarksRead)
	if rec := e.do("GET", "/api/v1/shortcuts", nil, withBearer(ro)); rec.Code != 200 {
		t.Fatalf("ro list: %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/shortcuts/launch", map[string]any{"input": "vis"}, withBearer(ro)); rec.Code != 200 {
		t.Fatalf("ro launch: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/shortcuts", map[string]any{"alias": "z", "kind": "search", "template": "https://x.test/?q={query}"}, withBearer(ro)); rec.Code != 403 {
		t.Fatalf("ro create: %d", rec.Code)
	}
}
