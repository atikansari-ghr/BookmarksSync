package siteicons_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image/color"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/siteicons"
)

// fakeFetcher answers from a table without any network and records what it was asked.
type fakeFetcher struct {
	mu      sync.Mutex
	calls   map[string]int
	results map[string]error
	icon    []byte
	delay   time.Duration
	active  atomic.Int32
	peak    atomic.Int32
}

func (f *fakeFetcher) FetchIcon(ctx context.Context, origin string) ([]byte, error) {
	n := f.active.Add(1)
	defer f.active.Add(-1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[origin]++
	if err, ok := f.results[origin]; ok {
		return nil, err
	}
	return f.icon, nil
}

func (f *fakeFetcher) count(origin string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[origin]
}

func (f *fakeFetcher) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

type senv struct {
	t     *testing.T
	db    *database.DB
	cache *sql.DB
	bm    *bookmarks.Service
	ids   *identity.Service
	f     *fakeFetcher
	svc   *siteicons.Service
	mu    sync.Mutex
	now   time.Time
	user  identity.User
	sc    bookmarks.Scope
	inbox int64
}

func (e *senv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *senv) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func newSEnv(t *testing.T, opts ...siteicons.Option) *senv {
	t.Helper()
	e := &senv{t: t, now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "bookmarksync.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cache, err := siteicons.OpenCache(ctx, siteicons.CachePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Close() })
	e.db, e.cache = db, cache
	e.ids = identity.New(db.SQL(), identity.WithPasswordCost(8*1024, 1, 1), identity.WithClock(e.clock))
	e.bm = bookmarks.New(db.SQL(), bookmarks.WithClock(e.clock))
	e.f = &fakeFetcher{calls: map[string]int{}, results: map[string]error{}, icon: pngBytes(t, 16, 16, color.NRGBA{R: 1, A: 255})}
	e.svc, err = siteicons.NewService(ctx, cache, db.SQL(), e.f, append([]siteicons.Option{siteicons.WithClock(e.clock)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	e.user, err = e.ids.CreateUser(ctx, "alice", "a perfectly fine password", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.bm.EnsureCollection(ctx, e.user.ID); err != nil {
		t.Fatal(err)
	}
	e.sc, err = e.bm.PrivateScope(ctx, e.user.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	kids, err := e.bm.FolderTree(ctx, e.sc, bookmarks.RootID, 1)
	if err != nil || len(kids) == 0 {
		t.Fatalf("roots %v %v", kids, err)
	}
	e.inbox = kids[0].ID
	return e
}

func (e *senv) add(url string) bookmarks.Bookmark {
	e.t.Helper()
	b, err := e.bm.CreateBookmark(ctx, e.sc, bookmarks.BookmarkInput{URL: url, Title: "t " + url, Folders: []int64{e.inbox}})
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

// drain runs the queue to completion without background goroutines.
func (e *senv) drain() {
	e.t.Helper()
	if err := e.svc.ScanOnce(ctx); err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i < 10000; i++ {
		did, err := e.svc.ProcessNext(ctx)
		if err != nil {
			e.t.Fatal(err)
		}
		if !did {
			return
		}
	}
	e.t.Fatal("queue did not drain")
}

func (e *senv) state(origin string) (state string, failures int, nextAt time.Time) {
	e.t.Helper()
	var next int64
	if err := e.cache.QueryRow(`SELECT state, failures, next_at FROM icons WHERE key = ?`, siteicons.Key(origin)).Scan(&state, &failures, &next); err != nil {
		e.t.Fatalf("state %s: %v", origin, err)
	}
	return state, failures, time.UnixMilli(next).UTC()
}

func TestBackfillDedupesOriginsAndCachesIcons(t *testing.T) {
	e := newSEnv(t)
	b := e.add("https://user:pw@shop.example/cart?session=secret#x")
	e.add("https://shop.example/other")
	e.add("https://SHOP.example:443/third")
	e.add("javascript:alert(1)")
	e.add("http://shop.example/") // a different origin (scheme)
	if err := e.svc.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if n := e.f.count("https://shop.example"); n != 1 {
		t.Fatalf("https origin fetched %d times, want 1", n)
	}
	if n := e.f.count("http://shop.example"); n != 1 {
		t.Fatalf("http origin fetched %d times, want 1", n)
	}
	if e.f.total() != 2 {
		t.Fatalf("fetches %v", e.f.calls)
	}
	png, ok, err := e.svc.Lookup(ctx, b.URL)
	if err != nil || !ok || len(png) == 0 {
		t.Fatalf("lookup: %v %v", ok, err)
	}
	if _, ok, _ := e.svc.Lookup(ctx, "javascript:alert(1)"); ok {
		t.Fatal("icon for a non-http URL")
	}
	// Cached for SuccessTTL: nothing is fetched again until it expires.
	e.advance(siteicons.SuccessTTL - time.Minute)
	e.drain()
	if e.f.total() != 2 {
		t.Fatalf("refetched early: %v", e.f.calls)
	}
	e.advance(2 * time.Minute)
	e.drain()
	if e.f.total() != 4 {
		t.Fatalf("not refreshed after TTL: %v", e.f.calls)
	}
}

func TestDisabledQueueFetchesNothing(t *testing.T) {
	e := newSEnv(t)
	e.add("https://a.example/")
	if e.svc.Enabled() {
		t.Fatal("icons must be off until an administrator enables them")
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	e.svc.Enqueue("https://b.example/")
	e.svc.Run(ctx)
	if e.f.total() != 0 {
		t.Fatalf("fetched while disabled: %v", e.f.calls)
	}
}

func TestFailuresBackOffAndBlockedOriginsUseLongCache(t *testing.T) {
	e := newSEnv(t)
	e.add("https://flaky.example/")
	e.add("http://intranet.example/")
	e.f.results["https://flaky.example"] = errors.New("timeout")
	e.f.results["http://intranet.example"] = siteicons.ErrBlocked
	e.svc.SetEnabled(ctx, true)
	start := e.clock()
	e.drain()
	if st, n, next := e.state("https://flaky.example"); st != "missing" || n != 1 || !next.Equal(start.Add(24*time.Hour)) {
		t.Fatalf("after 1 failure: %s %d %v", st, n, next)
	}
	if st, _, next := e.state("http://intranet.example"); st != "blocked" || !next.Equal(start.Add(siteicons.BlockedTTL)) {
		t.Fatalf("blocked: %s %v", st, next)
	}
	e.advance(24 * time.Hour)
	e.drain()
	if st, n, next := e.state("https://flaky.example"); st != "missing" || n != 2 || !next.Equal(e.clock().Add(48*time.Hour)) {
		t.Fatalf("after 2 failures: %s %d %v", st, n, next)
	}
	for i := 0; i < 6; i++ {
		e.advance(siteicons.MaxFailureTTL)
		e.drain()
	}
	if _, _, next := e.state("https://flaky.example"); next.Sub(e.clock()) != siteicons.MaxFailureTTL {
		t.Fatalf("backoff not capped: %v", next.Sub(e.clock()))
	}
	// A refresh failure keeps a previously good icon.
	delete(e.f.results, "https://flaky.example")
	if _, err := e.svc.Refresh(ctx, false); err != nil {
		t.Fatal(err)
	}
	e.drain()
	e.f.results["https://flaky.example"] = errors.New("down")
	e.advance(siteicons.SuccessTTL)
	e.drain()
	if st, _, _ := e.state("https://flaky.example"); st != "ok" {
		t.Fatalf("good icon dropped after a failed refresh: %s", st)
	}
}

func TestRefreshIsBoundedByCooldown(t *testing.T) {
	e := newSEnv(t)
	e.add("https://a.example/")
	e.f.results["https://a.example"] = errors.New("x")
	e.svc.SetEnabled(ctx, true)
	e.drain()
	if n, err := e.svc.Refresh(ctx, false); err != nil || n != 1 {
		t.Fatalf("refresh: %d %v", n, err)
	}
	if _, err := e.svc.Refresh(ctx, true); !errors.Is(err, siteicons.ErrRefreshTooSoon) {
		t.Fatalf("second refresh: %v", err)
	}
	e.advance(siteicons.RefreshCooldown)
	if _, err := e.svc.Refresh(ctx, true); err != nil {
		t.Fatal(err)
	}
}

func TestGarbageCollectsUnreferencedOrigins(t *testing.T) {
	e := newSEnv(t)
	gone := e.add("https://gone.example/")
	e.add("https://kept.example/")
	e.svc.SetEnabled(ctx, true)
	e.drain()
	if err := e.bm.DeleteBookmark(ctx, e.sc, gone.ID); err != nil {
		t.Fatal(err)
	}
	e.advance(7 * time.Hour) // past the full-scan interval
	e.drain()
	var n int
	e.cache.QueryRow(`SELECT COUNT(*) FROM icons WHERE key = ?`, siteicons.Key("https://gone.example")).Scan(&n)
	if n != 0 {
		t.Fatal("unreferenced origin kept")
	}
	if _, ok, _ := e.svc.Lookup(ctx, "https://kept.example/x"); !ok {
		t.Fatal("referenced origin collected")
	}
}

// snapshot captures everything that defines sync state: bookmark rows with their
// timestamps, placements, tags, folders and the Floccus root hash.
func snapshot(t *testing.T, e *senv) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT id, owner_id, url, title, COALESCE(deleted_at, -1), created_at, updated_at FROM bookmarks ORDER BY id`,
		`SELECT * FROM placements ORDER BY id`,
		`SELECT * FROM bookmark_tags ORDER BY bookmark_id, tag`,
		`SELECT * FROM folders ORDER BY id`,
	} {
		rows, err := e.db.SQL().Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(vals...))
		}
		rows.Close()
	}
	hash, err := e.bm.FolderHash(ctx, e.sc, bookmarks.RootID)
	if err != nil {
		t.Fatal(err)
	}
	return append(out, "hash="+hash)
}

func TestIconsNeverChangeSyncState(t *testing.T) {
	e := newSEnv(t)
	for i := 0; i < 50; i++ {
		e.add(fmt.Sprintf("https://site%d.example/page?q=%d", i%7, i))
	}
	before := snapshot(t, e)
	e.svc.SetEnabled(ctx, true)
	e.advance(time.Hour)
	e.drain()
	e.svc.Refresh(ctx, true)
	e.drain()
	if e.f.total() == 0 {
		t.Fatal("nothing fetched")
	}
	after := snapshot(t, e)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("sync state changed by icon processing:\nbefore %v\nafter  %v", before, after)
	}
	// The main schema holds no icon state at all.
	var n int
	e.db.SQL().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%icon%'`).Scan(&n)
	if n != 0 {
		t.Fatal("icon tables found in the bookmark database")
	}
}

func TestRunRespectsConcurrencyBound(t *testing.T) {
	e := newSEnv(t, siteicons.WithConcurrency(2))
	e.f.delay = 20 * time.Millisecond
	for i := 0; i < 12; i++ {
		e.add(fmt.Sprintf("https://c%d.example/", i))
	}
	e.svc.SetEnabled(ctx, true)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for e.f.total() < 12 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if e.f.total() != 12 {
		t.Fatalf("fetched %d of 12", e.f.total())
	}
	if p := e.f.peak.Load(); p > 2 {
		t.Fatalf("peak concurrency %d, want <= 2", p)
	}
}

func TestEnqueueReachesQueueWithoutBlocking(t *testing.T) {
	e := newSEnv(t)
	e.svc.SetEnabled(ctx, true)
	start := time.Now()
	for i := 0; i < 10000; i++ { // far beyond the buffer: must never block
		e.svc.Enqueue(fmt.Sprintf("https://q%d.example/", i))
	}
	if time.Since(start) > time.Second {
		t.Fatal("Enqueue blocked")
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { e.svc.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for e.f.count("https://q0.example") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if e.f.count("https://q0.example") == 0 {
		t.Fatal("enqueued URL never fetched")
	}
}

func TestStatsExposeNoOrigins(t *testing.T) {
	e := newSEnv(t)
	e.add("https://private-hobby.example/")
	e.svc.SetEnabled(ctx, true)
	e.drain()
	st, err := e.svc.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Origins != 1 || st.Cached != 1 || !st.Enabled {
		t.Fatalf("stats %+v", st)
	}
	if strings.Contains(fmt.Sprintf("%+v", st), "private-hobby") {
		t.Fatal("stats leak an origin")
	}
}

func TestCacheSurvivesReopenAndRebuildsWhenCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := siteicons.CachePath(dir)
	db, err := siteicons.OpenCache(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`UPDATE meta SET value = '999' WHERE key = 'schema'`)
	db.Close()
	db, err = siteicons.OpenCache(ctx, path)
	if err != nil {
		t.Fatalf("incompatible cache not rebuilt: %v", err)
	}
	defer db.Close()
	var v string
	db.QueryRow(`SELECT value FROM meta WHERE key = 'schema'`).Scan(&v)
	if v != "1" {
		t.Fatalf("schema %q", v)
	}
}
