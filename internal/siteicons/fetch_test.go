package siteicons_test

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/siteicons"
)

const publicIP = "93.184.216.34"

// harness runs a real loopback listener while the fetcher believes it talks to public
// addresses: the injected resolver answers with public IPs and the injected dialer
// records the vetted address it was asked for before connecting to the local server.
type harness struct {
	t        *testing.T
	srv      *httptest.Server
	port     string
	mu       sync.Mutex
	answers  map[string][][]netip.Addr
	calls    map[string]int
	dials    []string
	requests []*http.Request
}

func newHarness(t *testing.T, h http.HandlerFunc) *harness {
	t.Helper()
	hr := &harness{t: t, answers: map[string][][]netip.Addr{}, calls: map[string]int{}}
	hr.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hr.mu.Lock()
		hr.requests = append(hr.requests, r.Clone(context.Background()))
		hr.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(hr.srv.Close)
	_, hr.port, _ = net.SplitHostPort(hr.srv.Listener.Addr().String())
	return hr
}

func (h *harness) answer(host string, sets ...[]string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out [][]netip.Addr
	for _, set := range sets {
		var as []netip.Addr
		for _, a := range set {
			as = append(as, netip.MustParseAddr(a))
		}
		out = append(out, as)
	}
	h.answers[host] = out
}

func (h *harness) resolve(_ context.Context, host string) ([]netip.Addr, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls[host]++
	sets, ok := h.answers[host]
	if !ok {
		return nil, fmt.Errorf("no such host %s", host)
	}
	return sets[min(h.calls[host]-1, len(sets)-1)], nil
}

func (h *harness) dial(ctx context.Context, network, address string) (net.Conn, error) {
	h.mu.Lock()
	h.dials = append(h.dials, address)
	h.mu.Unlock()
	host, _, _ := net.SplitHostPort(address)
	if a, err := netip.ParseAddr(host); err != nil || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() {
		h.t.Errorf("dialed non-public address %s", address)
		return nil, errors.New("refused by test")
	}
	var d net.Dialer
	return d.DialContext(ctx, network, h.srv.Listener.Addr().String())
}

func (h *harness) fetcher() *siteicons.Fetcher {
	return siteicons.NewFetcher(siteicons.FetchConfig{Resolve: h.resolve, Dial: h.dial})
}

func (h *harness) origin(host string) string { return "http://" + host + ":" + h.port }

func (h *harness) paths() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, r := range h.requests {
		out = append(out, r.URL.RequestURI())
	}
	return out
}

func (h *harness) dialed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.dials...)
}

var ctx = context.Background()

