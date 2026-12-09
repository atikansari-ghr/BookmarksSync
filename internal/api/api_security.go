package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/security"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

const securityPrefix = "/api/v1/admin/security/"

// serveSecurity answers the administrator abuse-protection, audit and traffic routes.
// Without a configured security service they answer 503.
func (a *API) serveSecurity(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if len(p) < len(securityPrefix) || p[:len(securityPrefix)] != securityPrefix {
		return false
	}
	if a.security == nil {
		server.WriteError(w, http.StatusServiceUnavailable, "not_configured", "security protection is not configured")
		return true
	}
	actor := principalFrom(r).user.ID
	switch {
	case p == securityPrefix+"settings" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, securitySettingsJSON(a.security.Settings()))
	case p == securityPrefix+"settings" && r.Method == http.MethodPut:
		var in security.Settings
		if !decodeRequiredJSON(w, r, &in, "failureThreshold", "failureWindowMinutes", "blockMinutes", "auditRetentionDays", "trafficEnabled", "trafficRetentionDays") {
			return true
		}
		st, err := a.security.UpdateSettings(r.Context(), actor, in)
		if err != nil {
			writeSecurityError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, securitySettingsJSON(st))
	case p == securityPrefix+"connections" && r.Method == http.MethodGet:
		decision := r.URL.Query().Get("decision")
		if decision != "" && decision != "all" && decision != "allowed" && decision != "denied" {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "decision must be all, allowed or denied")
			return true
		}
		if decision == "all" {
			decision = ""
		}
		limit, err := queryInt(r, "limit", 200)
		if err != nil || limit < 1 || limit > 500 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "limit must be 1-500")
			return true
		}
		report := a.security.Connections(decision, int(limit))
		if ip := security.ClientIP(r); ip.IsValid() {
			report.YourAddress = ip.String()
		}
		writeJSON(w, http.StatusOK, report)
	case p == securityPrefix+"connections" && r.Method == http.MethodDelete:
		a.security.ClearConnections()
		empty(w)
	case p == securityPrefix+"blocks" && r.Method == http.MethodGet:
		limit, err := queryInt(r, "limit", 100)
		if err != nil || limit < 1 || limit > 500 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "limit must be 1-500")
			return true
		}
		history := r.URL.Query().Get("history") == "true"
		blocks, err := a.security.ListBlocks(r.Context(), history, int(limit))
		if err != nil {
			writeSecurityError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": blocks, "yourAddress": security.AddressKey(security.ClientIP(r))})
	case p == securityPrefix+"blocks" && r.Method == http.MethodPost:
		var in struct {
			Address string `json:"address"`
			Minutes int    `json:"minutes"`
			Note    string `json:"note"`
		}
		if !decodeRequiredJSON(w, r, &in, "address", "minutes") {
			return true
		}
		key, err := security.ParseAddress(in.Address)
		if err != nil {
			writeSecurityError(w, err)
			return true
		}
		if ip := security.ClientIP(r); ip.IsValid() && security.AddressKey(ip) == key {
			server.WriteError(w, http.StatusConflict, "own_address", "refusing to block the address you are signed in from")
			return true
		}
		b, err := a.security.CreateBlock(r.Context(), actor, key, in.Minutes, in.Note)
		if err != nil {
			writeSecurityError(w, err)
			return true
		}
		writeJSON(w, http.StatusCreated, b)
	case r.Method == http.MethodDelete && r.PathValue("id") != "" && p == securityPrefix+"blocks/"+r.PathValue("id"):
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			server.WriteError(w, http.StatusNotFound, "not_found", "resource not found")
			return true
		}
		b, err := a.security.Unblock(r.Context(), actor, id)
		if err != nil {
			writeSecurityError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, b)
	case p == securityPrefix+"audit" && r.Method == http.MethodGet:
		limit, err1 := queryInt(r, "limit", 100)
		before, err2 := queryInt(r, "before", 0)
		if err1 != nil || err2 != nil || limit < 1 || limit > 500 || before < 0 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "invalid audit query")
			return true
		}
		q := r.URL.Query()
		items, err := a.security.ListAudit(r.Context(), security.AuditQuery{Limit: int(limit), BeforeID: before, Event: q.Get("event"), Outcome: q.Get("outcome")})
		if err != nil {
			writeSecurityError(w, err)
			return true
		}
		var next *int64
		if len(items) == int(limit) {
			id := items[len(items)-1].ID
			next = &id
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextBefore": next, "retentionDays": a.security.Settings().AuditRetentionDays})
	case p == securityPrefix+"traffic" && r.Method == http.MethodGet:
		hours, err := queryInt(r, "hours", 24)
		if err != nil || hours < 1 || hours > 24*90 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "hours must be 1-2160")
			return true
		}
		to := a.now().UTC().Truncate(time.Hour).Add(time.Hour)
		sum, err := a.security.Traffic(r.Context(), to.Add(-time.Duration(hours)*time.Hour), to)
		if err != nil {
			writeSecurityError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"summary": sum, "recorder": a.security.Stats()})
	case p == securityPrefix+"audit/export" && r.Method == http.MethodGet:
		days, err := queryInt(r, "days", 30)
		if err != nil || days < 1 || days > 3650 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "days must be 1-3650")
			return true
		}
		since := a.now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
		a.serveCSVExport(w, r, security.EventAuditExported, "bookmarksync-audit", func(out io.Writer) (int, error) {
			return a.security.ExportAudit(r.Context(), out, since)
		})
	case p == securityPrefix+"traffic/export" && r.Method == http.MethodGet:
		hours, err := queryInt(r, "hours", 24)
		if err != nil || hours < 1 || hours > 24*90 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "hours must be 1-2160")
			return true
		}
		to := a.now().UTC().Truncate(time.Hour).Add(time.Hour)
		a.serveCSVExport(w, r, security.EventTrafficExported, "bookmarksync-traffic", func(out io.Writer) (int, error) {
			return a.security.ExportTraffic(r.Context(), out, to.Add(-time.Duration(hours)*time.Hour), to)
		})
	default:
		return false
	}
	return true
}

// serveCSVExport answers a protected administrator export: recent sign-in is enforced
// by the route table, the export is audited before any data leaves, and the response
// is an uncacheable attachment that browsers will not sniff or render.
func (a *API) serveCSVExport(w http.ResponseWriter, r *http.Request, event, name string, write func(io.Writer) (int, error)) {
	if err := a.security.Record(r.Context(), security.Event{Event: event, Outcome: security.OutcomeSuccess,
		ActorID: principalFrom(r).user.ID, TargetType: "system", IP: security.ClientIP(r)}); err != nil {
		a.log.Warn("export audit failed", "event", event, "error", err)
		server.WriteError(w, http.StatusServiceUnavailable, "audit_unavailable", "the export could not be audited, so it was not started")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+name+"-"+a.now().UTC().Format("20060102-1504")+`.csv"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Referrer-Policy", "no-referrer")
	if _, err := write(w); err != nil {
		// Headers are gone; the truncated body is all that can signal the failure.
		a.log.Warn("export failed", "event", event, "error", err)
	}
}

func securitySettingsJSON(st security.Settings) map[string]any {
	return map[string]any{"settings": st, "auditKeptForever": st.AuditRetentionDays == 0}
}

func writeSecurityError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, security.ErrInvalid):
		server.WriteError(w, http.StatusBadRequest, "validation_failed", err.Error())
	case errors.Is(err, security.ErrNotFound):
		server.WriteError(w, http.StatusNotFound, "not_found", "resource not found")
	default:
		writeDomainError(w, err)
	}
}
