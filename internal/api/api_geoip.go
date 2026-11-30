package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/geoip"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

// GeoIPUpdates manages the MaxMind country database (see geoip.Service).
type GeoIPUpdates interface {
	Status(context.Context) (geoip.Status, error)
	UpdateSettings(context.Context, int64, geoip.SettingsUpdate) (geoip.Settings, error)
	RequestUpdate(context.Context, int64) (geoip.Run, error)
	Upload(context.Context, int64, io.Reader) (geoip.Run, error)
}

const (
	geoipPrefix      = "/api/v1/admin/geoip"
	geoipUploadLimit = geoip.MaxDatabaseSize + (1 << 20)
)

func geoipErrorStatus(code string) int {
	switch code {
	case geoip.ErrInvalidSettings.Code:
		return http.StatusBadRequest
	case geoip.ErrTooLarge.Code:
		return http.StatusRequestEntityTooLarge
	case geoip.ErrInvalidDatabase.Code, geoip.ErrEditionMismatch.Code:
		return http.StatusUnprocessableEntity
	case geoip.ErrHostManaged.Code, geoip.ErrCredentialsMissing.Code, geoip.ErrBusy.Code:
		return http.StatusConflict
	case geoip.ErrNoEncryption.Code, geoip.ErrNotWritable.Code:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func (a *API) writeGeoIPError(w http.ResponseWriter, err error) {
	var ge *geoip.Error
	if errors.As(err, &ge) {
		server.WriteError(w, geoipErrorStatus(ge.Code), ge.Code, ge.Message)
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		server.WriteError(w, http.StatusRequestEntityTooLarge, geoip.ErrTooLarge.Code, geoip.ErrTooLarge.Message)
		return
	}
	a.log.Warn("geoip request failed", "error", err.Error())
	server.WriteError(w, http.StatusInternalServerError, "internal_error", "the request could not be completed")
}

func (a *API) auditGeoIP(r *http.Request, event string, outcome string) {
	if a.security != nil {
		if err := a.security.Record(r.Context(), security.Event{Event: event, Outcome: outcome,
			ActorID: principalFrom(r).user.ID, TargetType: "system", IP: security.ClientIP(r)}); err != nil {
			a.log.Warn("geoip audit failed", "event", event, "error", err)
		}
	}
	if outcome == security.OutcomeSuccess {
		a.recordAdminActivity(r, "system_settings_updated", "system", 0)
	}
}

func (a *API) geoipSnapshot(r *http.Request) (map[string]any, error) {
	st, err := a.geoip.Status(r.Context())
	if err != nil {
		return nil, err
	}
	available, built, edition := a.geoStatus()
	tz := st.Settings.TimeZone
	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		loc = time.UTC
	}
	local := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.In(loc).Format("Mon 2006-01-02 15:04")
	}
	lastSuccessLocal := ""
	if st.LastSuccess != nil {
		lastSuccessLocal = local(st.LastSuccess.FinishedAt)
	}
	return map[string]any{
		"mode":               st.Mode,
		"writable":           st.Writable,
		"canStoreKey":        st.CanStoreKey,
		"settings":           st.Settings,
		"editions":           geoip.Editions,
		"database":           map[string]any{"available": available, "buildTime": geoBuildTime(built), "edition": edition},
		"active":             st.Active,
		"lastSuccess":        st.LastSuccess,
		"lastSuccessLocal":   lastSuccessLocal,
		"runs":               st.Runs,
		"nextScheduled":      st.NextScheduled,
		"nextScheduledLocal": local(st.NextScheduled),
		"errorMessages":      geoip.Messages(),
		"maxUploadBytes":     geoip.MaxDatabaseSize,
	}, nil
}

func (a *API) writeGeoIPState(w http.ResponseWriter, r *http.Request, status int) {
	snap, err := a.geoipSnapshot(r)
	if err != nil {
		a.writeGeoIPError(w, err)
		return
	}
	writeJSON(w, status, snap)
}

// serveGeoIP answers the MaxMind database routes.
func (a *API) serveGeoIP(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p != geoipPrefix && !strings.HasPrefix(p, geoipPrefix+"/") {
		return false
	}
	if a.geoip == nil {
		server.WriteError(w, http.StatusServiceUnavailable, "not_configured", "country database management is not configured")
		return true
	}
	actor := principalFrom(r).user.ID
	switch {
	case p == geoipPrefix && r.Method == http.MethodGet:
		a.writeGeoIPState(w, r, http.StatusOK)

	case p == geoipPrefix+"/settings" && r.Method == http.MethodPut:
		var in geoip.SettingsUpdate
		if !decodePolicyBody(w, r, &in) {
			return true
		}
		if _, err := a.geoip.UpdateSettings(r.Context(), actor, in); err != nil {
			a.writeGeoIPError(w, err)
			return true
		}
		a.auditGeoIP(r, "geoip_settings_updated", security.OutcomeSuccess)
		switch {
		case in.ClearLicenseKey:
			a.auditGeoIP(r, "geoip_license_key_cleared", security.OutcomeSuccess)
		case in.LicenseKey != nil && *in.LicenseKey != "":
			a.auditGeoIP(r, "geoip_license_key_replaced", security.OutcomeSuccess)
		}
		a.writeGeoIPState(w, r, http.StatusOK)

	case p == geoipPrefix+"/update" && r.Method == http.MethodPost:
		if _, err := a.geoip.RequestUpdate(r.Context(), actor); err != nil {
			a.writeGeoIPError(w, err)
			return true
		}
		a.auditGeoIP(r, "geoip_update_requested", security.OutcomeSuccess)
		a.writeGeoIPState(w, r, http.StatusAccepted)

	case p == geoipPrefix+"/upload" && r.Method == http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, geoipUploadLimit)
		run, err := a.geoip.Upload(r.Context(), actor, r.Body)
		if err != nil {
			a.writeGeoIPError(w, err)
			return true
		}
		if run.State == "failed" {
			a.auditGeoIP(r, "geoip_database_upload_rejected", security.OutcomeFailure)
			a.writeGeoIPError(w, geoip.ErrorFor(run.ErrorCode))
			return true
		}
		a.auditGeoIP(r, "geoip_database_uploaded", security.OutcomeSuccess)
		a.writeGeoIPState(w, r, http.StatusOK)

	default:
		return false
	}
	return true
}
