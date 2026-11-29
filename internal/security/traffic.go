package security

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Traffic decisions.
const (
	DecisionAllowed       = "allowed"
	DecisionDeniedNetwork = "denied_network" // refused by the country/address gate
	DecisionDeniedBlock   = "denied_block"   // refused by an address block
)

// maxTrafficKeys bounds the unflushed aggregate table. Dimensions are already low
// cardinality (7 categories x 5 classes x ~250 countries x 3 decisions per hour), so
// this only matters if flushing keeps failing.
const maxTrafficKeys = 50000

type trafficKey struct {
	hour     int64
	category string
	status   string
	country  string
	decision string
}

type trafficCounts struct {
	mu       sync.Mutex
	counts   map[trafficKey]int64
	recorded uint64 // requests counted since start
	dropped  uint64 // requests not counted because the table was full
	flushes  uint64
	flushErr uint64
	lastCost time.Duration // duration of the last flush
}

func newTrafficCounts() trafficCounts { return trafficCounts{counts: map[trafficKey]int64{}} }

// Category maps a request path to a fixed route category. Raw paths, query strings
// and resource identifiers are never stored.
func Category(path string) string {
	switch {
	case path == "/healthz" || path == "/readyz":
		return "health"
	case strings.HasPrefix(path, "/api/v1/admin/"):
		return "admin"
	case strings.HasPrefix(path, "/api/v1/auth/") || path == "/index.php/login/v2" || path == "/login/v2/poll":
		return "auth"
	case strings.HasPrefix(path, "/api/"):
		return "api"
	case strings.HasPrefix(path, "/index.php/apps/bookmarks/") || strings.HasPrefix(path, "/apps/bookmarks/") ||
		strings.HasPrefix(path, "/ocs/") || strings.HasPrefix(path, "/index.php/ocs/"):
		return "sync"
	case strings.HasPrefix(path, "/index.php") || strings.HasPrefix(path, "/remote.php"):
		return "other"
	}
	return "ui"
}

// StatusClass maps an HTTP status to its class.
func StatusClass(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "2xx"
	case code >= 300 && code < 400:
		return "3xx"
	case code >= 400 && code < 500:
		return "4xx"
	case code >= 500 && code < 600:
		return "5xx"
	}
	return "other"
}

// countRequest adds one request to the in-memory aggregates when traffic analytics
// are enabled.
func (s *Service) countRequest(at time.Time, category string, status int, country, decision string) {
	if !s.Settings().TrafficEnabled {
		return
	}
	if country == "" {
		country = "--"
	}
	k := trafficKey{hour: at.UTC().Truncate(time.Hour).UnixMilli(), category: category, status: StatusClass(status), country: country, decision: decision}
	t := &s.traffic
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.counts[k]; !ok && len(t.counts) >= maxTrafficKeys {
		t.dropped++
		return
	}
	t.counts[k]++
	t.recorded++
}

// FlushTraffic writes the in-memory aggregates in one short transaction.
func (s *Service) FlushTraffic(ctx context.Context) error {
	t := &s.traffic
	t.mu.Lock()
	pending := t.counts
	t.counts = make(map[trafficKey]int64, len(pending))
	t.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	start := time.Now()
	err := s.writeTraffic(ctx, pending)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lastCost = time.Since(start)
	t.flushes++
	if err != nil {
		t.flushErr++
		// Put the counts back so a transient failure loses nothing (bounded).
		for k, n := range pending {
			if _, ok := t.counts[k]; ok || len(t.counts) < maxTrafficKeys {
				t.counts[k] += n
			} else {
				t.dropped += uint64(n)
			}
		}
	}
	return err
}

