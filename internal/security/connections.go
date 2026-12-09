package security

import (
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/atikansari-ghr/BookmarksSync/internal/network"
)

// Connection log limits. The log is memory-only diagnostics: it is never written to
// the database, is cleared on restart, and keeps at most maxConnections distinct
// connections (oldest last-seen evicted first).
const (
	maxConnections     = 500
	maxForwardedLength = 512
	maxUserAgentLength = 200
)

// ConnectionReasonBlocked is the reason reported for requests refused by an
// address block (failed sign-ins or a manual block) after the gate allowed them.
const ConnectionReasonBlocked = "address_blocked"

type connKey struct {
	client, peer, forwarded, realIP string
	decision, reason, rule          string
	user, userAgent                 string
}

// Connection is one distinct client seen recently, grouped by how it reached the
// server and how it was judged.
type Connection struct {
	// Client is the address the access policy judged (empty when it could not be
	// resolved).
	Client string `json:"client"`
	// Peer is the TCP peer: the client itself, or the last proxy/tunnel hop.
	Peer string `json:"peer"`
	// PeerTrustedProxy is true when Peer is listed in BOOKMARKSYNC_TRUSTED_PROXIES,
	// so the client came from its X-Forwarded-For header.
	PeerTrustedProxy bool   `json:"peerTrustedProxy"`
	ForwardedFor     string `json:"forwardedFor"`
	RealIP           string `json:"realIp"`
	Country          string `json:"country"`
	// Decision is allowed, denied_network or denied_block.
	Decision   string    `json:"decision"`
	Reason     string    `json:"reason"`
	Rule       string    `json:"rule"`
	User       string    `json:"user"`
	UserAgent  string    `json:"userAgent"`
	Category   string    `json:"category"`
	LastStatus int       `json:"lastStatus"`
	Requests   int64     `json:"requests"`
	FirstSeen  time.Time `json:"firstSeen"`
	LastSeen   time.Time `json:"lastSeen"`
}

type connectionLog struct {
	mu      sync.Mutex
	entries map[connKey]*Connection
	since   time.Time
}

func newConnectionLog(now time.Time) connectionLog {
	return connectionLog{entries: map[connKey]*Connection{}, since: now}
}

// recordConnection adds one finished request to the connection log.
func (s *Service) recordConnection(r *http.Request, note *network.ConnNote, decision string, status int, at time.Time) {
	peer := ""
	peerTrusted := false
	if ip, err := parseRemote(r.RemoteAddr); err == nil {
		peer = ip.String()
		peerTrusted = prefixesContain(s.opts.TrustedProxies, ip)
	}
	c := Connection{Peer: peer, PeerTrustedProxy: peerTrusted,
		ForwardedFor: clip(strings.Join(r.Header.Values("X-Forwarded-For"), ", "), maxForwardedLength),
		RealIP:       clip(r.Header.Get("X-Real-IP"), 64),
		Decision:     decision, UserAgent: clip(r.UserAgent(), maxUserAgentLength), Category: Category(r.URL.Path), LastStatus: status}
	if note != nil {
		if note.Client.IsValid() {
			c.Client = note.Client.String()
		}
		c.Reason, c.Rule, c.Country, c.User = note.Reason, note.Rule, note.Country, note.User
	}
	if decision == DecisionDeniedBlock {
		c.Reason = ConnectionReasonBlocked
	}
	if c.Client == "" && decision != DecisionDeniedNetwork {
		c.Client = peer
	}
	key := connKey{c.Client, c.Peer, c.ForwardedFor, c.RealIP, c.Decision, c.Reason, c.Rule, c.User, c.UserAgent}

	l := &s.conns
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.entries[key]; ok {
		e.Requests++
		e.LastSeen = at
		e.LastStatus = status
		e.Category = c.Category
		return
	}
	if len(l.entries) >= maxConnections {
		var oldest connKey
		var oldestAt time.Time
		first := true
		for k, e := range l.entries {
			if first || e.LastSeen.Before(oldestAt) {
				oldest, oldestAt, first = k, e.LastSeen, false
			}
		}
		delete(l.entries, oldest)
	}
	if c.Country == "" && c.Client != "" && c.Reason != network.ReasonUnknownDenied && c.Reason != network.ReasonUnknownAllowed {
		if ip, err := netip.ParseAddr(c.Client); err == nil {
			c.Country = s.country(ip)
		}
	}
	c.Requests = 1
	c.FirstSeen, c.LastSeen = at, at
	l.entries[key] = &c
}

// ConnectionReport is the connection log as served to administrators.
type ConnectionReport struct {
	Items          []Connection `json:"items"`
	Since          time.Time    `json:"since"`
	Capacity       int          `json:"capacity"`
	TrustedProxies []string     `json:"trustedProxies"`
	YourAddress    string       `json:"yourAddress"`
}

// Connections returns recent connections, newest first. decision filters by
// "allowed", "denied" (either denial) or "" for all.
func (s *Service) Connections(decision string, limit int) ConnectionReport {
	l := &s.conns
	l.mu.Lock()
	items := make([]Connection, 0, len(l.entries))
	for _, e := range l.entries {
		switch decision {
		case "allowed":
			if e.Decision != DecisionAllowed {
				continue
			}
		case "denied":
			if e.Decision == DecisionAllowed {
				continue
			}
		}
		items = append(items, *e)
	}
	since := l.since
	l.mu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].LastSeen.After(items[j].LastSeen) })
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	proxies := make([]string, 0, len(s.opts.TrustedProxies))
	for _, p := range s.opts.TrustedProxies {
		proxies = append(proxies, p.String())
	}
	return ConnectionReport{Items: items, Since: since, Capacity: maxConnections, TrustedProxies: proxies}
}

// ClearConnections empties the connection log.
func (s *Service) ClearConnections() {
	l := &s.conns
	l.mu.Lock()
	l.entries = map[connKey]*Connection{}
	l.since = s.now()
	l.mu.Unlock()
}

func parseRemote(remote string) (netip.Addr, error) {
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return ap.Addr().Unmap().WithZone(""), nil
	}
	ip, err := netip.ParseAddr(remote)
	if err != nil {
		return netip.Addr{}, err
	}
	return ip.Unmap().WithZone(""), nil
}

func prefixesContain(prefixes []netip.Prefix, ip netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// clip trims s to at most n bytes on a rune boundary and drops control characters.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s + "…"
}
