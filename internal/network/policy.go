package network

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	_ "time/tzdata" // IANA zones for the policy display time zone on every platform
	"unicode/utf8"
)

// Access policy limits keep the per-request evaluation and the stored JSON small.
const (
	MaxPolicyRules      = 500
	MaxPolicyAllowances = 100
	MaxRuleDescription  = 200
	MaxAllowanceReason  = 200
	DefaultTimeZone     = "Asia/Riyadh"
)

// Rule actions for explicit administrator IP/CIDR rules.
const (
	RuleBlock = "block"
	RuleTrust = "trust"
)

// Decision reasons. They are fixed codes so the UI, audit and tests never depend on
// free text.
const (
	ReasonUnresolved        = "client_address_unresolved"
	ReasonBlockedRule       = "blocked_rule"
	ReasonManagementNetwork = "management_network"
	ReasonTrustedRule       = "trusted_rule"
	ReasonGeoDisabled       = "geo_disabled"
	ReasonUnknownDenied     = "unknown_country_denied"
	ReasonUnknownAllowed    = "unknown_country_allowed"
	ReasonTemporaryAllow    = "temporary_allowance"
	ReasonCountryAllowed    = "country_allowed"
	ReasonCountryDenied     = "country_denied"
)

// NetworkRule is an administrator IP/CIDR rule stored in SQLite. Block rules win over
// every allowance; trust rules bypass country checks only (authentication, rate
// limits and automatic abuse blocks still apply).
type NetworkRule struct {
	Action      string     `json:"action"`
	CIDR        string     `json:"cidr"`
	Description string     `json:"description"`
	ExpiresAt   *time.Time `json:"expiresAt"`
}

