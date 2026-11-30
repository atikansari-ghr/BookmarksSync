package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/network"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

// NetworkPolicy is the versioned access policy store (see network.PolicyStore).
type NetworkPolicy interface {
	State(context.Context) (network.PolicyState, error)
	Apply(context.Context, int64, int64, network.AccessPolicy) (network.Revision, error)
	Undo(context.Context, int64, int64) (network.Revision, error)
	Confirm(context.Context, int64, int64) (network.Revision, error)
	Cancel(context.Context, int64, int64) (network.Revision, error)
	History(context.Context, int) ([]network.Revision, error)
	ConfirmWindow() time.Duration
}

// NetworkGate evaluates a client address with the host-owned inputs (management
// networks and the country database) the server's gate uses.
type NetworkGate interface {
	Evaluator() network.Evaluator
}

const (
	networkPolicyPrefix    = "/api/v1/admin/network-policy"
	networkPolicyBodyLimit = 256 << 10
	localTimeLayout        = "2006-01-02T15:04"
)

// Policy JSON as exchanged with the admin UI. Times are accepted either as RFC 3339
// (with an offset) or as "YYYY-MM-DDTHH:MM" local wall time in the policy's display
// time zone; they are always returned in UTC with a local rendering beside them.
type policyRuleJSON struct {
	Action      string `json:"action"`
	CIDR        string `json:"cidr"`
	Description string `json:"description"`
	ExpiresAt   string `json:"expiresAt"`
}

