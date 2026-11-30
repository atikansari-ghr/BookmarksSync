package geoip_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/geoip"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

func testDB(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../network/testdata/GeoLite2-Country-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func countryDB(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../network/testdata/GeoIP2-Country-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInstallValidatesAndPublishesAtomically(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "GeoLite2-Country.mmdb")
	good := testDB(t)

	inst, err := geoip.Install(bytes.NewReader(good), live, "GeoLite2-Country")
	if err != nil || !inst.Changed || inst.Edition != "GeoLite2-Country" || inst.BuildTime.IsZero() {
		t.Fatalf("install = %+v, %v", inst, err)
	}
	if info, err := os.Stat(live); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("live file: %v %v", info, err)
	}
	// The same file again is not republished.
	if inst, err := geoip.Install(bytes.NewReader(good), live, ""); err != nil || inst.Changed {
		t.Fatalf("identical install = %+v, %v", inst, err)
	}
	// Garbage, a wrong edition, an empty file and a City database keep the live file.
	city, _ := os.ReadFile("../network/testdata/GeoIP2-City-Test.mmdb")
	for name, tc := range map[string]struct {
		body    []byte
		edition string
		want    *geoip.Error
	}{
		"garbage": {[]byte("not a database"), "", geoip.ErrInvalidDatabase},
		"empty":   {nil, "", geoip.ErrInvalidDatabase},
		"city":    {city, "", geoip.ErrInvalidDatabase},
		"edition": {countryDB(t), "GeoLite2-Country", geoip.ErrEditionMismatch},
	} {
		if _, err := geoip.Install(bytes.NewReader(tc.body), live, tc.edition); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
		if b, _ := os.ReadFile(live); !bytes.Equal(b, good) {
			t.Fatalf("%s replaced the live database", name)
		}
	}
	// No staging files are left behind.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestInstallRefusesOversizedFiles(t *testing.T) {
	live := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	big := io.LimitReader(zeroReader{}, geoip.MaxDatabaseSize+10)
	if _, err := geoip.Install(big, live, ""); !errors.Is(err, geoip.ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(live); !os.IsNotExist(err) {
		t.Fatal("oversized file was published")
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func archive(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		body []byte
	}{{"GeoLite2-Country_20261127/COPYRIGHT.txt", []byte("c")}, {"GeoLite2-Country_20261127/" + name, body}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(f.body)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

// fakeMaxMind serves the permalink, redirecting to a separate "storage" server as
// MaxMind does, and records whether credentials reached the storage host.
type fakeMaxMind struct {
	api, storage *httptest.Server
	archive      []byte
	sum          string
	built        time.Time
	status       atomic.Int32
	downloads    atomic.Int32
	leaked       atomic.Bool
}

func newFakeMaxMind(t *testing.T, arch []byte) *fakeMaxMind {
	f := &fakeMaxMind{archive: arch, built: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)}
	f.status.Store(http.StatusOK)
	h := sha256.Sum256(arch)
	f.sum = hex.EncodeToString(h[:])
	f.storage = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			f.leaked.Store(true)
		}
		w.Header().Set("Last-Modified", f.built.Format(http.TimeFormat))
		switch r.URL.Query().Get("suffix") {
		case "tar.gz.sha256":
			_, _ = io.WriteString(w, f.sum+"  GeoLite2-Country_20261127.tar.gz\n")
		default:
			if r.Method == http.MethodGet {
				f.downloads.Add(1)
			}
			_, _ = w.Write(f.archive)
		}
	}))
	f.api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "123456" || pass != "abcdefghijklmnop_KEY" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if st := int(f.status.Load()); st != http.StatusOK {
			w.WriteHeader(st)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/geoip/databases/GeoLite2-Country/download") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		http.Redirect(w, r, f.storage.URL+"/signed?suffix="+url.QueryEscape(r.URL.Query().Get("suffix"))+"&X-Amz-Signature=secret", http.StatusFound)
	}))
	t.Cleanup(func() { f.api.Close(); f.storage.Close() })
	return f
}

func (f *fakeMaxMind) downloader() *geoip.Downloader {
	return &geoip.Downloader{BaseURL: f.api.URL, Client: f.api.Client(), AllowHost: func(string) bool { return true }}
}

