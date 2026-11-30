package geoip

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// Credentials are a MaxMind account ID and license key. String never reveals the key.
type Credentials struct {
	AccountID  string
	LicenseKey string
}

func (Credentials) String() string   { return "geoip.Credentials{<redacted>}" }
func (Credentials) GoString() string { return "geoip.Credentials{<redacted>}" }

// DefaultBaseURL is MaxMind's direct-download service. Requests use HTTP Basic
// authentication (account ID and license key) and are redirected to signed URLs on
// MaxMind's Cloudflare R2 storage host.
const DefaultBaseURL = "https://download.maxmind.com"

const (
	maxArchiveSize   = 64 << 20
	maxChecksumSize  = 1 << 10
	maxRedirects     = 3
	downloadTimeout  = 5 * time.Minute
	metadataTimeout  = 30 * time.Second
	maxArchiveHeader = 4096 // tar entries examined before giving up
)

// Downloader fetches country databases from MaxMind's permalinks. It follows at most
// three HTTPS redirects to allowed hosts, bounds every response and never includes
// URLs, headers or bodies in its errors (signed redirect URLs are bearer secrets).
type Downloader struct {
	BaseURL string
	Client  *http.Client
	// AllowHost reports whether a redirect may go to host. The default permits
	// MaxMind and its R2 storage hostnames only.
	AllowHost func(host string) bool
}

// NewDownloader returns a Downloader with MaxMind's defaults.
func NewDownloader() *Downloader { return &Downloader{BaseURL: DefaultBaseURL} }

func defaultAllowHost(host string) bool {
	host = strings.ToLower(host)
	return host == "download.maxmind.com" || strings.HasSuffix(host, ".r2.cloudflarestorage.com")
}

func (d *Downloader) client() *http.Client {
	base := d.Client
	if base == nil {
		base = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second, ForceAttemptHTTP2: true}}
	}
	allow := d.AllowHost
	if allow == nil {
		allow = defaultAllowHost
	}
	c := *base
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" || !allow(req.URL.Hostname()) {
			return errors.New("redirect to a host that is not allowed")
		}
		// Never forward the license key to the storage host (Go's own rule ignores
		// ports, so remove it explicitly whenever the host changes).
		if req.URL.Host != via[0].URL.Host {
			req.Header.Del("Authorization")
		}
		return nil
	}
	return &c
}

func (d *Downloader) permalink(edition, suffix string) string {
	base := d.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	return strings.TrimRight(base, "/") + "/geoip/databases/" + url.PathEscape(edition) + "/download?suffix=" + url.QueryEscape(suffix)
}

func (d *Downloader) do(ctx context.Context, method, target string, creds Credentials) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, ErrDownloadFailed
	}
	req.SetBasicAuth(creds.AccountID, creds.LicenseKey)
	req.Header.Set("User-Agent", "BookmarksSync-GeoIP-Updater")
	resp, err := d.client().Do(req)
	if err != nil {
		return nil, ErrDownloadFailed
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return resp, nil
	case resp.StatusCode == http.StatusUnauthorized:
		err = ErrAuthFailed
	case resp.StatusCode == http.StatusForbidden:
		err = ErrNoSubscription
	case resp.StatusCode == http.StatusTooManyRequests:
		err = ErrRateLimited
	default:
		err = ErrDownloadFailed
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return nil, err
}

// LatestBuild asks MaxMind for the current build date with a HEAD request, which
// does not count against the download limit. A zero time means unknown.
func (d *Downloader) LatestBuild(ctx context.Context, creds Credentials, edition string) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	resp, err := d.do(ctx, http.MethodHead, d.permalink(edition, "tar.gz"), creds)
	if err != nil {
		return time.Time{}, err
	}
	_ = resp.Body.Close()
	t, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil {
		return time.Time{}, nil
	}
	return t.UTC(), nil
}

// Fetch downloads the edition's tar.gz archive and its SHA-256 file, verifies the
// checksum and writes the archive's <edition>.mmdb entry to dst. stageDir holds the
// temporary archive; it should be on the same private filesystem as the database.
func (d *Downloader) Fetch(ctx context.Context, creds Credentials, edition, stageDir string, dst io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	want, err := d.checksum(ctx, creds, edition)
	if err != nil {
		return err
	}
	archive, err := os.CreateTemp(stageDir, ".download-*.tar.gz")
	if err != nil {
		return ErrNotWritable
	}
	defer func() { _ = archive.Close(); _ = os.Remove(archive.Name()) }()
	resp, err := d.do(ctx, http.MethodGet, d.permalink(edition, "tar.gz"), creds)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(archive, h), io.LimitReader(resp.Body, maxArchiveSize+1))
	_ = resp.Body.Close()
	if err != nil {
		return ErrDownloadFailed
	}
	if n > maxArchiveSize {
		return ErrTooLarge
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return ErrChecksumMismatch
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return ErrInstallFailed
	}
	return extract(archive, edition+".mmdb", dst)
}

func (d *Downloader) checksum(ctx context.Context, creds Credentials, edition string) (string, error) {
	resp, err := d.do(ctx, http.MethodGet, d.permalink(edition, "tar.gz.sha256"), creds)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(io.LimitReader(resp.Body, maxChecksumSize)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", ErrDownloadFailed
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", ErrChecksumMismatch
	}
	sum := strings.ToLower(fields[0])
	if b, err := hex.DecodeString(sum); err != nil || len(b) != sha256.Size {
		return "", ErrChecksumMismatch
	}
	return sum, nil
}

// extract copies the first regular tar entry named name (in any directory, such as
// GeoLite2-Country_20261127/GeoLite2-Country.mmdb) to dst, bounded in size.
func extract(r io.Reader, name string, dst io.Writer) error {
	gz, err := gzip.NewReader(io.LimitReader(r, maxArchiveSize+1))
	if err != nil {
		return ErrInvalidArchive
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for i := 0; i < maxArchiveHeader; i++ {
		hdr, err := tr.Next()
		if err != nil {
			return ErrInvalidArchive
		}
		if hdr.Typeflag != tar.TypeReg || path.Base(hdr.Name) != name {
			continue
		}
		if hdr.Size < 1 || hdr.Size > MaxDatabaseSize {
			return ErrTooLarge
		}
		if _, err := io.Copy(dst, io.LimitReader(tr, MaxDatabaseSize)); err != nil {
			return ErrInvalidArchive
		}
		return nil
	}
	return ErrInvalidArchive
}