type policyAllowanceJSON struct {
	Country string `json:"country"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Reason  string `json:"reason"`
}

type policyJSON struct {
	GeoEnabled     *bool                 `json:"geoEnabled"`
	Mode           string                `json:"mode"`
	Countries      []string              `json:"countries"`
	UnknownCountry string                `json:"unknownCountry"`
	Allowances     []policyAllowanceJSON `json:"allowances"`
	Rules          []policyRuleJSON      `json:"rules"`
	TimeZone       string                `json:"timeZone"`
}

func parsePolicyTime(raw string, loc *time.Location) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	t, err := time.ParseInLocation(localTimeLayout, raw, loc)
	if err != nil {
		return time.Time{}, errors.New("times must look like 2026-12-01T09:00")
	}
	return t.UTC(), nil
}

func (in policyJSON) toPolicy() (network.AccessPolicy, error) {
	if in.GeoEnabled == nil || in.Countries == nil {
		return network.AccessPolicy{}, errors.New("geoEnabled and countries are required")
	}
	tz := in.TimeZone
	if tz == "" {
		tz = network.DefaultTimeZone
	}
	loc, err := network.LoadTimeZone(tz)
	if err != nil {
		return network.AccessPolicy{}, err
	}
	p := network.AccessPolicy{GeoEnabled: *in.GeoEnabled, Mode: in.Mode, Countries: in.Countries, UnknownCountry: in.UnknownCountry, TimeZone: tz}
	for i, r := range in.Rules {
		rule := network.NetworkRule{Action: r.Action, CIDR: r.CIDR, Description: r.Description}
		if strings.TrimSpace(r.ExpiresAt) != "" {
			t, err := parsePolicyTime(r.ExpiresAt, loc)
			if err != nil {
				return network.AccessPolicy{}, errors.New("rule " + strconv.Itoa(i+1) + ": " + err.Error())
			}
			rule.ExpiresAt = &t
		}
		p.Rules = append(p.Rules, rule)
	}
	for i, a := range in.Allowances {
		start, err := parsePolicyTime(a.Start, loc)
		if err != nil {
			return network.AccessPolicy{}, errors.New("allowance " + strconv.Itoa(i+1) + " start: " + err.Error())
		}
		end, err := parsePolicyTime(a.End, loc)
		if err != nil {
			return network.AccessPolicy{}, errors.New("allowance " + strconv.Itoa(i+1) + " end: " + err.Error())
		}
		p.Allowances = append(p.Allowances, network.CountryAllowance{Country: a.Country, Start: start, End: end, Reason: a.Reason})
	}
	return p.Normalize()
}

func policyView(p network.AccessPolicy, now time.Time) map[string]any {
	loc, err := network.LoadTimeZone(p.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	local := func(t time.Time) string { return t.In(loc).Format(localTimeLayout) }
	rules := make([]map[string]any, 0, len(p.Rules))
	for _, r := range p.Rules {
		item := map[string]any{"action": r.Action, "cidr": r.CIDR, "description": r.Description, "expiresAt": nil, "expiresLocal": "", "active": true}
		if r.ExpiresAt != nil {
			item["expiresAt"] = r.ExpiresAt.UTC().Format(time.RFC3339)
			item["expiresLocal"] = local(*r.ExpiresAt)
			item["active"] = now.Before(*r.ExpiresAt)
		}
		rules = append(rules, item)
	}
	allowances := make([]map[string]any, 0, len(p.Allowances))
	for _, a := range p.Allowances {
		status := "active"
		if now.Before(a.Start) {
			status = "scheduled"
		} else if !now.Before(a.End) {
			status = "expired"
		}
		allowances = append(allowances, map[string]any{"country": a.Country, "start": a.Start.UTC().Format(time.RFC3339), "end": a.End.UTC().Format(time.RFC3339),
			"startLocal": local(a.Start), "endLocal": local(a.End), "reason": a.Reason, "status": status})
	}
	return map[string]any{"geoEnabled": p.GeoEnabled, "mode": p.Mode, "countries": p.Countries, "unknownCountry": p.UnknownCountry,
		"allowances": allowances, "rules": rules, "timeZone": p.TimeZone}
}

func revisionView(r network.Revision) map[string]any {
	v := map[string]any{"id": r.ID, "state": r.State, "kind": r.Kind, "createdAt": r.CreatedAt.Format(time.RFC3339)}
	if r.ActorID > 0 {
		v["actorId"] = r.ActorID
	}
	if r.ConfirmBy != nil {
		v["confirmBy"] = r.ConfirmBy.Format(time.RFC3339)
	}
	if r.ResolvedAt != nil {
		v["resolvedAt"] = r.ResolvedAt.Format(time.RFC3339)
	}
	if r.ResolvedBy > 0 {
		v["resolvedBy"] = r.ResolvedBy
	}
	return v
}

func (a *API) geoStatus() (bool, time.Time, string) {
	available, built := a.system.GeoIPAvailable, a.system.GeoIPBuildTime
	if a.system.GeoIPStatus != nil {
		available, built = a.system.GeoIPStatus()
	}
	edition := ""
	if a.system.GeoIPEdition != nil && available {
		edition = a.system.GeoIPEdition()
	}
	return available, built, edition
}

func clientInfo(r *http.Request) network.ClientInfo {
	if info, ok := network.ClientInfoFrom(r.Context()); ok {
		return info
	}
	return network.ClientInfo{IP: security.ClientIP(r)}
}

func decisionView(d network.Decision) map[string]any {
	return map[string]any{"allowed": d.Allowed, "reason": d.Reason, "country": d.Country, "rule": d.Rule}
}

func (a *API) networkPolicySnapshot(r *http.Request, st network.PolicyState) map[string]any {
	now := a.now()
	available, built, edition := a.geoStatus()
	eval := a.networkGate.Evaluator()
	client := clientInfo(r)
	effective := st.Effective()
	out := map[string]any{
		"version":   st.Confirmed.ID,
		"confirmed": revisionView(st.Confirmed),
		"policy":    policyView(st.Confirmed.Policy, now),
		"pending":   nil,
		"database":  map[string]any{"available": available, "buildTime": geoBuildTime(built), "edition": edition},
		"hostSettings": map[string]any{
			// Host-owned settings come from the server environment and are read-only
			// here. Ranges are not exposed; only counts and whether you match.
			"source":                 "environment",
			"trustedProxyCount":      a.system.TrustedProxyCount,
			"managementNetworkCount": len(eval.ManagementCIDRs),
			"youAreInManagement":     prefixesContain(eval.ManagementCIDRs, client.IP),
		},
		"connection": map[string]any{
			"ip": addrString(client.IP), "viaTrustedProxy": client.ViaTrustedProxy,
			"decision": decisionView(eval.Evaluate(client.IP, effective.Policy, now)),
		},
		"confirmWindowSeconds": int(a.networkPolicy.ConfirmWindow() / time.Second),
		"serverTime":           now.UTC().Format(time.RFC3339),
	}
	if st.Pending != nil {
		pending := revisionView(*st.Pending)
		pending["policy"] = policyView(st.Pending.Policy, now)
		pending["secondsLeft"] = max(0, int(st.Pending.ConfirmBy.Sub(now)/time.Second))
		out["pending"] = pending
	}
	return out
}

func addrString(ip netip.Addr) string {
	if !ip.IsValid() {
		return ""
	}
	return ip.String()
}

func prefixesContain(prefixes []netip.Prefix, ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	for _, p := range prefixes {
		if p.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

func decodePolicyBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, networkPolicyBodyLimit)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONError(w, err)
		return false
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeJSONError(w, err)
		return false
	}
	return true
}

// lockoutWarnings explains the risks of a proposed policy for the current client and
// for everyone else.
func lockoutWarnings(p network.AccessPolicy, you network.Decision, dbAvailable bool) []string {
	warnings := []string{}
	if !you.Allowed {
		warnings = append(warnings, "This change would block your current connection. Unless you confirm it from an allowed connection within the confirmation window, it is rolled back automatically.")
	}
	if p.GeoEnabled && p.UnknownCountry == "allow" && !dbAvailable {
		warnings = append(warnings, "The country database is unavailable, so with unknown locations allowed every address passes the country check.")
	}
	if p.GeoEnabled && p.Mode == "allow" && len(p.Countries) == 0 {
		warnings = append(warnings, "The allow list is empty: only trusted networks, temporary allowances and (if allowed) unknown locations can connect.")
	}
	if !p.GeoEnabled {
		warnings = append(warnings, "Geographic filtering is off: country rules are skipped. Block rules, sign-in and rate limits still apply.")
	}
	return warnings
}

func writeNetworkPolicyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, network.ErrPolicyConflict):
		server.WriteError(w, http.StatusConflict, "policy_conflict", err.Error())
	case errors.Is(err, network.ErrPolicyPending):
		server.WriteError(w, http.StatusConflict, "policy_pending", err.Error())
	case errors.Is(err, network.ErrNotPending):
		server.WriteError(w, http.StatusConflict, "policy_not_pending", err.Error())
	case errors.Is(err, network.ErrNothingToUndo):
		server.WriteError(w, http.StatusConflict, "nothing_to_undo", err.Error())
	default:
		writeDomainError(w, err)
	}
}

func (a *API) auditNetworkPolicy(r *http.Request, event string) {
	if a.security != nil {
		if err := a.security.Record(r.Context(), security.Event{Event: event, Outcome: security.OutcomeSuccess,
			ActorID: principalFrom(r).user.ID, TargetType: "system", IP: security.ClientIP(r)}); err != nil {
			a.log.Warn("access policy audit failed", "event", event, "error", err)
		}
	}
	a.recordAdminActivity(r, "system_settings_updated", "system", 0)
}

// serveNetworkPolicy answers the versioned access-policy routes.
func (a *API) serveNetworkPolicy(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p != networkPolicyPrefix && !strings.HasPrefix(p, networkPolicyPrefix+"/") {
		return false
	}
	if a.networkPolicy == nil || a.networkGate == nil {
		server.WriteError(w, http.StatusServiceUnavailable, "not_configured", "access policy management is not configured")
		return true
	}
	actor := principalFrom(r).user.ID
	switch {
	case p == networkPolicyPrefix && r.Method == http.MethodGet:
		st, err := a.networkPolicy.State(r.Context())
		if err != nil {
			a.log.Warn("access policy unavailable", "error", err.Error())
			server.WriteError(w, http.StatusServiceUnavailable, "network_policy_unavailable", "network policy is unavailable")
			return true
		}
		writeJSON(w, http.StatusOK, a.networkPolicySnapshot(r, st))

	case p == networkPolicyPrefix+"/preview" && r.Method == http.MethodPost:
		var in struct {
			Policy      policyJSON `json:"policy"`
			TestAddress string     `json:"testAddress"`
		}
		if !decodePolicyBody(w, r, &in) {
			return true
		}
		proposed, err := in.Policy.toPolicy()
		if err != nil {
			server.WriteError(w, http.StatusBadRequest, "invalid_policy", err.Error())
			return true
		}
		st, err := a.networkPolicy.State(r.Context())
		if err != nil {
			server.WriteError(w, http.StatusServiceUnavailable, "network_policy_unavailable", "network policy is unavailable")
			return true
		}
		now := a.now()
		eval := a.networkGate.Evaluator()
		client := clientInfo(r)
		you := eval.Evaluate(client.IP, proposed, now)
		available, _, _ := a.geoStatus()
		out := map[string]any{
			"you":      map[string]any{"ip": addrString(client.IP), "current": decisionView(eval.Evaluate(client.IP, st.Effective().Policy, now)), "proposed": decisionView(you)},
			"warnings": lockoutWarnings(proposed, you, available),
			"policy":   policyView(proposed, now),
		}
		if strings.TrimSpace(in.TestAddress) != "" {
			ip, err := netip.ParseAddr(strings.TrimSpace(in.TestAddress))
			if err != nil || ip.Zone() != "" {
				server.WriteError(w, http.StatusBadRequest, "invalid_address", "test address must be an IPv4 or IPv6 address")
				return true
			}
			ip = ip.Unmap()
			out["test"] = map[string]any{"ip": ip.String(), "current": decisionView(eval.Evaluate(ip, st.Effective().Policy, now)), "proposed": decisionView(eval.Evaluate(ip, proposed, now))}
		}
		writeJSON(w, http.StatusOK, out)

	case p == networkPolicyPrefix && r.Method == http.MethodPost:
		var in struct {
			BaseVersion       int64      `json:"baseVersion"`
			Policy            policyJSON `json:"policy"`
			AcceptLockoutRisk bool       `json:"acceptLockoutRisk"`
		}
		if !decodePolicyBody(w, r, &in) {
			return true
		}
		proposed, err := in.Policy.toPolicy()
		if err != nil {
			server.WriteError(w, http.StatusBadRequest, "invalid_policy", err.Error())
			return true
		}
		if you := a.networkGate.Evaluator().Evaluate(clientInfo(r).IP, proposed, a.now()); !you.Allowed && !in.AcceptLockoutRisk {
			server.WriteError(w, http.StatusConflict, "lockout_risk", "this change would block your current connection; preview it and confirm the risk to continue")
			return true
		}
		if _, err := a.networkPolicy.Apply(r.Context(), actor, in.BaseVersion, proposed); err != nil {
			writeNetworkPolicyError(w, err)
			return true
		}
		a.auditNetworkPolicy(r, "network_policy_applied")
		a.writeNetworkPolicyState(w, r, http.StatusAccepted)

	case p == networkPolicyPrefix+"/undo" && r.Method == http.MethodPost:
		var in struct {
			BaseVersion int64 `json:"baseVersion"`
		}
		if !decodeRequiredJSON(w, r, &in, "baseVersion") {
			return true
		}
		if _, err := a.networkPolicy.Undo(r.Context(), actor, in.BaseVersion); err != nil {
			writeNetworkPolicyError(w, err)
			return true
		}
		a.auditNetworkPolicy(r, "network_policy_undo_applied")
		a.writeNetworkPolicyState(w, r, http.StatusAccepted)

	case r.Method == http.MethodPost && r.PathValue("id") != "" && (p == networkPolicyPrefix+"/"+r.PathValue("id")+"/confirm" || p == networkPolicyPrefix+"/"+r.PathValue("id")+"/cancel"):
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "invalid revision id")
			return true
		}
		if strings.HasSuffix(p, "/confirm") {
			st, err := a.networkPolicy.State(r.Context())
			if err != nil {
				writeNetworkPolicyError(w, err)
				return true
			}
			// Confirmation must itself pass the new policy. The gate already enforced
			// the pending policy for this request; this re-check makes it explicit.
			if st.Pending == nil || st.Pending.ID != id {
				writeNetworkPolicyError(w, network.ErrNotPending)
				return true
			}
			if d := a.networkGate.Evaluator().Evaluate(clientInfo(r).IP, st.Pending.Policy, a.now()); !d.Allowed {
				server.WriteError(w, http.StatusForbidden, "access_denied", "access denied")
				return true
			}
			if _, err := a.networkPolicy.Confirm(r.Context(), actor, id); err != nil {
				writeNetworkPolicyError(w, err)
				return true
			}
			a.auditNetworkPolicy(r, "network_policy_confirmed")
		} else {
			if _, err := a.networkPolicy.Cancel(r.Context(), actor, id); err != nil {
				writeNetworkPolicyError(w, err)
				return true
			}
			a.auditNetworkPolicy(r, "network_policy_canceled")
		}
		a.writeNetworkPolicyState(w, r, http.StatusOK)

	case p == networkPolicyPrefix+"/revisions" && r.Method == http.MethodGet:
		limit, err := queryInt(r, "limit", 20)
		if err != nil || limit < 1 || limit > 200 {
			server.WriteError(w, http.StatusBadRequest, "invalid_request", "limit must be 1-200")
			return true
		}
		revs, err := a.networkPolicy.History(r.Context(), int(limit))
		if err != nil {
			writeNetworkPolicyError(w, err)
			return true
		}
		items := make([]map[string]any, 0, len(revs))
		for _, rev := range revs {
			items = append(items, revisionView(rev))
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})

	default:
		return false
	}
	return true
}

func (a *API) writeNetworkPolicyState(w http.ResponseWriter, r *http.Request, status int) {
	st, err := a.networkPolicy.State(r.Context())
	if err != nil {
		server.WriteError(w, http.StatusInternalServerError, "network_policy_unavailable", "network policy could not be loaded")
		return
	}
	writeJSON(w, status, a.networkPolicySnapshot(r, st))
}