func TestFetchDiscoversLinkIconAndSendsNothingPrivate(t *testing.T) {
	icon := pngBytes(t, 32, 32, color.NRGBA{R: 255, A: 255})
	var h *harness
	h = newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><title>x</title>
				<link rel="stylesheet" href="/s.css">
				<link rel="icon" type="image/svg+xml" href="/icon.svg">
				<link rel="apple-touch-icon" href="/apple.png">
				<link rel="shortcut icon" sizes="32x32" href="/static/fav.png?v=3#frag">
				</head><body><link rel="icon" href="/never.png"></body></html>`)
		case "/static/fav.png":
			w.Write(icon)
		default:
			http.NotFound(w, r)
		}
	})
	h.answer("example.com", []string{publicIP})
	got, err := h.fetcher().FetchIcon(ctx, h.origin("example.com"))
	if err != nil {
		t.Fatal(err)
	}
	decodePNG(t, got)
	paths := h.paths()
	if strings.Join(paths, ",") != "/,/static/fav.png?v=3" {
		t.Fatalf("requested %v", paths)
	}
	for _, r := range h.requests {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" {
			t.Fatalf("private header sent: %v", r.Header)
		}
		if r.Header.Get("User-Agent") != "BookmarksSync-SiteIcons/1" {
			t.Fatalf("user agent %q", r.Header.Get("User-Agent"))
		}
	}
	for _, d := range h.dialed() {
		if d != net.JoinHostPort(publicIP, h.port) {
			t.Fatalf("dialed %s", d)
		}
	}
}

func TestFetchFallsBackToFaviconICO(t *testing.T) {
	ico := icoWith(icoEntry{16, 32, pngBytes(t, 16, 16, color.NRGBA{G: 255, A: 255})})
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, "<html><head></head></html>")
		case "/favicon.ico":
			w.Write(ico)
		default:
			http.NotFound(w, r)
		}
	})
	h.answer("example.com", []string{publicIP})
	if _, err := h.fetcher().FetchIcon(ctx, h.origin("example.com")); err != nil {
		t.Fatal(err)
	}
	if p := strings.Join(h.paths(), ","); p != "/,/favicon.ico" {
		t.Fatalf("requested %s", p)
	}
}

func TestFetchBlocksNonPublicOriginsWithoutDialing(t *testing.T) {
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("contacted %s", r.URL) })
	h.answer("intranet.example", []string{"10.0.0.5"})
	h.answer("mixed.example", []string{publicIP, "127.0.0.1"})
	h.answer("mapped.example", []string{"::ffff:93.184.216.34"})
	h.answer("v6local.example", []string{"fe80::1"})
	h.answer("metadata.example", []string{"169.254.169.254"})
	f := h.fetcher()
	for _, origin := range []string{
		h.origin("intranet.example"), h.origin("mixed.example"), h.origin("mapped.example"),
		h.origin("v6local.example"), h.origin("metadata.example"),
		"http://127.0.0.1:" + h.port, "http://[::1]:" + h.port, "http://localhost:" + h.port,
		"http://2130706433:" + h.port, "http://0x7f.1:" + h.port, "http://10.1.2.3",
	} {
		if _, err := f.FetchIcon(ctx, origin); !errors.Is(err, siteicons.ErrBlocked) {
			t.Errorf("%s: got %v, want ErrBlocked", origin, err)
		}
	}
	if d := h.dialed(); len(d) != 0 {
		t.Fatalf("dialed %v", d)
	}
}

func TestFetchResistsDNSRebinding(t *testing.T) {
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			fmt.Fprint(w, `<html><head><link rel="icon" href="/fav.png"></head></html>`)
			return
		}
		w.Write(pngBytes(t, 16, 16, color.Black))
	})
	// First lookup is public; every later lookup rebinds to loopback.
	h.answer("rebind.example", []string{publicIP}, []string{"127.0.0.1"})
	if _, err := h.fetcher().FetchIcon(ctx, h.origin("rebind.example")); err == nil {
		t.Fatal("icon fetched after the name rebound to loopback")
	}
	if p := h.paths(); len(p) != 1 || p[0] != "/" {
		t.Fatalf("requested %v", p)
	}
	for _, d := range h.dialed() {
		if !strings.HasPrefix(d, publicIP+":") {
			t.Fatalf("dialed %s", d)
		}
	}
}

func TestFetchValidatesEveryRedirect(t *testing.T) {
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		port := r.Host[strings.LastIndex(r.Host, ":")+1:]
		switch {
		case r.Host == "evil.example:"+port && r.URL.Path == "/":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case r.URL.Path == "/":
			http.NotFound(w, r)
		case r.URL.Path == "/favicon.ico":
			http.Redirect(w, r, "http://internal.example:"+port+"/x.ico", http.StatusFound)
		default:
			t.Errorf("followed to %s", r.URL)
		}
	})
	h.answer("evil.example", []string{publicIP})
	h.answer("example.com", []string{publicIP})
	h.answer("internal.example", []string{"192.168.1.1"})
	// A root page that redirects to a private address marks the origin blocked.
	if _, err := h.fetcher().FetchIcon(ctx, h.origin("evil.example")); !errors.Is(err, siteicons.ErrBlocked) {
		t.Fatalf("got %v, want ErrBlocked", err)
	}
	// An icon redirect to a private address is refused like any other hop.
	if _, err := h.fetcher().FetchIcon(ctx, h.origin("example.com")); !errors.Is(err, siteicons.ErrNoIcon) {
		t.Fatalf("got %v, want ErrNoIcon", err)
	}
	if p := strings.Join(h.paths(), ","); p != "/,/,/favicon.ico" {
		t.Fatalf("requested %s", p)
	}
}

func TestFetchBoundsRedirectsAndSizes(t *testing.T) {
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/loop"):
			http.Redirect(w, r, r.URL.Path+"x", http.StatusFound)
		case r.URL.Path == "/":
			fmt.Fprint(w, `<html><head><link rel="icon" href="/loop"><link rel="icon" href="/big.png"></head></html>`)
		case r.URL.Path == "/big.png":
			w.Write(append(pngBytes(t, 16, 16, color.Black), make([]byte, siteicons.MaxIconBytes)...))
		case r.URL.Path == "/favicon.ico":
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)
		}
	})
	h.answer("example.com", []string{publicIP})
	if _, err := h.fetcher().FetchIcon(ctx, h.origin("example.com")); !errors.Is(err, siteicons.ErrNoIcon) {
		t.Fatalf("got %v, want ErrNoIcon", err)
	}
	loops := 0
	for _, p := range h.paths() {
		if strings.HasPrefix(p, "/loop") {
			loops++
		}
	}
	if loops != siteicons.MaxRedirects+1 {
		t.Fatalf("followed %d loop hops, want %d", loops, siteicons.MaxRedirects+1)
	}
}

func TestFetchIgnoresEnvironmentProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.Write(pngBytes(t, 16, 16, color.Black))
			return
		}
		http.NotFound(w, r)
	})
	h.answer("example.com", []string{publicIP})
	if _, err := h.fetcher().FetchIcon(ctx, h.origin("example.com")); err != nil {
		t.Fatal(err)
	}
	for _, d := range h.dialed() {
		if !strings.HasPrefix(d, publicIP+":") {
			t.Fatalf("dialed %s", d)
		}
	}
}

func TestOriginStripsPrivateParts(t *testing.T) {
	cases := map[string]string{
		"https://user:pw@Example.COM./a/b?token=secret#frag": "https://example.com",
		"http://example.com:80/x":                            "http://example.com",
		"https://example.com:443":                            "https://example.com",
		"https://example.com:8443/x":                         "https://example.com:8443",
		"http://[2001:db8::1]:8080/":                         "http://[2001:db8::1]:8080",
		"http://[2001:db8::1]/":                              "http://[2001:db8::1]",
	}
	for in, want := range cases {
		if got, ok := siteicons.Origin(in); !ok || got != want {
			t.Errorf("Origin(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"javascript:alert(1)", "file:///etc/passwd", "ftp://example.com/", "data:text/html,x", "mailto:a@b", "/relative", "http://", "place:sort=8"} {
		if got, ok := siteicons.Origin(in); ok {
			t.Errorf("Origin(%q) = %q, want rejection", in, got)
		}
	}
	if siteicons.Key("https://a.example") == siteicons.Key("https://b.example") || strings.Contains(siteicons.Key("https://a.example"), "example") {
		t.Fatal("keys must be distinct and opaque")
	}
}

func TestFetchUsesHeadOfOversizedPage(t *testing.T) {
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><link rel="icon" href="/i.png"></head><body>`)
			w.Write([]byte(strings.Repeat("x", siteicons.MaxHTMLBytes*2)))
		case "/i.png":
			w.Write(pngBytes(t, 16, 16, color.Black))
		default:
			http.NotFound(w, r)
		}
	})
	h.answer("example.com", []string{publicIP})
	if _, err := h.fetcher().FetchIcon(ctx, h.origin("example.com")); err != nil {
		t.Fatal(err)
	}
	if p := strings.Join(h.paths(), ","); p != "/,/i.png" {
		t.Fatalf("requested %s", p)
	}
}
