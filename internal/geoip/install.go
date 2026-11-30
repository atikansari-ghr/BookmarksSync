// Package geoip manages a BookmarksSync-owned MaxMind country database: encrypted
// account credentials, validated uploads, bounded downloads from MaxMind and a
// weekly schedule. Every new file is staged beside the live database, validated
// (format, edition, build time, size) and published with an atomic rename, so a
// failure always keeps the last valid database.
package geoip

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/network"
)

// MaxDatabaseSize bounds an uploaded or extracted MMDB file. Current Country
// databases are about 10 MB; the reloader refuses anything over 64 MiB as well.
const MaxDatabaseSize = 64 << 20

// Editions are the two country databases the access gate understands.
var Editions = []string{"GeoLite2-Country", "GeoIP2-Country"}

func validEdition(e string) bool { return e == Editions[0] || e == Editions[1] }

// Installed describes a validated database file.
type Installed struct {
	Edition   string
	BuildTime time.Time
	SHA256    string
	Changed   bool
}

// Install stages src next to livePath, validates it and atomically replaces the live
// file. wantEdition, when set, must match the database's own type. An identical file
// is not republished (Changed is false). The live file is never touched on failure.
func Install(src io.Reader, livePath, wantEdition string) (Installed, error) {
	dir := filepath.Dir(livePath)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return Installed{}, ErrNotWritable
	}
	if info, err := os.Lstat(livePath); err == nil && !info.Mode().IsRegular() {
		return Installed{}, ErrNotWritable
	}
	tmp, err := os.CreateTemp(dir, ".staging-*.mmdb")
	if err != nil {
		return Installed{}, ErrNotWritable
	}
	staged := tmp.Name()
	published := false
	defer func() {
		if !published {
			_ = os.Remove(staged)
		}
	}()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(src, MaxDatabaseSize+1))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return Installed{}, ErrTooLarge
		}
		return Installed{}, ErrInstallFailed
	}
	if n > MaxDatabaseSize {
		return Installed{}, ErrTooLarge
	}
	if n == 0 {
		return Installed{}, ErrInvalidDatabase
	}
	db, err := network.OpenCountryDatabase(staged)
	if err != nil {
		return Installed{}, ErrInvalidDatabase
	}
	out := Installed{Edition: db.DatabaseType(), BuildTime: db.BuildTime().UTC(), SHA256: hex.EncodeToString(hash.Sum(nil))}
	_ = db.Close()
	if wantEdition != "" && out.Edition != wantEdition {
		return Installed{}, ErrEditionMismatch
	}
	if same, _ := sameFile(livePath, out.SHA256); same {
		return out, nil
	}
	if err := os.Chmod(staged, 0o644); err != nil {
		return Installed{}, ErrInstallFailed
	}
	if err := os.Rename(staged, livePath); err != nil {
		return Installed{}, ErrInstallFailed
	}
	published = true
	syncDir(dir)
	out.Changed = true
	return out, nil
}

func sameFile(path, digest string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, MaxDatabaseSize+1)); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == digest, nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// DirectoryWritable reports whether the server can stage files beside livePath.
func DirectoryWritable(livePath string) bool {
	f, err := os.CreateTemp(filepath.Dir(livePath), ".probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name) == nil
}

// Errors carry a fixed code (for the run history and API) and a readable message.
// None include paths, URLs, response bodies or credentials.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

func newErr(code, msg string) *Error { return &Error{Code: code, Message: msg} }

var (
	ErrHostManaged        = newErr("host_managed", "the country database is managed on the host; change it there")
	ErrCredentialsMissing = newErr("credentials_missing", "enter a MaxMind account ID and license key first")
	ErrNoEncryption       = newErr("encryption_unavailable", "the instance key is unavailable, so the license key cannot be stored")
	ErrBusy               = newErr("busy", "another database update is already queued or running")
	ErrNotWritable        = newErr("not_writable", "the server cannot write to the database directory")
	ErrTooLarge           = newErr("too_large", fmt.Sprintf("the database file is larger than %d MiB", MaxDatabaseSize>>20))
	ErrInvalidDatabase    = newErr("invalid_database", "the file is not a valid MaxMind country database")
	ErrEditionMismatch    = newErr("edition_mismatch", "the database edition does not match the selected edition")
	ErrInstallFailed      = newErr("install_failed", "the database could not be installed; the previous database is still in use")
	ErrAuthFailed         = newErr("auth_failed", "MaxMind rejected the account ID or license key")
	ErrNoSubscription     = newErr("no_subscription", "this MaxMind account cannot download the selected edition")
	ErrRateLimited        = newErr("rate_limited", "MaxMind's download limit was reached; try again later")
	ErrDownloadFailed     = newErr("download_failed", "the database could not be downloaded from MaxMind")
	ErrChecksumMismatch   = newErr("checksum_mismatch", "the downloaded archive did not match MaxMind's checksum")
	ErrInvalidArchive     = newErr("invalid_archive", "the downloaded archive did not contain the expected database")
	ErrInterrupted        = newErr("interrupted", "the server stopped before the update finished")
	ErrInvalidSettings    = newErr("invalid_settings", "invalid settings")
)

// Code returns the fixed code for err, or "failed".
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return "failed"
}

var allErrors = []*Error{ErrHostManaged, ErrCredentialsMissing, ErrNoEncryption, ErrBusy, ErrNotWritable, ErrTooLarge,
	ErrInvalidDatabase, ErrEditionMismatch, ErrInstallFailed, ErrAuthFailed, ErrNoSubscription, ErrRateLimited,
	ErrDownloadFailed, ErrChecksumMismatch, ErrInvalidArchive, ErrInterrupted, ErrInvalidSettings}

// ErrorFor returns the error recorded under code (from a run's history).
func ErrorFor(code string) *Error {
	for _, e := range allErrors {
		if e.Code == code {
			return e
		}
	}
	return &Error{Code: code, Message: "the update failed; the previous database is still in use"}
}

// Messages maps every fixed code to its message, for the admin UI.
func Messages() map[string]string {
	out := make(map[string]string, len(allErrors))
	for _, e := range allErrors {
		out[e.Code] = e.Message
	}
	return out
}
