package network

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

func mustPolicy(t *testing.T, p AccessPolicy) AccessPolicy {
	t.Helper()
	n, err := p.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEvaluatePrecedence(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	lookup := countryMap{
		"198.51.100.1": "SA", "198.51.100.2": "US", "198.51.100.3": "GB", "198.51.100.4": "",
		"2001:db8::5": "US", "10.1.2.3": "", "203.0.113.9": "SA",
	}
	base := DefaultAccessPolicy()
	base.Allowances = []CountryAllowance{{Country: "GB", Start: now.Add(-time.Minute), End: now.Add(time.Minute), Reason: "visit"},
		{Country: "US", Start: future, End: future.Add(time.Hour), Reason: "later"}}
	base.Rules = []NetworkRule{
		{Action: RuleBlock, CIDR: "203.0.113.0/24"},
		{Action: RuleTrust, CIDR: "203.0.113.0/28"},
		{Action: RuleTrust, CIDR: "2001:db8::/64"},
		{Action: RuleBlock, CIDR: "198.51.100.2", ExpiresAt: &past},
		{Action: RuleTrust, CIDR: "198.51.100.4/32", ExpiresAt: &future},
	}
	p := mustPolicy(t, base)
	e := Evaluator{ManagementCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("203.0.113.8/29")}, Lookup: lookup}
	for _, tc := range []struct {
		ip, reason string
		allowed    bool
	}{
		{"198.51.100.1", ReasonCountryAllowed, true},
		{"198.51.100.2", ReasonCountryDenied, false},        // expired block rule is ignored
		{"198.51.100.3", ReasonTemporaryAllow, true},        // active GB allowance
		{"198.51.100.4", ReasonTrustedRule, true},           // unknown country but trusted rule not yet expired
		{"198.51.100.9", ReasonUnknownDenied, false},        // no data
		{"203.0.113.9", ReasonBlockedRule, false},           // block beats overlapping trust and management networks
		{"10.1.2.3", ReasonManagementNetwork, true},         // host management network, no LAN auto-trust otherwise
		{"192.168.1.1", ReasonUnknownDenied, false},         // private address is not exempt
		{"2001:db8::5", ReasonTrustedRule, true},            // IPv6 trust rule
		{"::ffff:198.51.100.1", ReasonCountryAllowed, true}, // mapped address unmapped
	} {
		d := e.Evaluate(netip.MustParseAddr(tc.ip), p, now)
		if d.Allowed != tc.allowed || d.Reason != tc.reason {
			t.Errorf("%s: got %+v, want allowed=%v reason=%s", tc.ip, d, tc.allowed, tc.reason)
		}
	}
	if d := e.Evaluate(netip.Addr{}, p, now); d.Allowed || d.Reason != ReasonUnresolved {
		t.Errorf("invalid address: %+v", d)
	}

	// Geo disabled skips country rules only; block rules still apply.
	off := p
	off.GeoEnabled = false
	if d := e.Evaluate(netip.MustParseAddr("198.51.100.2"), off, now); !d.Allowed || d.Reason != ReasonGeoDisabled {
		t.Errorf("geo disabled: %+v", d)
	}
	if d := e.Evaluate(netip.MustParseAddr("203.0.113.9"), off, now); d.Allowed {
		t.Errorf("geo disabled must keep block rules: %+v", d)
	}
	// Unknown allow.
	unk := p
	unk.UnknownCountry = "allow"
	if d := e.Evaluate(netip.MustParseAddr("198.51.100.9"), unk, now); !d.Allowed || d.Reason != ReasonUnknownAllowed {
		t.Errorf("unknown allow: %+v", d)
	}
	// Missing database follows the unknown policy.
	if d := (Evaluator{}).Evaluate(netip.MustParseAddr("198.51.100.1"), p, now); d.Allowed || d.Reason != ReasonUnknownDenied {
		t.Errorf("no database: %+v", d)
	}
	// Block mode.
	blk := p
	blk.Mode, blk.Countries = "block", []string{"US"}
	blk.Allowances = nil
	if d := e.Evaluate(netip.MustParseAddr("198.51.100.3"), blk, now); !d.Allowed {
		t.Errorf("block mode unlisted: %+v", d)
	}
}

func TestAllowanceWindowIsStartInclusiveEndExclusive(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	p := mustPolicy(t, AccessPolicy{GeoEnabled: true, Mode: "allow", Countries: []string{}, UnknownCountry: "deny",
		Allowances: []CountryAllowance{{Country: "us", Start: start, End: end, Reason: "trip"}}})
	e := Evaluator{Lookup: countryMap{"198.51.100.2": "US"}}
	ip := netip.MustParseAddr("198.51.100.2")
	for at, want := range map[time.Time]bool{start.Add(-time.Nanosecond): false, start: true, end.Add(-time.Second): true, end: false} {
		if got := e.Evaluate(ip, p, at).Allowed; got != want {
			t.Errorf("at %s allowed=%v want %v", at, got, want)
		}
	}
}

func TestNormalizeRules(t *testing.T) {
	p := mustPolicy(t, AccessPolicy{GeoEnabled: true, Mode: "allow", Countries: []string{"sa", "in"}, UnknownCountry: "deny", Rules: []NetworkRule{
		{Action: RuleBlock, CIDR: " 192.0.2.77/24 "}, {Action: RuleTrust, CIDR: "2001:DB8::1"}, {Action: RuleTrust, CIDR: "::ffff:10.0.0.0/104"},
	}})
	got := []string{p.Rules[0].CIDR, p.Rules[1].CIDR, p.Rules[2].CIDR, strings.Join(p.Countries, ",")}
	want := []string{"192.0.2.0/24", "2001:db8::1/128", "10.0.0.0/8", "IN,SA"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("normalized %d = %q, want %q", i, got[i], want[i])
		}
	}
	for _, bad := range []NetworkRule{{Action: RuleBlock, CIDR: "::/0"}, {Action: RuleBlock, CIDR: "fe80::1%eth0"}, {Action: "deny", CIDR: "10.0.0.1"}} {
		if _, err := (AccessPolicy{GeoEnabled: true, Mode: "allow", Countries: []string{}, UnknownCountry: "deny", Rules: []NetworkRule{bad}}).Normalize(); err == nil {
			t.Errorf("rule %+v accepted", bad)
		}
	}
	dup := AccessPolicy{GeoEnabled: true, Mode: "allow", Countries: []string{}, UnknownCountry: "deny", Rules: []NetworkRule{{Action: RuleBlock, CIDR: "10.0.0.1"}, {Action: RuleBlock, CIDR: "10.0.0.1/32"}}}
	if _, err := dup.Normalize(); err == nil {
		t.Error("duplicate rule accepted")
	}
	many := AccessPolicy{GeoEnabled: true, Mode: "allow", Countries: []string{}, UnknownCountry: "deny"}
	for i := 0; i <= MaxPolicyRules; i++ {
		many.Rules = append(many.Rules, NetworkRule{Action: RuleBlock, CIDR: netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 1}).String()})
	}
	if _, err := many.Normalize(); err == nil {
		t.Error("rule limit not enforced")
	}
}