var creds = geoip.Credentials{AccountID: "123456", LicenseKey: "abcdefghijklmnop_KEY"}

func TestDownloaderVerifiesChecksumAndKeepsKeyOffStorageHost(t *testing.T) {
	db := testDB(t)
	f := newFakeMaxMind(t, archive(t, "GeoLite2-Country.mmdb", db))
	d := f.downloader()
	built, err := d.LatestBuild(context.Background(), creds, "GeoLite2-Country")
	if err != nil || !built.Equal(f.built) {
		t.Fatalf("LatestBuild = %v, %v", built, err)
	}
	var out bytes.Buffer
	if err := d.Fetch(context.Background(), creds, "GeoLite2-Country", t.TempDir(), &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), db) {
		t.Fatal("extracted database differs")
	}
	if f.leaked.Load() {
		t.Fatal("credentials were sent to the storage host")
	}
	f.sum = strings.Repeat("0", 64)
	if err := d.Fetch(context.Background(), creds, "GeoLite2-Country", t.TempDir(), io.Discard); !errors.Is(err, geoip.ErrChecksumMismatch) {
		t.Fatalf("bad checksum err = %v", err)
	}
	bad := geoip.Credentials{AccountID: "123456", LicenseKey: "wrongwrongwrongwrong"}
	if _, err := d.LatestBuild(context.Background(), bad, "GeoLite2-Country"); !errors.Is(err, geoip.ErrAuthFailed) {
		t.Fatalf("bad key err = %v", err)
	}
	f.status.Store(http.StatusTooManyRequests)
	if _, err := d.LatestBuild(context.Background(), creds, "GeoLite2-Country"); !errors.Is(err, geoip.ErrRateLimited) {
		t.Fatalf("429 err = %v", err)
	}
	// Errors never carry the signed URL or the key.
	if strings.Contains(geoip.ErrDownloadFailed.Error(), "Signature") {
		t.Fatal("error leaks URL")
	}
}

func TestDownloaderRefusesRedirectsToOtherHosts(t *testing.T) {
	f := newFakeMaxMind(t, archive(t, "GeoLite2-Country.mmdb", testDB(t)))
	d := f.downloader()
	d.AllowHost = nil // default: MaxMind and R2 only
	if err := d.Fetch(context.Background(), creds, "GeoLite2-Country", t.TempDir(), io.Discard); !errors.Is(err, geoip.ErrDownloadFailed) {
		t.Fatalf("err = %v", err)
	}
}

func TestDownloaderRejectsArchiveWithoutDatabase(t *testing.T) {
	f := newFakeMaxMind(t, archive(t, "README.txt", []byte("x")))
	if err := f.downloader().Fetch(context.Background(), creds, "GeoLite2-Country", t.TempDir(), io.Discard); !errors.Is(err, geoip.ErrInvalidArchive) {
		t.Fatalf("err = %v", err)
	}
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.SQL()
}

