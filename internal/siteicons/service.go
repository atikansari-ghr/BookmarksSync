// Package siteicons keeps a background cache of bookmark site icons (favicons).
//
// Icons are discovered and fetched by an independent, bounded queue that never runs on a
// bookmark or sync write path: bookmark writes at most drop a URL into a non-blocking
// channel, and a paginated backfill reads committed bookmarks in short read transactions.
// The cache lives in a separate SQLite file (see store.go), so icon state can never change
// bookmark rows, timestamps, Floccus hashes or revisions, or roll back a bookmark write.
package siteicons

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Queue bounds. These are the spec's proposed limits; see DESIGN_NOTES for guesses.
const (
	DefaultConcurrency = 2
	SuccessTTL         = 7 * 24 * time.Hour
	FailureTTL         = 24 * time.Hour
	MaxFailureTTL      = 7 * 24 * time.Hour
	BlockedTTL         = 7 * 24 * time.Hour
	claimLease         = 2 * time.Minute
	scanPageSize       = 500
	scanPagesPerTick   = 20
	scanInterval       = time.Minute
	fullScanInterval   = 6 * time.Hour
	idlePoll           = 30 * time.Second
	RefreshCooldown    = 10 * time.Minute
	enqueueBuffer      = 256
)

// Cache entry states.
const (
	StatePending = "pending"
	StateOK      = "ok"
	StateMissing = "missing" // reachable but no usable icon, or a transient error
	StateBlocked = "blocked" // origin resolves to a non-public address (internal site)
)

// ErrRefreshTooSoon is returned when an admin refresh is requested within RefreshCooldown.
var ErrRefreshTooSoon = errors.New("icon refresh was requested recently")

// IconFetcher fetches one origin's sanitized PNG. *Fetcher implements it.
type IconFetcher interface {
	FetchIcon(ctx context.Context, origin string) ([]byte, error)
}

// Service runs the icon queue and answers lookups.
type Service struct {
	cache       *sql.DB
	bookmarks   *sql.DB
	fetcher     IconFetcher
	now         func() time.Time
	log         *slog.Logger
	concurrency int

	enqueue  chan string
	wake     chan struct{}
	scanWake chan struct{}
	enabled  atomic.Bool

	mu          sync.Mutex
	cursor      int64 // last bookmark id scanned
	passStart   time.Time
	fullPass    bool
	lastScan    time.Time
	lastFull    time.Time
	lastRefresh time.Time
	fetches     atomic.Int64
}

// Option customises a Service.
type Option func(*Service)

// WithClock sets the time source.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }

// WithConcurrency sets the number of fetch workers (default 2).
func WithConcurrency(n int) Option { return func(s *Service) { s.concurrency = n } }

// NewService builds a Service. bookmarks is the main database, which it only reads;
// cache is the icon cache from OpenCache.
func NewService(ctx context.Context, cache, bookmarks *sql.DB, fetcher IconFetcher, opts ...Option) (*Service, error) {
	s := &Service{cache: cache, bookmarks: bookmarks, fetcher: fetcher, now: time.Now, log: slog.Default(), concurrency: DefaultConcurrency,
		enqueue: make(chan string, enqueueBuffer), wake: make(chan struct{}, 1), scanWake: make(chan struct{}, 1)}
	for _, o := range opts {
		o(s)
	}
	if s.concurrency < 1 {
		s.concurrency = 1
	}
	var v string
	err := cache.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'enabled'`).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// Off until an administrator turns it on: enabling makes the server contact every
	// bookmarked public origin, which an upgrade should not start silently.
	s.enabled.Store(v == "1")
	return s, nil
}

func (s *Service) ms() int64 { return s.now().UnixMilli() }

// Enabled reports whether background fetching is on. Cached icons are served either way.
func (s *Service) Enabled() bool { return s.enabled.Load() }

// SetEnabled turns background fetching on or off and persists the choice in the cache.
func (s *Service) SetEnabled(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if _, err := s.cache.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('enabled', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, v); err != nil {
		return err
	}
	s.enabled.Store(on)
	if on {
		s.mu.Lock()
		s.cursor, s.fullPass, s.passStart = 0, true, s.now()
		s.mu.Unlock()
		select { // start the backfill now rather than at the next tick
		case s.scanWake <- struct{}{}:
		default:
		}
	}
	return nil
}

// Enqueue notes a committed bookmark URL for icon discovery. It never blocks and never
// touches a database: if the buffer is full the URL is left for the backfill.
func (s *Service) Enqueue(rawURL string) {
	if !s.enabled.Load() {
		return
	}
	select {
	case s.enqueue <- rawURL:
	default:
	}
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Lookup returns the cached PNG for the origin of rawURL. The caller must already have
// authorised access to the bookmark that holds rawURL.
func (s *Service) Lookup(ctx context.Context, rawURL string) ([]byte, bool, error) {
	origin, ok := Origin(rawURL)
	if !ok {
		return nil, false, nil
	}
	var png []byte
	err := s.cache.QueryRowContext(ctx, `SELECT png FROM icons WHERE key = ? AND state = 'ok' AND png IS NOT NULL`, Key(origin)).Scan(&png)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return png, true, nil
}

// Stats are queue counters safe to show administrators: no origins, URLs or users.
type Stats struct {
	Enabled       bool
	Origins       int64
	Cached        int64
	Missing       int64
	Blocked       int64
	Pending       int64
	Due           int64
	CacheBytes    int64
	Fetches       int64 // fetch attempts since start-up
	LastScanAt    time.Time
	LastFullAt    time.Time
	LastRefreshAt time.Time
}

// Stats reports queue and cache counters.
func (s *Service) Stats(ctx context.Context) (Stats, error) {
	st := Stats{Enabled: s.enabled.Load(), Fetches: s.fetches.Load()}
	now := s.ms()
	err := s.cache.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(state = 'ok'), 0), COALESCE(SUM(state = 'missing' OR state = 'error'), 0),
		COALESCE(SUM(state = 'blocked'), 0), COALESCE(SUM(state = 'pending'), 0),
		COALESCE(SUM(next_at <= ?), 0), COALESCE(SUM(LENGTH(png)), 0) FROM icons`, now).
		Scan(&st.Origins, &st.Cached, &st.Missing, &st.Blocked, &st.Pending, &st.Due, &st.CacheBytes)
	s.mu.Lock()
	st.LastScanAt, st.LastFullAt, st.LastRefreshAt = s.lastScan, s.lastFull, s.lastRefresh
	s.mu.Unlock()
	return st, err
}