// CountryAllowance temporarily admits one country. Start is inclusive and End is
// exclusive; both are stored in UTC.
type CountryAllowance struct {
	Country string    `json:"country"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Reason  string    `json:"reason"`
}

// AccessPolicy is the complete administrator-editable client access policy. It is
// stored as one versioned document so a change, its preview, confirmation and undo
// always cover the same coherent rule set.
type AccessPolicy struct {
	GeoEnabled     bool               `json:"geoEnabled"`
	Mode           string             `json:"mode"`
	Countries      []string           `json:"countries"`
	UnknownCountry string             `json:"unknownCountry"`
	Allowances     []CountryAllowance `json:"allowances"`
	Rules          []NetworkRule      `json:"rules"`
	TimeZone       string             `json:"timeZone"`
}

// DefaultAccessPolicy is the approved default: geographic filtering on, allow Saudi
// Arabia and India, deny unknown locations, no extra rules.
func DefaultAccessPolicy() AccessPolicy {
	return AccessPolicy{GeoEnabled: true, Mode: "allow", Countries: []string{"IN", "SA"}, UnknownCountry: "deny",
		Allowances: []CountryAllowance{}, Rules: []NetworkRule{}, TimeZone: DefaultTimeZone}
}

// AccessPolicyFromLegacy carries an existing country mode/list forward unchanged, so
// an upgrade keeps exactly the access that was effective before it.
func AccessPolicyFromLegacy(p Policy) AccessPolicy {
	ap := DefaultAccessPolicy()
	ap.Mode = p.Mode
	ap.Countries = append([]string{}, p.Countries...)
	return ap
}

// Normalize validates the policy and returns a canonical copy: uppercase sorted
// country codes, masked CIDR prefixes, UTC timestamps and trimmed text.
func (p AccessPolicy) Normalize() (AccessPolicy, error) {
	out := p
	if p.Mode != "allow" && p.Mode != "block" {
		return AccessPolicy{}, errors.New("country mode must be allow or block")
	}
	if p.UnknownCountry != "deny" && p.UnknownCountry != "allow" {
		return AccessPolicy{}, errors.New("unknown-country policy must be deny or allow")
	}
	if p.Countries == nil {
		p.Countries = []string{}
	}
	codes, err := NormalizeCountryCodes(p.Countries)
	if err != nil {
		return AccessPolicy{}, err
	}
	out.Countries = codes
	if out.TimeZone == "" {
		out.TimeZone = DefaultTimeZone
	}
	if _, err := LoadTimeZone(out.TimeZone); err != nil {
		return AccessPolicy{}, err
	}
	if len(p.Rules) > MaxPolicyRules {
		return AccessPolicy{}, fmt.Errorf("at most %d network rules are allowed", MaxPolicyRules)
	}
	if len(p.Allowances) > MaxPolicyAllowances {
		return AccessPolicy{}, fmt.Errorf("at most %d temporary allowances are allowed", MaxPolicyAllowances)
	}
	out.Rules = make([]NetworkRule, 0, len(p.Rules))
	seen := make(map[string]bool, len(p.Rules))
	for i, rule := range p.Rules {
		if rule.Action != RuleBlock && rule.Action != RuleTrust {
			return AccessPolicy{}, fmt.Errorf("rule %d: action must be block or trust", i+1)
		}
		prefix, err := ParseRuleCIDR(rule.CIDR)
		if err != nil {
			return AccessPolicy{}, fmt.Errorf("rule %d: %w", i+1, err)
		}
		desc, err := cleanText(rule.Description, MaxRuleDescription)
		if err != nil {
			return AccessPolicy{}, fmt.Errorf("rule %d: description %w", i+1, err)
		}
		key := rule.Action + " " + prefix.String()
		if seen[key] {
			return AccessPolicy{}, fmt.Errorf("rule %d: duplicate %s rule for %s", i+1, rule.Action, prefix)
		}
		seen[key] = true
		var expires *time.Time
		if rule.ExpiresAt != nil && !rule.ExpiresAt.IsZero() {
			e := rule.ExpiresAt.UTC().Truncate(time.Second)
			expires = &e
		}
		out.Rules = append(out.Rules, NetworkRule{Action: rule.Action, CIDR: prefix.String(), Description: desc, ExpiresAt: expires})
	}
	out.Allowances = make([]CountryAllowance, 0, len(p.Allowances))
	for i, a := range p.Allowances {
		code := strings.ToUpper(strings.TrimSpace(a.Country))
		if !validCountryCodes[code] {
			return AccessPolicy{}, fmt.Errorf("allowance %d: invalid ISO country code %q", i+1, a.Country)
		}
		if a.Start.IsZero() || a.End.IsZero() || !a.End.After(a.Start) {
			return AccessPolicy{}, fmt.Errorf("allowance %d: end must be after start", i+1)
		}
		if a.End.Sub(a.Start) > 366*24*time.Hour {
			return AccessPolicy{}, fmt.Errorf("allowance %d: a temporary allowance can last at most one year", i+1)
		}
		reason, err := cleanText(a.Reason, MaxAllowanceReason)
		if err != nil {
			return AccessPolicy{}, fmt.Errorf("allowance %d: reason %w", i+1, err)
		}
		if reason == "" {
			return AccessPolicy{}, fmt.Errorf("allowance %d: a reason is required", i+1)
		}
		out.Allowances = append(out.Allowances, CountryAllowance{Country: code,
			Start: a.Start.UTC().Truncate(time.Second), End: a.End.UTC().Truncate(time.Second), Reason: reason})
	}
	return out, nil
}

// ParseRuleCIDR accepts a CIDR prefix or a single address (stored as /32 or /128)
// and returns the masked prefix. IPv4-mapped IPv6 addresses are unmapped.
func ParseRuleCIDR(raw string) (netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 64 {
		return netip.Prefix{}, errors.New("an IP address or CIDR range is required")
	}
	if !strings.Contains(raw, "/") {
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, fmt.Errorf("invalid IP address %q", raw)
		}
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(raw)
	if err != nil || prefix.Addr().Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("invalid CIDR range %q", raw)
	}
	if prefix.Addr().Is4In6() {
		bits := prefix.Bits() - 96
		if bits < 0 {
			return netip.Prefix{}, fmt.Errorf("invalid CIDR range %q", raw)
		}
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), bits)
	}
	if prefix.Bits() == 0 {
		return netip.Prefix{}, errors.New("a rule cannot cover every address (/0)")
	}
	return prefix.Masked(), nil
}

// LoadTimeZone accepts only IANA zone names, never Local or file paths.
func LoadTimeZone(name string) (*time.Location, error) {
	if name == "" || len(name) > 64 || name == "Local" || strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
		return nil, fmt.Errorf("invalid time zone %q", name)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("invalid time zone %q", name)
	}
	return loc, nil
}

func cleanText(s string, limit int) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		return "", errors.New("must be valid text")
	}
	if utf8.RuneCountInString(s) > limit {
		return "", fmt.Errorf("must be at most %d characters", limit)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("must not contain control characters")
		}
	}
	return s, nil
}

// Decision is the result of evaluating one client address.
type Decision struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
	Country string `json:"country"`
	// Rule is the matched administrator rule's CIDR, when a rule decided.
	Rule string `json:"rule,omitempty"`
}

// Evaluator holds the host-owned inputs that are not part of the editable policy.
type Evaluator struct {
	// ManagementCIDRs come from the environment and are the preserved host-owned
	// recovery path. They bypass country rules but never administrator block rules.
	ManagementCIDRs []netip.Prefix
	Lookup          CountryLookup
}

// Evaluate applies the required precedence for a resolved client address:
//
//  1. explicit administrator IP/CIDR block
//  2. (automatic abuse blocks are enforced by the security service right after the gate)
//  3. host management networks and administrator trust rules bypass country rules
//  4. geographic filtering disabled skips country rules only
//  5. unavailable/unknown country follows the unknown-country policy
//  6. active temporary country allowance
//  7. permanent country allow/block list
//
// A country lookup error is treated as an unavailable location (step 5). The policy
// must already be normalized.
func (e Evaluator) Evaluate(ip netip.Addr, p AccessPolicy, now time.Time) Decision {
	if !ip.IsValid() {
		return Decision{Reason: ReasonUnresolved}
	}
	ip = ip.Unmap()
	country := ""
	if e.Lookup != nil {
		if code, err := e.Lookup.LookupCountry(ip); err == nil {
			code = strings.ToUpper(code)
			if validCountryCodes[code] {
				country = code
			}
		}
	}
	// The most specific matching block wins only in reporting; any block denies.
	for _, rule := range p.Rules {
		if rule.Action == RuleBlock && ruleActive(rule, now) && ruleContains(rule, ip) {
			return Decision{Reason: ReasonBlockedRule, Country: country, Rule: rule.CIDR}
		}
	}
	if contains(e.ManagementCIDRs, ip) {
		return Decision{Allowed: true, Reason: ReasonManagementNetwork, Country: country}
	}
	for _, rule := range p.Rules {
		if rule.Action == RuleTrust && ruleActive(rule, now) && ruleContains(rule, ip) {
			return Decision{Allowed: true, Reason: ReasonTrustedRule, Country: country, Rule: rule.CIDR}
		}
	}
	if !p.GeoEnabled {
		return Decision{Allowed: true, Reason: ReasonGeoDisabled, Country: country}
	}
	if country == "" {
		if p.UnknownCountry == "allow" {
			return Decision{Allowed: true, Reason: ReasonUnknownAllowed}
		}
		return Decision{Reason: ReasonUnknownDenied}
	}
	for _, a := range p.Allowances {
		if a.Country == country && !now.Before(a.Start) && now.Before(a.End) {
			return Decision{Allowed: true, Reason: ReasonTemporaryAllow, Country: country}
		}
	}
	listed := false
	for _, c := range p.Countries {
		if c == country {
			listed = true
			break
		}
	}
	if listed == (p.Mode == "allow") {
		return Decision{Allowed: true, Reason: ReasonCountryAllowed, Country: country}
	}
	return Decision{Reason: ReasonCountryDenied, Country: country}
}

func ruleActive(rule NetworkRule, now time.Time) bool {
	return rule.ExpiresAt == nil || now.Before(*rule.ExpiresAt)
}

func ruleContains(rule NetworkRule, ip netip.Addr) bool {
	prefix, err := netip.ParsePrefix(rule.CIDR)
	return err == nil && prefix.Contains(ip)
}
