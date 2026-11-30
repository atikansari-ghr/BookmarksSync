package siteicons

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/linkcheck"
)

// Fetch bounds. The spec asks for a short timeout and bounded size and redirects.
const (
	DefaultRequestTimeout = 5 * time.Second
	DefaultOriginBudget   = 15 * time.Second
	MaxHTMLBytes          = 256 << 10
	MaxIconBytes          = 256 << 10
	MaxRedirects          = 3
	maxCandidates         = 4
	maxDialAttempts       = 4
	userAgent             = "BookmarksSync-SiteIcons/1"
)

// Fetch outcomes. They are stored and counted; none of them carries a URL.
var (
	ErrBlocked   = errors.New("destination is not a public address")
	ErrNoIcon    = errors.New("no usable icon")
	errTooLarge  = errors.New("response too large")
	errRedirects = errors.New("too many redirects")
	errStatus    = errors.New("unexpected status")
)

// FetchConfig tunes a Fetcher. Resolve and Dial are injectable so tests (and rebinding
// defences) never depend on real DNS or networks.
type FetchConfig struct {
	Resolve        func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial           func(ctx context.Context, network, address string) (net.Conn, error)
	TLSConfig      *tls.Config
	RequestTimeout time.Duration
	OriginBudget   time.Duration
	// Throttle, if set, is called before every request with the host about to be
	// contacted. It may block (per-host spacing) and returns ctx.Err() when cancelled.
	Throttle func(ctx context.Context, host string) error
}

// Fetcher finds and downloads one origin's icon under public-only rules.
//
// Security model (SSRF), the same as internal/linkcheck: only http and https; for every
// request and every redirect hop the host is resolved afresh, EVERY answer must be a
// public address (linkcheck.PublicAddr), and the connection is dialed to a vetted IP
// literal directly, so a rebinding resolver cannot redirect the actual dial. Environment
// proxies are never used. No cookies, credentials or userinfo are ever sent, and only the
// origin root and the icon links it advertises (plus /favicon.ico) are requested: never the
// path, query or fragment of a saved bookmark.
type Fetcher struct {
	resolve  func(context.Context, string) ([]netip.Addr, error)
	dial     func(context.Context, string, string) (net.Conn, error)
	tlsCfg   *tls.Config
	reqTO    time.Duration
	budget   time.Duration
	throttle func(context.Context, string) error
}

