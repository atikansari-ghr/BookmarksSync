package api_test

import (
	"context"
	"crypto/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/api"
	"github.com/atikansari-ghr/BookmarksSync/internal/geoip"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

type lazyGeoIP struct{ *geoip.Service }

func newGeoIPEnv(t *testing.T, mode geoip.Mode) (*tenv, string) {
	t.Helper()
	holder := &lazyGeoIP{}
	e := newTEnvWithOptions(t, nil, nil, func(opts *api.Options) { opts.GeoIP = holder })
	key := make([]byte, identity.InstanceKeySize)
	_, _ = rand.Read(key)
	box, err := identity.NewSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	svc, err := geoip.New(context.Background(), geoip.Options{DB: e.db.SQL(), Mode: mode, DatabasePath: live, Sealer: box})
	if err != nil {
		t.Fatal(err)
	}
	holder.Service = svc
	return e, live
}

func TestGeoIPSettingsNeverReturnTheLicenseKey(t *testing.T) {
	e, _ := newGeoIPEnv(t, geoip.ModeApp)
	alice, root := e.login(e.alice), e.login(e.root)
	if rec := e.do("GET", "/api/v1/admin/geoip", nil, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("regular user read geoip: %d", rec.Code)
	}
	if rec := e.do("PUT", "/api/v1/admin/geoip/settings", map[string]any{"accountId": "1"}, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("regular user changed geoip: %d", rec.Code)
	}
	rec := e.do("PUT", "/api/v1/admin/geoip/settings", map[string]any{"accountId": "123456", "licenseKey": "abcdefghijklmnop_SECRET", "time": "02:15", "weekday": 1}, root.mods()...)
	if rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/v1/admin/geoip"} {
		body := e.do("GET", path, nil, root.mods()...).Body.String()
		if strings.Contains(body, "SECRET") || !strings.Contains(body, `"licenseKeySaved":true`) || !strings.Contains(body, `"time":"02:15"`) || !strings.Contains(body, `"mode":"app"`) {
			t.Fatalf("state = %s", body)
		}
	}
	if strings.Contains(rec.Body.String(), "SECRET") {
		t.Fatal("save response returned the key")
	}
	if rec := e.do("PUT", "/api/v1/admin/geoip/settings", map[string]any{"licenseKey": "bad key"}, root.mods()...); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_settings") {
		t.Fatalf("invalid = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("PUT", "/api/v1/admin/geoip/settings", map[string]any{"unknown": true}, root.mods()...); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d", rec.Code)
	}
	if rec := e.do("POST", "/api/v1/admin/geoip/update", nil, root.mods()...); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"state":"queued"`) {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do("POST", "/api/v1/admin/geoip/update", nil, root.mods()...); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"busy"`) {
		t.Fatalf("second update = %d %s", rec.Code, rec.Body.String())
	}
}

func TestGeoIPUploadValidatesTheFile(t *testing.T) {
	e, live := newGeoIPEnv(t, geoip.ModeApp)
	root := e.login(e.root)
	if rec := e.do("POST", "/api/v1/admin/geoip/upload", "not a database", root.mods()...); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "invalid_database") {
		t.Fatalf("junk upload = %d %s", rec.Code, rec.Body.String())
	}
	db, err := os.ReadFile("../network/testdata/GeoLite2-Country-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	rec := e.do("POST", "/api/v1/admin/geoip/upload", db, root.mods()...)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"trigger":"upload"`) {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	if b, _ := os.ReadFile(live); len(b) != len(db) {
		t.Fatal("database not installed")
	}
}

func TestGeoIPHostModeIsReadOnly(t *testing.T) {
	e, _ := newGeoIPEnv(t, geoip.ModeHost)
	root := e.login(e.root)
	if rec := e.do("GET", "/api/v1/admin/geoip", nil, root.mods()...); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mode":"host"`) {
		t.Fatalf("state = %d %s", rec.Code, rec.Body.String())
	}
	for _, req := range []struct{ method, path string }{{"PUT", "/api/v1/admin/geoip/settings"}, {"POST", "/api/v1/admin/geoip/update"}, {"POST", "/api/v1/admin/geoip/upload"}} {
		var body any = map[string]any{"accountId": "1"}
		if req.path != "/api/v1/admin/geoip/settings" {
			body = nil
		}
		if rec := e.do(req.method, req.path, body, root.mods()...); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "host_managed") {
			t.Errorf("%s %s = %d %s", req.method, req.path, rec.Code, rec.Body.String())
		}
	}
}