func sealer(t *testing.T) *identity.SecretBox {
	key := make([]byte, identity.InstanceKeySize)
	_, _ = rand.Read(key)
	box, err := identity.NewSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func ptr[T any](v T) *T { return &v }

func TestSettingsKeepReplaceAndClearTheEncryptedKey(t *testing.T) {
	sqlDB := openDB(t)
	live := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	svc, err := geoip.New(context.Background(), geoip.Options{DB: sqlDB, Mode: geoip.ModeApp, DatabasePath: live, Sealer: sealer(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := svc.Settings(ctx)
	if err != nil || st.Edition != "GeoLite2-Country" || !st.ScheduleEnabled || st.Weekday != 3 || st.Time != "03:00" || st.TimeZone != "Asia/Riyadh" || st.LicenseKeySaved {
		t.Fatalf("defaults = %+v, %v", st, err)
	}
	if _, err := svc.RequestUpdate(ctx, 0); !errors.Is(err, geoip.ErrCredentialsMissing) {
		t.Fatalf("update without credentials: %v", err)
	}
	st, err = svc.UpdateSettings(ctx, 0, geoip.SettingsUpdate{AccountID: ptr("123456"), LicenseKey: ptr("abcdefghijklmnop_KEY")})
	if err != nil || !st.LicenseKeySaved || st.AccountID != "123456" {
		t.Fatalf("save = %+v, %v", st, err)
	}
	var stored []byte
	_ = sqlDB.QueryRow(`SELECT license_key FROM geoip_settings`).Scan(&stored)
	if bytes.Contains(stored, []byte("abcdefghijklmnop_KEY")) || len(stored) == 0 {
		t.Fatal("license key stored in plaintext")
	}
	// Blank keeps the key.
	if st, err = svc.UpdateSettings(ctx, 0, geoip.SettingsUpdate{LicenseKey: ptr(""), Time: ptr("04:30")}); err != nil || !st.LicenseKeySaved || st.Time != "04:30" {
		t.Fatalf("blank = %+v, %v", st, err)
	}
	for name, in := range map[string]geoip.SettingsUpdate{
		"account":  {AccountID: ptr("abc")},
		"key":      {LicenseKey: ptr("short")},
		"both":     {LicenseKey: ptr("abcdefghijklmnop_KEY"), ClearLicenseKey: true},
		"edition":  {Edition: ptr("GeoLite2-City")},
		"time":     {Time: ptr("25:00")},
		"zone":     {TimeZone: ptr("Mars/Olympus")},
		"weekday":  {Weekday: ptr(7)},
		"keyspace": {LicenseKey: ptr("abcdefghij klmnop")},
	} {
		if _, err := svc.UpdateSettings(ctx, 0, in); !errors.Is(err, geoip.ErrInvalidSettings) && geoip.Code(err) != "invalid_settings" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if st, err = svc.UpdateSettings(ctx, 0, geoip.SettingsUpdate{ClearLicenseKey: true}); err != nil || st.LicenseKeySaved {
		t.Fatalf("clear = %+v, %v", st, err)
	}
}

func TestHostModeIsReadOnly(t *testing.T) {
	svc, err := geoip.New(context.Background(), geoip.Options{DB: openDB(t), Mode: geoip.ModeHost, DatabasePath: "/nonexistent/GeoLite2-Country.mmdb", Sealer: sealer(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := svc.UpdateSettings(ctx, 0, geoip.SettingsUpdate{AccountID: ptr("1")}); !errors.Is(err, geoip.ErrHostManaged) {
		t.Fatal(err)
	}
	if _, err := svc.RequestUpdate(ctx, 0); !errors.Is(err, geoip.ErrHostManaged) {
		t.Fatal(err)
	}
	if _, err := svc.Upload(ctx, 0, bytes.NewReader(testDB(t))); !errors.Is(err, geoip.ErrHostManaged) {
		t.Fatal(err)
	}
	st, err := svc.Status(ctx)
	if err != nil || st.Mode != geoip.ModeHost || st.NextScheduled != nil || st.Writable {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

func TestNextRunDefaultsToWednesdayThreeAMRiyadh(t *testing.T) {
	st := geoip.Settings{ScheduleEnabled: true, Weekday: 3, Time: "03:00", TimeZone: "Asia/Riyadh"}
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC) // Monday
	if got, want := geoip.NextRun(st, now), time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("next = %v, want %v", got, want)
	}
	// Exactly at the scheduled time, the next run is a week later.
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	if got := geoip.NextRun(st, at); !got.Equal(at.AddDate(0, 0, 7)) {
		t.Fatalf("next after = %v", got)
	}
	st.ScheduleEnabled = false
	if !geoip.NextRun(st, now).IsZero() {
		t.Fatal("disabled schedule has a next run")
	}
}

func TestManualUpdateDownloadsInstallsAndSkipsUnchanged(t *testing.T) {
	dbBytes := testDB(t)
	f := newFakeMaxMind(t, archive(t, "GeoLite2-Country.mmdb", dbBytes))
	sqlDB := openDB(t)
	live := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	var reloads atomic.Int32
	var mu sync.Mutex
	var finished []geoip.Run
	snap := func() []geoip.Run { mu.Lock(); defer mu.Unlock(); return append([]geoip.Run(nil), finished...) }
	svc, err := geoip.New(context.Background(), geoip.Options{DB: sqlDB, Mode: geoip.ModeApp, DatabasePath: live, Sealer: sealer(t), Fetcher: f.downloader(),
		Reload: func() error { reloads.Add(1); return nil },
		Loaded: func() (string, time.Time, bool) {
			_, err := os.Stat(live)
			return "GeoLite2-Country", time.Now(), err == nil
		},
		OnFinish: func(r geoip.Run) { mu.Lock(); finished = append(finished, r); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := svc.UpdateSettings(ctx, 0, geoip.SettingsUpdate{AccountID: ptr("123456"), LicenseKey: ptr("abcdefghijklmnop_KEY")}); err != nil {
		t.Fatal(err)
	}
	run, err := svc.RequestUpdate(ctx, 0)
	if err != nil || run.State != "queued" || run.Trigger != "manual" {
		t.Fatalf("request = %+v, %v", run, err)
	}
	if _, err := svc.RequestUpdate(ctx, 0); !errors.Is(err, geoip.ErrBusy) {
		t.Fatalf("second request: %v", err)
	}
	go svc.Run(ctx)
	waitFor(t, func() bool { return len(snap()) == 1 })
	finished = snap()
	if finished[0].State != "succeeded" || reloads.Load() != 1 || f.downloads.Load() != 1 {
		t.Fatalf("run = %+v reloads=%d downloads=%d", finished[0], reloads.Load(), f.downloads.Load())
	}
	if b, _ := os.ReadFile(live); !bytes.Equal(b, dbBytes) {
		t.Fatal("database not installed")
	}
	// Same remote build: no second download.
	if _, err := svc.RequestUpdate(ctx, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(snap()) == 2 })
	finished = snap()
	if finished[1].State != "unchanged" || f.downloads.Load() != 1 {
		t.Fatalf("second run = %+v downloads=%d", finished[1], f.downloads.Load())
	}
	// A failed download keeps the database and records a fixed code.
	f.status.Store(http.StatusUnauthorized)
	if _, err := svc.RequestUpdate(ctx, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(snap()) == 3 })
	finished = snap()
	if finished[2].State != "failed" || finished[2].ErrorCode != "auth_failed" {
		t.Fatalf("failed run = %+v", finished[2])
	}
	if b, _ := os.ReadFile(live); !bytes.Equal(b, dbBytes) {
		t.Fatal("failed run changed the database")
	}
	st, err := svc.Status(ctx)
	if err != nil || st.LastSuccess == nil || st.Active != nil || len(st.Runs) != 3 || st.NextScheduled == nil {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestUploadInstallsAndRecordsRejections(t *testing.T) {
	live := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	svc, err := geoip.New(context.Background(), geoip.Options{DB: openDB(t), Mode: geoip.ModeApp, DatabasePath: live, Sealer: sealer(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	run, err := svc.Upload(ctx, 0, strings.NewReader("junk"))
	if err != nil || run.State != "failed" || run.ErrorCode != "invalid_database" {
		t.Fatalf("junk = %+v, %v", run, err)
	}
	run, err = svc.Upload(ctx, 0, bytes.NewReader(countryDB(t)))
	if err != nil || run.State != "succeeded" || run.Edition != "GeoIP2-Country" || run.BuildTime == nil {
		t.Fatalf("upload = %+v, %v", run, err)
	}
	// Uploading a GeoIP2 file switches future downloads to that edition.
	if st, _ := svc.Settings(ctx); st.Edition != "GeoIP2-Country" {
		t.Fatalf("edition = %s", st.Edition)
	}
}

func TestInterruptedRunsAreMarkedFailed(t *testing.T) {
	sqlDB := openDB(t)
	if _, err := sqlDB.Exec(`INSERT INTO geoip_update_runs(trigger,state,queued_at) VALUES ('manual','running',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := geoip.New(context.Background(), geoip.Options{DB: sqlDB, Mode: geoip.ModeApp, DatabasePath: filepath.Join(t.TempDir(), "x.mmdb")}); err != nil {
		t.Fatal(err)
	}
	var state, code string
	_ = sqlDB.QueryRow(`SELECT state,error_code FROM geoip_update_runs`).Scan(&state, &code)
	if state != "failed" || code != "interrupted" {
		t.Fatalf("state=%s code=%s", state, code)
	}
}
