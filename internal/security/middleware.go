package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/network"
)

type infoKey struct{}

// requestInfo carries the enforcement result from Enforce (inside the network gate)
// back to Observe (outside it). A request the gate refuses never reaches Enforce.
type requestInfo struct {
	ip       netip.Addr
	decision string
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Observe counts every request in the traffic aggregates. It must wrap the network
// gate so requests the gate refuses are counted too.
func (s *Service) Observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := &requestInfo{}
		rec := &statusRecorder{ResponseWriter: w}
		start := s.now()
		ctx, note := network.WithConnNote(r.Context())
		defer func() {
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			connDecision := info.decision
			if connDecision == "" {
				connDecision = DecisionDeniedNetwork
			}
			s.recordConnection(r, note, connDecision, status, start)
			if !s.Settings().TrafficEnabled {
				return
			}
			decision := info.decision
			ip := info.ip
			if decision == "" {
				decision = DecisionDeniedNetwork
				ip, _ = network.ResolveClientIP(r, s.opts.TrustedProxies)
			}
			s.countRequest(start, Category(r.URL.Path), status, s.country(ip), decision)
		}()
		next.ServeHTTP(rec, r.WithContext(context.WithValue(ctx, infoKey{}, info)))
	})
}

// Enforce refuses requests from blocked addresses with the same generic response as
// the network gate, before any route (UI, sync, API or health). It must run inside the
// gate so RemoteAddr holds the resolved client IP. Blocks win over trusted management
// networks: trust bypasses country checks, not abuse protection.
func (s *Service) Enforce(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := ClientIP(r)
		info, _ := r.Context().Value(infoKey{}).(*requestInfo)
		if info != nil {
			info.ip = ip
			info.decision = DecisionAllowed
		}
		if s.Blocked(ip) {
			if info != nil {
				info.decision = DecisionDeniedBlock
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "access_denied", "message": "access denied"}})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Run refreshes the block cache, flushes traffic aggregates and applies retention
// until ctx ends, then flushes once more.
func (s *Service) Run(ctx context.Context) {
	refresh := time.NewTicker(s.opts.RefreshInterval)
	flush := time.NewTicker(time.Minute)
	purge := time.NewTicker(time.Hour)
	defer refresh.Stop()
	defer flush.Stop()
	defer purge.Stop()
	s.purge(ctx)
	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			if err := s.FlushTraffic(flushCtx); err != nil {
				s.log.Warn("security: final traffic flush failed", "error", err.Error())
			}
			cancel()
			return
		case <-refresh.C:
			if err := s.Reload(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("security: block refresh failed", "error", err.Error())
			}
		case <-flush.C:
			if err := s.FlushTraffic(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("security: traffic flush failed", "error", err.Error())
				if s.opts.OnTrafficFailure != nil {
					s.opts.OnTrafficFailure(err)
				}
			}
		case <-purge.C:
			s.purge(ctx)
		}
	}
}

func (s *Service) purge(ctx context.Context) {
	n, err := s.Purge(ctx, 50)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("security: retention cleanup failed", "error", err.Error())
	} else if n > 0 {
		s.log.Info("security: retention cleanup", "rows", n)
	}
}
