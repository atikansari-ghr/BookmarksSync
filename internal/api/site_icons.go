package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
	"github.com/atikansari-ghr/BookmarksSync/internal/siteicons"
)

// SiteIcons is the background icon cache (see internal/siteicons).
type SiteIcons interface {
	Lookup(context.Context, string) ([]byte, bool, error)
	Enqueue(string)
	Stats(context.Context) (siteicons.Stats, error)
	SetEnabled(context.Context, bool) error
	Refresh(context.Context, bool) (int64, error)
}

// noteIcon hands a just-committed bookmark URL to the icon queue. It never blocks and
// never fails the request.
func (a *API) noteIcon(rawURL string) {
	if a.icons != nil {
		a.icons.Enqueue(rawURL)
	}
}

func (a *API) serveSiteIcons(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v1/bookmarks/") && strings.HasSuffix(p, "/icon"):
		a.serveBookmarkIcon(w, r)
		return true
	case p == "/api/v1/admin/site-icons" || p == "/api/v1/admin/site-icons/refresh":
		a.serveAdminSiteIcons(w, r)
		return true
	}
	return false
}

// serveBookmarkIcon returns the cached icon of a bookmark the caller can see. Icons are
// addressed by bookmark id, never by site, so the endpoint cannot be used to learn which
// sites other users have bookmarked; an invisible bookmark and a missing icon are both 404.
func (a *API) serveBookmarkIcon(w http.ResponseWriter, r *http.Request) {
	id, err := requestID(r, "id")
	if err != nil {
		writeDomainError(w, bookmarks.ErrNotFound)
		return
	}
	sc, err := a.scope(r, false)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	b, err := a.bm.GetBookmark(r.Context(), sc, id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if a.icons == nil {
		server.WriteError(w, http.StatusNotFound, "not_found", "no icon")
		return
	}
	png, ok, err := a.icons.Lookup(r.Context(), b.URL)
	if err != nil {
		a.log.Warn("site icon lookup failed", "error", err.Error())
	}
	if err != nil || !ok {
		server.WriteError(w, http.StatusNotFound, "not_found", "no icon")
		return
	}
	sum := sha256.Sum256(png)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("ETag", etag)
	h.Set("Vary", "Cookie, Authorization")
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(png)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}

func siteIconStatsJSON(st siteicons.Stats) map[string]any {
	when := func(t time.Time) any {
		if t.IsZero() {
			return nil
		}
		return t.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"enabled": st.Enabled, "origins": st.Origins, "cached": st.Cached, "missing": st.Missing,
		"blocked": st.Blocked, "pending": st.Pending, "due": st.Due, "cacheBytes": st.CacheBytes,
		"fetchAttempts": st.Fetches, "lastScanAt": when(st.LastScanAt), "lastFullScanAt": when(st.LastFullAt),
		"lastRefreshAt": when(st.LastRefreshAt),
	}
}

// serveAdminSiteIcons reports safe queue counters (never origins or URLs), toggles
// background fetching and makes cached entries due again under a cooldown.
func (a *API) serveAdminSiteIcons(w http.ResponseWriter, r *http.Request) {
	if a.icons == nil {
		server.WriteError(w, http.StatusServiceUnavailable, "unavailable", "site icons are not available")
		return
	}
	ctx := r.Context()
	respond := func() {
		st, err := a.icons.Stats(ctx)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, siteIconStatsJSON(st))
	}
	switch {
	case r.URL.Path == "/api/v1/admin/site-icons" && r.Method == http.MethodGet:
		respond()
	case r.URL.Path == "/api/v1/admin/site-icons" && r.Method == http.MethodPatch:
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeJSON(w, r, &in) {
			return
		}
		if in.Enabled == nil {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "enabled is required")
			return
		}
		if err := a.icons.SetEnabled(ctx, *in.Enabled); err != nil {
			writeDomainError(w, err)
			return
		}
		respond()
	case r.URL.Path == "/api/v1/admin/site-icons/refresh" && r.Method == http.MethodPost:
		var in struct {
			Scope string `json:"scope"`
		}
		if !decodeJSON(w, r, &in) {
			return
		}
		if in.Scope != "failed" && in.Scope != "all" {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "scope must be failed or all")
			return
		}
		n, err := a.icons.Refresh(ctx, in.Scope == "all")
		if errors.Is(err, siteicons.ErrRefreshTooSoon) {
			server.WriteError(w, http.StatusTooManyRequests, "too_many_requests", "a refresh was requested recently; try again later")
			return
		}
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": n})
	default:
		server.WriteError(w, http.StatusNotFound, "not_found", "route not found")
	}
}
