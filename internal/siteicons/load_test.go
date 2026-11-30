package siteicons_test

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/siteicons"
)

// sanitizingFetcher simulates network latency and does the real decode/re-encode work.
type sanitizingFetcher struct {
	raw   []byte
	delay time.Duration
}

func (f sanitizingFetcher) FetchIcon(ctx context.Context, _ string) ([]byte, error) {
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return siteicons.Sanitize(f.raw)
}

// TestConcurrentBackfillLoad compares bookmark write latency (the operation a Floccus sync
// performs) with the icon queue disabled and enabled while a large synthetic backfill
// runs. It is a measurement, not a pass/fail gate beyond basic sanity, and only runs when
// BOOKMARKSYNC_ICON_LOADTEST=1. N defaults to 5000 bookmarks across 2500 origins.
func TestConcurrentBackfillLoad(t *testing.T) {
	if os.Getenv("BOOKMARKSYNC_ICON_LOADTEST") != "1" {
		t.Skip("set BOOKMARKSYNC_ICON_LOADTEST=1 to run the icon load measurement")
	}
	const n, writes = 5000, 300
	for _, enabled := range []bool{false, true} {
		e := newSEnv(t)
		e.svc, _ = siteicons.NewService(ctx, e.cache, e.db.SQL(), sanitizingFetcher{raw: pngBytes(t, 128, 128, color.NRGBA{R: 9, A: 255}), delay: 20 * time.Millisecond})
		for i := 0; i < n; i++ {
			e.add(fmt.Sprintf("https://load%d.example/p/%d", i%(n/2), i))
		}
		if err := e.svc.SetEnabled(ctx, enabled); err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { e.svc.Run(runCtx); close(done) }()
		var ms0, ms1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&ms0)
		lat := make([]time.Duration, 0, writes)
		start := time.Now()
		for i := 0; i < writes; i++ {
			t0 := time.Now()
			if _, err := e.bm.CreateBookmark(ctx, e.sc, bookmarks.BookmarkInput{URL: fmt.Sprintf("https://sync%d.example/", i), Title: "s", Folders: []int64{e.inbox}}); err != nil {
				t.Fatal(err)
			}
			lat = append(lat, time.Since(t0))
		}
		elapsed := time.Since(start)
		runtime.ReadMemStats(&ms1)
		st, _ := e.svc.Stats(ctx)
		cancel()
		<-done
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		t.Logf("icons enabled=%v: %d writes in %v (%.0f/s), p50=%v p95=%v p99=%v max=%v; icons cached during run=%d of %d origins, fetch attempts=%d, heap delta=%d KiB",
			enabled, writes, elapsed.Round(time.Millisecond), float64(writes)/elapsed.Seconds(),
			lat[len(lat)/2], lat[len(lat)*95/100], lat[len(lat)*99/100], lat[len(lat)-1],
			st.Cached, st.Origins, st.Fetches, (int64(ms1.HeapAlloc)-int64(ms0.HeapAlloc))/1024)
		if enabled && st.Fetches == 0 {
			t.Fatal("backfill made no progress")
		}
	}
}
