package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/atikansari-ghr/BookmarksSync/internal/alerts"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

const (
	myAlertsPrefix    = "/api/v1/me/alerts"
	adminAlertsPrefix = "/api/v1/admin/alerts"
)

// serveAlerts answers the in-app alert inbox, per-user alert preferences and the
// administrator alert settings. Without a configured alert service they answer 503.
func (a *API) serveAlerts(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p != myAlertsPrefix && !strings.HasPrefix(p, myAlertsPrefix+"/") && p != adminAlertsPrefix {
		return false
	}
	if a.alerts == nil {
		server.WriteError(w, http.StatusServiceUnavailable, "not_configured", "alerts are not configured")
		return true
	}
	user := principalFrom(r).user
	switch {
	case p == myAlertsPrefix && r.Method == http.MethodGet:
		limit, err1 := queryInt(r, "limit", 50)
		before, err2 := queryInt(r, "before", 0)
		q := r.URL.Query()
		if err1 != nil || err2 != nil || limit < 1 || limit > 200 || before < 0 || (q.Get("unread") != "" && q.Get("unread") != "true" && q.Get("unread") != "false") {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "invalid alert query")
			return true
		}
		items, err := a.alerts.List(r.Context(), user.ID, alerts.ListQuery{Limit: int(limit), BeforeID: before, UnreadOnly: q.Get("unread") == "true", Type: q.Get("type")})
		if err != nil {
			writeAlertError(w, err)
			return true
		}
		unread, err := a.alerts.UnreadCount(r.Context(), user.ID)
		if err != nil {
			writeAlertError(w, err)
			return true
		}
		var next *int64
		if len(items) == int(limit) {
			id := items[len(items)-1].ID
			next = &id
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextBefore": next, "unreadCount": unread})
	case p == myAlertsPrefix+"/read" && r.Method == http.MethodPost:
		var in struct {
			IDs []int64 `json:"ids"`
			All bool    `json:"all"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		n, err := a.alerts.MarkRead(r.Context(), user.ID, in.IDs, in.All)
		if err != nil {
			writeAlertError(w, err)
			return true
		}
		unread, err := a.alerts.UnreadCount(r.Context(), user.ID)
		if err != nil {
			writeAlertError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"updated": n, "unreadCount": unread})
	case p == myAlertsPrefix+"/preferences" && r.Method == http.MethodGet:
		prefs, err := a.alerts.Preferences(r.Context(), user.ID, user.IsAdmin)
		if err != nil {
			writeAlertError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"preferences": prefs})
	case p == myAlertsPrefix+"/preferences" && r.Method == http.MethodPut:
		var in struct {
			Preferences []alerts.PreferenceUpdate `json:"preferences"`
		}
		if !decodeRequiredJSON(w, r, &in, "preferences") {
			return true
		}
		if err := a.alerts.SetPreferences(r.Context(), user.ID, user.IsAdmin, in.Preferences); err != nil {
			writeAlertError(w, err)
			return true
		}
		prefs, err := a.alerts.Preferences(r.Context(), user.ID, user.IsAdmin)
		if err != nil {
			writeAlertError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"preferences": prefs})
	case r.Method == http.MethodDelete && r.PathValue("id") != "" && p == myAlertsPrefix+"/"+r.PathValue("id"):
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			server.WriteError(w, http.StatusNotFound, "not_found", "resource not found")
			return true
		}
		if err := a.alerts.Delete(r.Context(), user.ID, id); err != nil {
			writeAlertError(w, err)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
	case p == adminAlertsPrefix && r.Method == http.MethodGet:
		a.writeAdminAlerts(w, r)
	case p == adminAlertsPrefix && r.Method == http.MethodPut:
		var in struct {
			alerts.Settings
			Types []alerts.TypeUpdate `json:"types"`
		}
		if !decodeRequiredJSON(w, r, &in, "inboxRetentionDays", "cooldownMinutes", "maxAttempts") {
			return true
		}
		if _, err := a.alerts.UpdateAdminSettings(r.Context(), in.Settings, in.Types); err != nil {
			writeAlertError(w, err)
			return true
		}
		a.writeAdminAlerts(w, r)
	default:
		return false
	}
	return true
}

func (a *API) writeAdminAlerts(w http.ResponseWriter, r *http.Request) {
	settings, err := a.alerts.AdminSettings(r.Context())
	if err != nil {
		writeAlertError(w, err)
		return
	}
	stats, err := a.alerts.Stats(r.Context())
	if err != nil {
		writeAlertError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings, "delivery": stats})
}

func writeAlertError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, alerts.ErrInvalid):
		server.WriteError(w, http.StatusBadRequest, "validation_failed", err.Error())
	case errors.Is(err, alerts.ErrNotFound):
		server.WriteError(w, http.StatusNotFound, "not_found", "resource not found")
	default:
		writeDomainError(w, err)
	}
}