// NewFetcher builds a Fetcher from cfg.
func NewFetcher(cfg FetchConfig) *Fetcher {
	f := &Fetcher{resolve: cfg.Resolve, dial: cfg.Dial, tlsCfg: cfg.TLSConfig, reqTO: cfg.RequestTimeout, budget: cfg.OriginBudget, throttle: cfg.Throttle}
	if f.resolve == nil {
		f.resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	if f.dial == nil {
		d := &net.Dialer{Timeout: DefaultRequestTimeout}
		f.dial = d.DialContext
	}
	if f.reqTO <= 0 {
		f.reqTO = DefaultRequestTimeout
	}
	if f.budget <= 0 {
		f.budget = DefaultOriginBudget
	}
	return f
}

// FetchIcon returns a sanitized PNG for origin (as produced by Origin). It reads the
// origin's root page for <link rel=icon> candidates, then falls back to /favicon.ico.
// ErrBlocked means the origin itself resolves to a non-public address (an internal site),
// which callers cache as a long-lived fallback.
func (f *Fetcher) FetchIcon(ctx context.Context, origin string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, f.budget)
	defer cancel()
	base, err := url.Parse(origin + "/")
	if err != nil {
		return nil, ErrNoIcon
	}
	var candidates []*url.URL
	finalBase := base
	body, final, ctype, err := f.get(ctx, base, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1", MaxHTMLBytes)
	switch {
	case errors.Is(err, ErrBlocked):
		return nil, ErrBlocked
	case err == nil || errors.Is(err, errTooLarge):
		if final != nil {
			finalBase = final
		}
		// A long page is cut at MaxHTMLBytes; its <head> is still usable.
		if looksLikeHTML(ctype, body) {
			candidates = append(candidates, discoverIcons(body, finalBase)...)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	candidates = append(candidates, base.ResolveReference(&url.URL{Path: "/favicon.ico"}))
	if finalBase.Host != base.Host || finalBase.Scheme != base.Scheme {
		candidates = append(candidates, (&url.URL{Scheme: finalBase.Scheme, Host: finalBase.Host, Path: "/favicon.ico"}))
	}
	seen := map[string]bool{}
	tried := 0
	for _, c := range candidates {
		c.Fragment, c.User = "", nil
		key := c.String()
		if seen[key] || tried >= maxCandidates+2 {
			continue
		}
		seen[key] = true
		tried++
		data, _, _, err := f.get(ctx, c, "image/png,image/x-icon,image/vnd.microsoft.icon,image/gif,image/jpeg;q=0.9,*/*;q=0.1", MaxIconBytes)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			continue
		}
		if png, err := Sanitize(data); err == nil {
			return png, nil
		}
	}
	return nil, ErrNoIcon
}

func looksLikeHTML(ctype string, body []byte) bool {
	ct := strings.ToLower(ctype)
	if strings.Contains(ct, "html") {
		return true
	}
	return ct == "" && len(body) > 0 && http.DetectContentType(body) == "text/html; charset=utf-8"
}

// get performs a public-only GET of u, following at most MaxRedirects redirects, each
// validated as a fresh hop. It returns the body (at most limit bytes), the final URL and
// its Content-Type. A body over limit returns errTooLarge with the first limit bytes, which
// callers may use only for HTML discovery, never as an icon.
func (f *Fetcher) get(ctx context.Context, u *url.URL, accept string, limit int64) ([]byte, *url.URL, string, error) {
	cur := u
	for redirects := 0; ; redirects++ {
		addrs, err := f.vet(ctx, cur)
		if err != nil {
			return nil, nil, "", err
		}
		if f.throttle != nil {
			if err := f.throttle(ctx, strings.ToLower(cur.Hostname())); err != nil {
				return nil, nil, "", err
			}
		}
		resp, err := f.do(ctx, cur, addrs, accept)
		if err != nil {
			return nil, nil, "", err
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			if loc == "" {
				return nil, nil, "", errStatus
			}
			if redirects >= MaxRedirects {
				return nil, nil, "", errRedirects
			}
			next, err := cur.Parse(loc)
			if err != nil {
				return nil, nil, "", ErrBlocked
			}
			next.Fragment = ""
			cur = next
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, cur, "", errStatus
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, cur, "", err
		}
		if int64(len(data)) > limit {
			return data[:limit], cur, resp.Header.Get("Content-Type"), errTooLarge
		}
		return data, cur, resp.Header.Get("Content-Type"), nil
	}
}

// vet validates one hop and returns the public addresses it may dial.
func (f *Fetcher) vet(ctx context.Context, u *url.URL) ([]netip.Addr, error) {
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Opaque != "" || u.Hostname() == "" || u.User != nil {
		return nil, ErrBlocked
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if lit, err := netip.ParseAddr(host); err == nil {
		if !linkcheck.PublicAddr(lit) {
			return nil, ErrBlocked
		}
		return []netip.Addr{lit}, nil
	}
	if numericHost(host) || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, ErrBlocked
	}
	addrs, err := f.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errors.New("no address")
	}
	for _, a := range addrs {
		if !linkcheck.PublicAddr(a) {
			return nil, ErrBlocked
		}
	}
	return addrs, nil
}

// numericHost refuses legacy numeric host spellings (127.1, 2130706433, 0x7f.1) that some
// stacks interpret as addresses; see linkcheck.
func numericHost(host string) bool {
	last := host
	if i := strings.LastIndexByte(host, '.'); i >= 0 {
		last = host[i+1:]
	}
	return last != "" && last[0] >= '0' && last[0] <= '9'
}

func (f *Fetcher) do(ctx context.Context, u *url.URL, addrs []netip.Addr, accept string) (*http.Response, error) {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)]
	}
	var tlsCfg *tls.Config
	if f.tlsCfg != nil {
		tlsCfg = f.tlsCfg.Clone()
	}
	tr := &http.Transport{
		// Never the environment's proxy, and never the transport's own dialer: the only
		// connection made is to a vetted IP literal, whatever address the transport asks for.
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var lastErr error
			for i, a := range addrs {
				if i >= maxDialAttempts {
					break
				}
				conn, err := f.dial(ctx, "tcp", net.JoinHostPort(a.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = errors.New("no address")
			}
			return nil, lastErr
		},
		TLSClientConfig:        tlsCfg,
		DisableKeepAlives:      true,
		DisableCompression:     true, // no transparent gzip: byte limits apply to what is read
		MaxResponseHeaderBytes: 32 << 10,
		TLSHandshakeTimeout:    f.reqTO,
		ResponseHeaderTimeout:  f.reqTO,
	}
	client := &http.Client{
		Transport:     tr,
		Timeout:       f.reqTO,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		// No Jar: cookies are never stored or sent.
	}
	clean := *u
	clean.User, clean.Fragment = nil, ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clean.String(), nil)
	if err != nil {
		return nil, ErrBlocked
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", accept)
	resp, err := client.Do(req)
	if err != nil {
		tr.CloseIdleConnections()
		return nil, err
	}
	resp.Body = closeTransport{resp.Body, tr}
	return resp, nil
}

type closeTransport struct {
	io.ReadCloser
	tr *http.Transport
}

func (c closeTransport) Close() error {
	err := c.ReadCloser.Close()
	c.tr.CloseIdleConnections()
	return err
}
