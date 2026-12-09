package network

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"time"
)

type PolicyLoader func(context.Context) (Policy, error)

// AccessPolicyLoader returns the effective administrator access policy.
type AccessPolicyLoader func(context.Context) (AccessPolicy, error)

// Gate enforces client-address rules before any application or built-in route.
// LoadPolicy is called for each request so administrator changes and local CLI
// recovery apply immediately without restarting the server.
type Gate struct {
	TrustedProxies  []netip.Prefix
	ManagementCIDRs []netip.Prefix
	Lookup          CountryLookup
	// LoadPolicy is the earlier country-only loader, kept for callers and tests that
	// predate versioned policies. LoadAccessPolicy wins when both are set.
	LoadPolicy       PolicyLoader
	LoadAccessPolicy AccessPolicyLoader
	Logger           *slog.Logger
	Now              func() time.Time
}

// Policy returns the policy the gate would enforce now.
func (g *Gate) Policy(ctx context.Context) (AccessPolicy, error) {
	if g.LoadAccessPolicy != nil {
		return g.LoadAccessPolicy(ctx)
	}
	policy := DefaultPolicy()
	if g.LoadPolicy != nil {
		var err error
		if policy, err = g.LoadPolicy(ctx); err != nil {
			return AccessPolicy{}, err
		}
	}
	return AccessPolicyFromLegacy(policy).Normalize()
}

// Evaluator returns the evaluator for the gate's host-owned inputs.
func (g *Gate) Evaluator() Evaluator {
	return Evaluator{ManagementCIDRs: g.ManagementCIDRs, Lookup: g.Lookup}
}

func (g *Gate) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Middleware denies unknown or disallowed clients with the same generic response,
// without revealing whether a route exists. It rewrites RemoteAddr to the resolved
// visitor IP for downstream authentication limits and audit logs.
func (g *Gate) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g == nil {
			next.ServeHTTP(w, r)
			return
		}
		log := g.Logger
		if log == nil {
			log = slog.Default()
		}
		note := connNoteFrom(r.Context())
		ip, err := ResolveClientIP(r, g.TrustedProxies)
		if err != nil {
			if note != nil {
				note.Reason = ReasonUnresolved
			}
			log.Warn("client access denied", "reason", "client_address_unresolved", "detail", err.Error())
			writeAccessError(w, http.StatusForbidden, "access_denied", "access denied")
			return
		}
		policy, err := g.Policy(r.Context())
		if err != nil {
			// The host-owned management networks stay a recovery path even when the
			// stored policy cannot be read.
			if contains(g.ManagementCIDRs, ip) {
				g.forward(next, w, r, ip)
				return
			}
			log.Warn("client access policy unavailable", "error", err.Error())
			writeAccessError(w, http.StatusServiceUnavailable, "service_unavailable", "service unavailable")
			return
		}
		decision := g.Evaluator().Evaluate(ip, policy, g.now())
		if note != nil {
			peer, perr := parsePeer(r.RemoteAddr)
			*note = ConnNote{Evaluated: true, Client: ip, ViaTrustedProxy: perr == nil && contains(g.TrustedProxies, peer),
				Allowed: decision.Allowed, Reason: decision.Reason, Rule: decision.Rule, Country: decision.Country, User: note.User}
		}
		if !decision.Allowed {
			writeAccessError(w, http.StatusForbidden, "access_denied", "access denied")
			return
		}
		g.forward(next, w, r, ip)
	})
}

type clientInfoKey struct{}

// ClientInfo describes how the gate resolved the current request's client.
type ClientInfo struct {
	IP netip.Addr
	// ViaTrustedProxy is true when the TCP peer was a configured trusted proxy and the
	// client address came from its X-Forwarded-For chain.
	ViaTrustedProxy bool
}

// ClientInfoFrom returns the gate's resolution for r, if the gate handled it.
func ClientInfoFrom(ctx context.Context) (ClientInfo, bool) {
	info, ok := ctx.Value(clientInfoKey{}).(ClientInfo)
	return info, ok
}

func (g *Gate) forward(next http.Handler, w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	peer, err := parsePeer(r.RemoteAddr)
	info := ClientInfo{IP: ip, ViaTrustedProxy: err == nil && contains(g.TrustedProxies, peer.Unmap())}
	request := r.Clone(context.WithValue(r.Context(), clientInfoKey{}, info))
	request.RemoteAddr = net.JoinHostPort(ip.String(), "0")
	next.ServeHTTP(w, request)
}

func writeAccessError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
