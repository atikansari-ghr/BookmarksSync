package security_test

import (
	"context"
	"net/http"
	"net/netip"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/network"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
	"github.com/atikansari-ghr/BookmarksSync/internal/version"
)

func TestConnectionLogShowsResolutionDecisionAndRule(t *testing.T) {
	look := countries{"203.0.113.20": "SA"}
	proxy := netip.MustParsePrefix("10.0.0.1/32")
	e := newEnv(t, security.Options{Lookup: look, TrustedProxies: []netip.Prefix{proxy}})
	policy := network.DefaultAccessPolicy()
	policy.Rules = []network.NetworkRule{{Action: network.RuleTrust, CIDR: "100.90.128.0/24", Description: "tunnel clients"}}
	gate := &network.Gate{TrustedProxies: []netip.Prefix{proxy}, Lookup: look,
		LoadAccessPolicy: func(context.Context) (network.AccessPolicy, error) { return policy.Normalize() }}
	h := server.NewHandler(server.Options{Version: version.Info{Version: "test"}, Ready: okReady{}, NetworkAccess: gate,
		Protect: e.svc.Enforce, Observe: e.svc.Observe,
		Register: func(r server.Registrar) {
			r.Handle("GET /api/v1/ping", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				network.NoteUser(req.Context(), "alice")
				w.WriteHeader(204)
			}))
		}})

	// Tunnel client through the trusted proxy: judged by its forwarded address.
	for range 2 {
		if code := get(h, "/api/v1/ping", "10.0.0.1:5000", "X-Forwarded-For", "100.90.128.2", "User-Agent", "Floccus"); code != 204 {
			t.Fatalf("trusted tunnel client = %d", code)
		}
	}
	// Same client through a proxy that is not trusted: the proxy address is judged.
	if code := get(h, "/api/v1/ping", "192.168.5.9:5000", "X-Forwarded-For", "100.90.128.2"); code != 403 {
		t.Fatalf("untrusted proxy = %d", code)
	}
	// Trusted proxy that omits X-Forwarded-For.
	if code := get(h, "/api/v1/ping", "10.0.0.1:5000"); code != 403 {
		t.Fatalf("proxy without header = %d", code)
	}
	// Abuse block after the gate allowed the client.
	fail(e.svc, "203.0.113.20:0", 20)
	if code := get(h, "/api/v1/ping", "203.0.113.20:1"); code != 403 {
		t.Fatalf("blocked client = %d", code)
	}

	report := e.svc.Connections("", 0)
	if len(report.Items) != 4 {
		t.Fatalf("connections = %+v", report.Items)
	}
	by := map[string]security.Connection{}
	for _, c := range report.Items {
		by[c.Peer+"|"+c.Client] = c
	}
	tunnel := by["10.0.0.1|100.90.128.2"]
	if tunnel.Decision != security.DecisionAllowed || tunnel.Reason != network.ReasonTrustedRule || tunnel.Rule != "100.90.128.0/24" ||
		!tunnel.PeerTrustedProxy || tunnel.User != "alice" || tunnel.Requests != 2 || tunnel.UserAgent != "Floccus" || tunnel.ForwardedFor != "100.90.128.2" {
		t.Fatalf("tunnel entry = %+v", tunnel)
	}
	untrusted := by["192.168.5.9|192.168.5.9"]
	if untrusted.Decision != security.DecisionDeniedNetwork || untrusted.Reason != network.ReasonUnknownDenied || untrusted.PeerTrustedProxy || untrusted.ForwardedFor != "100.90.128.2" || untrusted.User != "" {
		t.Fatalf("untrusted proxy entry = %+v", untrusted)
	}
	unresolved := by["10.0.0.1|"]
	if unresolved.Decision != security.DecisionDeniedNetwork || unresolved.Reason != network.ReasonUnresolved {
		t.Fatalf("unresolved entry = %+v", unresolved)
	}
	blocked := by["203.0.113.20|203.0.113.20"]
	if blocked.Decision != security.DecisionDeniedBlock || blocked.Reason != security.ConnectionReasonBlocked || blocked.Country != "SA" {
		t.Fatalf("blocked entry = %+v", blocked)
	}
	if got := e.svc.Connections("denied", 0).Items; len(got) != 3 {
		t.Fatalf("denied filter = %d", len(got))
	}
	if got := e.svc.Connections("allowed", 0).Items; len(got) != 1 {
		t.Fatalf("allowed filter = %d", len(got))
	}
	if report.TrustedProxies[0] != "10.0.0.1/32" {
		t.Fatalf("trusted proxies = %v", report.TrustedProxies)
	}
	e.svc.ClearConnections()
	if got := e.svc.Connections("", 0).Items; len(got) != 0 {
		t.Fatalf("after clear = %d", len(got))
	}
}

func TestConnectionLogIsBounded(t *testing.T) {
	e := newEnv(t, security.Options{})
	h := handler(e.svc, nil)
	for i := range 600 {
		e.clock.Add(1)
		addr := netip.AddrFrom4([4]byte{198, 51, byte(i / 250), byte(i%250 + 1)})
		get(h, "/api/v1/ping", netip.AddrPortFrom(addr, 1).String())
	}
	items := e.svc.Connections("", 500).Items
	if len(items) != 500 {
		t.Fatalf("kept %d connections", len(items))
	}
	if items[0].Client != "198.51.2.100" {
		t.Fatalf("newest = %s", items[0].Client)
	}
}