func (s *Service) writeTraffic(ctx context.Context, pending map[trafficKey]int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO traffic_hourly(hour,category,status_class,country,decision,requests) VALUES (?,?,?,?,?,?)
		ON CONFLICT(hour,category,status_class,country,decision) DO UPDATE SET requests=requests+excluded.requests`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, n := range pending {
		if _, err := stmt.ExecContext(ctx, k.hour, k.category, k.status, k.country, k.decision, n); err != nil {
			return fmt.Errorf("security: write traffic: %w", err)
		}
	}
	return tx.Commit()
}

// TrafficStats describes the recorder itself, so administrators can see its cost.
type TrafficStats struct {
	Enabled            bool    `json:"enabled"`
	RecordedRequests   uint64  `json:"recordedRequests"`
	DroppedRequests    uint64  `json:"droppedRequests"`
	PendingKeys        int     `json:"pendingKeys"`
	Flushes            uint64  `json:"flushes"`
	FlushErrors        uint64  `json:"flushErrors"`
	LastFlushMillis    float64 `json:"lastFlushMillis"`
	FailureAuditDrops  uint64  `json:"failureAuditDropped"`
	TrackedAddresses   int     `json:"trackedAddresses"`
	ActiveBlocksCached int     `json:"activeBlocksCached"`
}

// Stats reports recorder counters.
func (s *Service) Stats() TrafficStats {
	s.mu.Lock()
	st := TrafficStats{Enabled: s.settings.TrafficEnabled, FailureAuditDrops: s.auditDropped, TrackedAddresses: len(s.failures), ActiveBlocksCached: len(s.blocks)}
	s.mu.Unlock()
	t := &s.traffic
	t.mu.Lock()
	defer t.mu.Unlock()
	st.RecordedRequests, st.DroppedRequests, st.PendingKeys = t.recorded, t.dropped, len(t.counts)
	st.Flushes, st.FlushErrors, st.LastFlushMillis = t.flushes, t.flushErr, float64(t.lastCost.Microseconds())/1000
	return st
}

// Count is one labelled total.
type Count struct {
	Key      string `json:"key"`
	Requests int64  `json:"requests"`
}

// HourPoint is one hour of the series.
type HourPoint struct {
	Hour     time.Time `json:"hour"`
	Requests int64     `json:"requests"`
	Denied   int64     `json:"denied"`
	Errors   int64     `json:"errors"` // 5xx
}

// TrafficSummary aggregates a time range. Countries are limited to the top 25 with the
// rest summed as "other".
type TrafficSummary struct {
	From         time.Time                   `json:"from"`
	To           time.Time                   `json:"to"`
	Total        int64                       `json:"total"`
	ByCategory   []Count                     `json:"byCategory"`
	ByStatus     []Count                     `json:"byStatus"`
	ByDecision   []Count                     `json:"byDecision"`
	ByCountry    []Count                     `json:"byCountry"`
	SyncErrors   int64                       `json:"syncErrors"`
	Hourly       []HourPoint                 `json:"hourly"`
	AuthOutcomes map[string]map[string]int64 `json:"authOutcomes"`
}

// Traffic summarizes [from, to). Pending counts are flushed first.
func (s *Service) Traffic(ctx context.Context, from, to time.Time) (TrafficSummary, error) {
	if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return TrafficSummary{}, fmt.Errorf("%w: invalid range", ErrInvalid)
	}
	if err := s.FlushTraffic(ctx); err != nil {
		s.log.Warn("security: traffic flush before summary failed", "error", err.Error())
	}
	sum := TrafficSummary{From: from.UTC(), To: to.UTC(), ByCategory: []Count{}, ByStatus: []Count{}, ByDecision: []Count{}, ByCountry: []Count{}, Hourly: []HourPoint{}}
	rows, err := s.db.QueryContext(ctx, `SELECT hour,category,status_class,country,decision,requests FROM traffic_hourly WHERE hour >= ? AND hour < ?`,
		from.UTC().Truncate(time.Hour).UnixMilli(), to.UnixMilli())
	if err != nil {
		return sum, err
	}
	defer rows.Close()
	cat, status, dec, country := map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	hours := map[int64]*HourPoint{}
	for rows.Next() {
		var k trafficKey
		var n int64
		if err := rows.Scan(&k.hour, &k.category, &k.status, &k.country, &k.decision, &n); err != nil {
			return sum, err
		}
		sum.Total += n
		cat[k.category] += n
		status[k.status] += n
		dec[k.decision] += n
		country[k.country] += n
		if k.category == "sync" && k.status == "5xx" {
			sum.SyncErrors += n
		}
		h := hours[k.hour]
		if h == nil {
			h = &HourPoint{Hour: time.UnixMilli(k.hour).UTC()}
			hours[k.hour] = h
		}
		h.Requests += n
		if k.decision != DecisionAllowed {
			h.Denied += n
		}
		if k.status == "5xx" {
			h.Errors += n
		}
	}
	if err := rows.Err(); err != nil {
		return sum, err
	}
	sum.ByCategory, sum.ByStatus, sum.ByDecision = sorted(cat, 0), sorted(status, 0), sorted(dec, 0)
	sum.ByCountry = sorted(country, 25)
	for _, h := range hours {
		sum.Hourly = append(sum.Hourly, *h)
	}
	sort.Slice(sum.Hourly, func(i, j int) bool { return sum.Hourly[i].Hour.Before(sum.Hourly[j].Hour) })
	if sum.AuthOutcomes, err = s.AuthOutcomes(ctx, from, to); err != nil {
		return sum, err
	}
	return sum, nil
}

// sorted orders counts descending (ties by key); limit > 0 folds the tail into "other".
func sorted(m map[string]int64, limit int) []Count {
	out := make([]Count, 0, len(m))
	for k, n := range m {
		out = append(out, Count{Key: k, Requests: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Requests != out[j].Requests {
			return out[i].Requests > out[j].Requests
		}
		return out[i].Key < out[j].Key
	})
	if limit > 0 && len(out) > limit {
		var rest int64
		for _, c := range out[limit:] {
			rest += c.Requests
		}
		out = append(out[:limit], Count{Key: "other", Requests: rest})
	}
	return out
}
