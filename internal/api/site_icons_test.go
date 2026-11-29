package api_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/api"
	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/siteicons"
)

type fakeIcons struct {
	mu       sync.Mutex
	icons    map[string][]byte // origin -> png
	enqueued []string
	enabled  bool
	refresh  []bool
}

func (f *fakeIcons) Lookup(_ context.Context, raw string) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := siteicons.Origin(raw)
	if !ok {
		return nil, false, nil
	}
	p, ok := f.icons[o]
	return p, ok, nil
}
func (f *fakeIcons) Enqueue(u string) { f.mu.Lock(); f.enqueued = append(f.enqueued, u); f.mu.Unlock() }
func (f *fakeIcons) Stats(context.Context) (siteicons.Stats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return siteicons.Stats{Enabled: f.enabled, Origins: int64(len(f.icons)), Cached: int64(len(f.icons))}, nil
}
func (f *fakeIcons) SetEnabled(_ context.Context, on bool) error {
	f.mu.Lock()
	f.enabled = on
	f.mu.Unlock()
	return nil
}
func (f *fakeIcons) Refresh(_ context.Context, all bool) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.refresh) > 0 {
		return 0, siteicons.ErrRefreshTooSoon
	}
	f.refresh = append(f.refresh, all)
	return 3, nil
}

func tinyPNG(t *testing.T) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBookmarkIconIsAuthorizedAndSafelyServed(t *testing.T) {
	icons := &fakeIcons{icons: map[string][]byte{}}
	e := newTEnvWithOptions(t, nil, nil, func(o *api.Options) { o.SiteIcons = icons })
	f := linkSetup(t, e)
	icons.icons["https://alice-secret.example"] = tinyPNG(t)
	icons.icons["https://in-share.example"] = tinyPNG(t)
	alice, bob := e.login(e.alice), e.login(e.bob)

	path := "/api/v1/bookmarks/" + strconv.FormatInt(f.ids[0], 10) + "/icon"
	rec := e.do("GET", path, nil, alice.mods()...)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), icons.icons["https://alice-secret.example"]) {
		t.Fatalf("owner: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for k, want := range map[string]string{"X-Content-Type-Options": "nosniff", "Cache-Control": "private, max-age=86400"} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Error("missing sandbox CSP")
	}
	etag := rec.Header().Get("ETag")
	if rec := e.do("GET", path, nil, append(alice.mods(), withHeader("If-None-Match", etag))...); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("conditional: %d", rec.Code)
	}

	// Another user cannot see the bookmark, so cannot learn its icon either.
	if rec := e.do("GET", path, nil, bob.mods()...); rec.Code != 404 || rec.Header().Get("Content-Type") == "image/png" {
		t.Fatalf("other user: %d", rec.Code)
	}
	// A share recipient can see the icon of a shared bookmark in that share's scope only.
	shared := "/api/v1/bookmarks/" + strconv.FormatInt(f.inShare, 10) + "/icon"
	if rec := e.do("GET", shared+"?share="+strconv.FormatInt(f.viewShare, 10), nil, bob.mods()...); rec.Code != 200 {
		t.Fatalf("share recipient: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", shared, nil, bob.mods()...); rec.Code != 404 {
		t.Fatalf("share bookmark outside its scope: %d", rec.Code)
	}
	// No cached icon is an ordinary 404 so the client shows its fallback.
	missing := "/api/v1/bookmarks/" + strconv.FormatInt(f.ids[1], 10) + "/icon"
	if rec := e.do("GET", missing, nil, alice.mods()...); rec.Code != 404 {
		t.Fatalf("missing icon: %d", rec.Code)
	}
	// Tokens need bookmarks:read.
	if rec := e.do("GET", path, nil, withBearer(e.token(e.alice, identity.ScopeBookmarksRead))); rec.Code != 200 {
		t.Fatalf("read token: %d", rec.Code)
	}
	if rec := e.do("GET", path, nil, withBearer(e.token(e.alice, identity.ScopeSharesRead))); rec.Code != 403 {
		t.Fatalf("token without scope: %d", rec.Code)
	}
}

func TestBookmarkWritesEnqueueIconsAfterCommit(t *testing.T) {
	icons := &fakeIcons{icons: map[string][]byte{}}
	e := newTEnvWithOptions(t, nil, nil, func(o *api.Options) { o.SiteIcons = icons })
	alice := e.login(e.alice)
	sc, _ := e.bm.PrivateScope(context.Background(), e.alice.ID, true)
	kids, _ := e.bm.FolderTree(context.Background(), sc, bookmarks.RootID, 1)
	rec := e.do("POST", "/api/v1/bookmarks", map[string]any{"url": "https://new.example/a", "title": "n", "folders": []int64{kids[0].ID}}, alice.mods()...)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	id := int64(decode(t, rec)["id"].(float64))
	e.do("PATCH", "/api/v1/bookmarks/"+strconv.FormatInt(id, 10), map[string]any{"title": "renamed"}, alice.mods()...)
	e.do("PATCH", "/api/v1/bookmarks/"+strconv.FormatInt(id, 10), map[string]any{"url": "https://moved.example/"}, alice.mods()...)
	// A failed write enqueues nothing.
	e.do("POST", "/api/v1/bookmarks", map[string]any{"url": "https://bad.example/", "title": ""}, alice.mods()...)
	icons.mu.Lock()
	defer icons.mu.Unlock()
	if strings.Join(icons.enqueued, ",") != "https://new.example/a,https://moved.example/" {
		t.Fatalf("enqueued %v", icons.enqueued)
	}
}

func TestAdminSiteIconControls(t *testing.T) {
	icons := &fakeIcons{icons: map[string][]byte{"https://secret.example": tinyPNG(t)}}
	e := newTEnvWithOptions(t, nil, nil, func(o *api.Options) { o.SiteIcons = icons })
	root, alice := e.login(e.root), e.login(e.alice)
	if rec := e.do("GET", "/api/v1/admin/site-icons", nil, alice.mods()...); rec.Code != 403 {
		t.Fatalf("non-admin: %d", rec.Code)
	}
	rec := e.do("GET", "/api/v1/admin/site-icons", nil, root.mods()...)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	if m := decode(t, rec); m["enabled"] != false || m["cached"] != float64(1) {
		t.Fatalf("status body %v", m)
	}
	if rec := e.do("PATCH", "/api/v1/admin/site-icons", map[string]any{}, root.mods()...); rec.Code != 400 {
		t.Fatalf("missing enabled: %d", rec.Code)
	}
	if rec := e.do("PATCH", "/api/v1/admin/site-icons", map[string]any{"enabled": true}, root.mods()...); rec.Code != 200 || decode(t, rec)["enabled"] != true {
		t.Fatalf("enable: %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/admin/site-icons/refresh", map[string]any{"scope": "everything"}, root.mods()...); rec.Code != 400 {
		t.Fatalf("bad scope: %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/admin/site-icons/refresh", map[string]any{"scope": "failed"}, root.mods()...); rec.Code != 202 || decode(t, rec)["queued"] != float64(3) {
		t.Fatalf("refresh: %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/admin/site-icons/refresh", map[string]any{"scope": "all"}, root.mods()...); rec.Code != 429 {
		t.Fatalf("refresh cooldown: %d", rec.Code)
	}
}