// Refresh makes cached entries due now: only failed ones when all is false. It is
// bounded: at most once per RefreshCooldown, and fetching still goes through the
// same rate-limited queue.
func (s *Service) Refresh(ctx context.Context, all bool) (int64, error) {
	s.mu.Lock()
	if !s.lastRefresh.IsZero() && s.now().Sub(s.lastRefresh) < RefreshCooldown {
		s.mu.Unlock()
		return 0, ErrRefreshTooSoon
	}
	s.lastRefresh = s.now()
	s.mu.Unlock()
	q := `UPDATE icons SET next_at = ?, failures = 0 WHERE state IN ('missing', 'error', 'blocked')`
	if all {
		q = `UPDATE icons SET next_at = ?, failures = 0`
	}
	res, err := s.cache.ExecContext(ctx, q, s.ms())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	s.poke()
	return n, nil
}

// Run scans and fetches until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1 + s.concurrency)
	go func() { defer wg.Done(); s.runScanner(ctx) }()
	for i := 0; i < s.concurrency; i++ {
		go func() { defer wg.Done(); s.runWorker(ctx) }()
	}
	wg.Wait()
}

func (s *Service) runScanner(ctx context.Context) {
	s.mu.Lock()
	s.fullPass, s.passStart = true, s.now()
	s.mu.Unlock()
	t := time.NewTicker(scanInterval)
	defer t.Stop()
	for {
		if s.enabled.Load() {
			if err := s.ScanOnce(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("site icon backfill failed", "error", err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case u := <-s.enqueue:
			if err := s.note(ctx, []string{u}); err != nil && ctx.Err() == nil {
				s.log.Warn("site icon enqueue failed", "error", err.Error())
			}
			s.poke()
		case <-s.scanWake:
		case <-t.C:
		}
	}
}

// ScanOnce reads up to scanPagesPerTick pages of committed bookmarks after the cursor and
// records their origins. When a full pass reaches the end, origins no longer referenced by
// any live bookmark are garbage-collected. Each page is its own short read; nothing is
// written to the bookmark database.
func (s *Service) ScanOnce(ctx context.Context) error {
	s.mu.Lock()
	if s.now().Sub(s.lastFull) >= fullScanInterval && !s.fullPass {
		s.cursor, s.fullPass, s.passStart = 0, true, s.now()
	}
	cursor, full, passStart := s.cursor, s.fullPass, s.passStart
	s.mu.Unlock()
	for page := 0; page < scanPagesPerTick; page++ {
		rows, err := s.bookmarks.QueryContext(ctx, `SELECT id, url FROM bookmarks WHERE id > ? AND deleted_at IS NULL ORDER BY id LIMIT ?`, cursor, scanPageSize)
		if err != nil {
			return err
		}
		var urls []string
		n := 0
		for rows.Next() {
			var u string
			if err := rows.Scan(&cursor, &u); err != nil {
				rows.Close()
				return err
			}
			urls = append(urls, u)
			n++
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := s.note(ctx, urls); err != nil {
			return err
		}
		s.mu.Lock()
		s.cursor, s.lastScan = cursor, s.now()
		s.mu.Unlock()
		if n > 0 {
			s.poke()
		}
		if n < scanPageSize {
			if full {
				// Every live bookmark's origin was touched since passStart.
				if _, err := s.cache.ExecContext(ctx, `DELETE FROM icons WHERE seen_at < ?`, passStart.UnixMilli()); err != nil {
					return err
				}
				s.mu.Lock()
				s.fullPass, s.lastFull = false, s.now()
				s.mu.Unlock()
			}
			return nil
		}
	}
	return nil
}

// note records origins in one short cache transaction: new origins become due now,
// known ones only have seen_at refreshed (used by garbage collection).
func (s *Service) note(ctx context.Context, urls []string) error {
	keys := map[string]string{}
	for _, u := range urls {
		if o, ok := Origin(u); ok {
			keys[Key(o)] = o
		}
	}
	if len(keys) == 0 {
		return nil
	}
	tx, err := s.cache.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.ms()
	for k, o := range keys {
		if _, err := tx.ExecContext(ctx, `INSERT INTO icons(key, origin, state, next_at, seen_at) VALUES (?, ?, 'pending', ?, ?)
			ON CONFLICT(key) DO UPDATE SET seen_at = excluded.seen_at`, k, o, now, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) runWorker(ctx context.Context) {
	t := time.NewTicker(idlePoll)
	defer t.Stop()
	for ctx.Err() == nil {
		did := false
		if s.enabled.Load() {
			var err error
			did, err = s.ProcessNext(ctx)
			if err != nil && ctx.Err() == nil {
				s.log.Warn("site icon fetch bookkeeping failed", "error", err.Error())
			}
		}
		if did {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-t.C:
		}
	}
}

// ProcessNext claims one due origin with a lease, fetches it and stores the outcome. It
// reports whether an origin was claimed. The claim and the result are separate short
// writes; no transaction is held during network I/O.
func (s *Service) ProcessNext(ctx context.Context) (bool, error) {
	now := s.ms()
	var key, origin string
	var failures int
	err := s.cache.QueryRowContext(ctx, `UPDATE icons SET next_at = ?
		WHERE key = (SELECT key FROM icons WHERE next_at <= ? ORDER BY next_at LIMIT 1)
		RETURNING key, origin, failures`, now+claimLease.Milliseconds(), now).Scan(&key, &origin, &failures)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.fetches.Add(1)
	png, ferr := s.fetcher.FetchIcon(ctx, origin)
	if ctx.Err() != nil {
		return true, nil // the lease expires and the origin is retried later
	}
	done := s.ms()
	switch {
	case ferr == nil:
		_, err = s.cache.ExecContext(ctx, `UPDATE icons SET state = 'ok', png = ?, failures = 0, fetched_at = ?, next_at = ? WHERE key = ?`,
			png, done, done+SuccessTTL.Milliseconds(), key)
	case errors.Is(ferr, ErrBlocked):
		_, err = s.cache.ExecContext(ctx, `UPDATE icons SET state = 'blocked', png = NULL, failures = 0, fetched_at = ?, next_at = ? WHERE key = ?`,
			done, done+BlockedTTL.Milliseconds(), key)
	default:
		// Keep a previously good icon while a refresh fails; retry with backoff.
		failures++
		_, err = s.cache.ExecContext(ctx, `UPDATE icons SET state = CASE WHEN png IS NULL THEN 'missing' ELSE 'ok' END,
			failures = ?, fetched_at = ?, next_at = ? WHERE key = ?`, failures, done, done+failureDelay(failures).Milliseconds(), key)
	}
	return true, err
}

// failureDelay is FailureTTL doubled for each further consecutive failure, capped.
func failureDelay(failures int) time.Duration {
	d := FailureTTL
	for i := 1; i < failures && d < MaxFailureTTL; i++ {
		d *= 2
	}
	return min(d, MaxFailureTTL)
}

// HostThrottle spaces requests to the same host. It is shared by all fetch workers.
type HostThrottle struct {
	gap  time.Duration
	mu   sync.Mutex
	next map[string]time.Time
}

// NewHostThrottle returns a throttle allowing one request per host every gap.
func NewHostThrottle(gap time.Duration) *HostThrottle {
	return &HostThrottle{gap: gap, next: map[string]time.Time{}}
}

// Wait blocks until host may be contacted again or ctx ends.
func (h *HostThrottle) Wait(ctx context.Context, host string) error {
	h.mu.Lock()
	now := time.Now()
	at := h.next[host]
	if at.Before(now) {
		at = now
	}
	h.next[host] = at.Add(h.gap)
	if len(h.next) > 4096 { // forget stale hosts
		for k, v := range h.next {
			if v.Before(now) {
				delete(h.next, k)
			}
		}
	}
	h.mu.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}
