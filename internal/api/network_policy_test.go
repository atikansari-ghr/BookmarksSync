package api_test

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/api"
	"github.com/atikansari-ghr/BookmarksSync/internal/network"
)

type policyLookup map[string]string

func (m policyLookup) LookupCountry(ip netip.Addr) (string, error) { return m[ip.String()], nil }

// lazyPolicy lets the test environment build the API before the store, which needs
// the environment's database.
type lazyPolicy struct{ *network.PolicyStore }

// The test client connects from 192.0.2.1 (see tenv.do).
func newPolicyEnv(t *testing.T, management ...string) (*tenv, *network.PolicyStore) {
	t.Helper()
	holder := &lazyPolicy{}
	e := newTEnvWithOptions(t, nil, nil, func(opts *api.Options) {
		var prefixes []netip.Prefix
		for _, m := range management {
			prefixes = append(prefixes, netip.MustParsePrefix(m))
		}
		opts.NetworkGate = &network.Gate{ManagementCIDRs: prefixes, Lookup: policyLookup{"192.0.2.1": "SA", "198.51.100.7": "US", "198.51.100.8": "GB"}}
		opts.NetworkPolicy = holder
		opts.System.GeoIPStatus = func() (bool, time.Time) { return true, time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC) }
		opts.System.GeoIPEdition = func() string { return "GeoLite2-Country" }
	})
	holder.PolicyStore = network.NewPolicyStore(e.db.SQL(), nil, network.WithPolicyClock(e.clock.Now))
	return e, holder.PolicyStore
}

func policyBody(geo bool, mode string, countries []string, extra map[string]any) map[string]any {
	p := map[string]any{"geoEnabled": geo, "mode": mode, "countries": countries, "unknownCountry": "deny"}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func TestNetworkPolicyStateShowsConnectionDatabaseAndHostSettings(t *testing.T) {
	e, _ := newPolicyEnv(t, "10.9.0.0/16")
	alice, root := e.login(e.alice), e.login(e.root)
	if rec := e.do("GET", "/api/v1/admin/network-policy", nil, alice.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("regular user read policy: %d", rec.Code)
	}
	rec := e.do("GET", "/api/v1/admin/network-policy", nil, root.mods()...)
	if rec.Code != http.StatusOK {
		t.Fatalf("state = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"ip":"192.0.2.1"`, `"country":"SA"`, `"reason":"country_allowed"`, `"edition":"GeoLite2-Country"`, `"managementNetworkCount":1`, `"countries":["IN","SA"]`, `"unknownCountry":"deny"`, `"timeZone":"Asia/Riyadh"`, `"confirmWindowSeconds":120`} {
		if !strings.Contains(body, want) {
			t.Errorf("state missing %s: %s", want, body)
		}
	}
	if strings.Contains(body, "10.9.0.0") {
		t.Fatal("state exposed a host-owned management range")
	}
}

func TestNetworkPolicyApplyConfirmRollbackAndUndo(t *testing.T) {
	e, store := newPolicyEnv(t)
	root := e.login(e.root)
	state := decode(t, e.do("GET", "/api/v1/admin/network-policy", nil, root.mods()...))
	base := int64(state["version"].(float64))

	// A policy that denies the admin's own country needs an explicit risk acknowledgement.
	deny := policyBody(true, "allow", []string{"IN"}, nil)
	if rec := e.do("POST", "/api/v1/admin/network-policy", map[string]any{"baseVersion": base, "policy": deny}, root.mods()...); rec.Code != http.StatusConflict || errCode(t, rec) != "lockout_risk" {
		t.Fatalf("lockout without acknowledgement = %d %s", rec.Code, rec.Body.String())
	}
	preview := e.do("POST", "/api/v1/admin/network-policy/preview", map[string]any{"policy": deny, "testAddress": "198.51.100.7"}, root.mods()...)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), "would block your current connection") || !strings.Contains(preview.Body.String(), `"reason":"country_denied"`) {
		t.Fatalf("preview = %d %s", preview.Code, preview.Body.String())
	}

	// Allow GB too, with a temporary allowance for US entered in Riyadh local time,
	// a trust rule and a block rule.
	next := policyBody(true, "allow", []string{"SA", "GB"}, map[string]any{
		"allowances": []map[string]any{{"country": "us", "start": "2026-11-17T10:00", "end": "2026-11-18T10:00", "reason": "Conference"}},
		"rules":      []map[string]any{{"action": "block", "cidr": "198.51.100.8", "description": "abuse"}, {"action": "trust", "cidr": "203.0.113.0/24"}},
	})
	rec := e.do("POST", "/api/v1/admin/network-policy", map[string]any{"baseVersion": base, "policy": next}, root.mods()...)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	applied := decode(t, rec)
	pending := applied["pending"].(map[string]any)
	pendingID := int64(pending["id"].(float64))
	pp := pending["policy"].(map[string]any)
	allowance := pp["allowances"].([]any)[0].(map[string]any)
	// 10:00 Asia/Riyadh (UTC+3) is 07:00 UTC; the clock is 09:00 UTC so it is active.
	if allowance["start"] != "2026-11-17T07:00:00Z" || allowance["startLocal"] != "2026-11-17T10:00" || allowance["status"] != "active" || allowance["country"] != "US" {
		t.Fatalf("allowance = %#v", allowance)
	}
	if rules := pp["rules"].([]any); rules[0].(map[string]any)["cidr"] != "198.51.100.8/32" {
		t.Fatalf("rules = %#v", rules)
	}
	// A second apply while one is pending is refused.
	if rec := e.do("POST", "/api/v1/admin/network-policy", map[string]any{"baseVersion": base, "policy": next}, root.mods()...); rec.Code != http.StatusConflict || errCode(t, rec) != "policy_pending" {
		t.Fatalf("concurrent apply = %d %s", rec.Code, rec.Body.String())
	}
	// The pending policy is enforced already.
	eff, err := store.Effective(t.Context())
	if err != nil || len(eff.Rules) != 2 {
		t.Fatalf("effective = %+v %v", eff, err)
	}
	// Without confirmation it rolls back at the deadline.
	e.clock.Advance(121 * time.Second)
	eff, err = store.Effective(t.Context())
	if err != nil || len(eff.Rules) != 0 || strings.Join(eff.Countries, ",") != "IN,SA" {
		t.Fatalf("after deadline effective = %+v %v", eff, err)
	}
	if rec := e.do("POST", "/api/v1/admin/network-policy/"+itoa(pendingID)+"/confirm", nil, root.mods()...); rec.Code != http.StatusConflict || errCode(t, rec) != "policy_not_pending" {
		t.Fatalf("late confirm = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := store.ExpirePending(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Apply again and confirm in time.
	root = e.login(e.root)
	rec = e.do("POST", "/api/v1/admin/network-policy", map[string]any{"baseVersion": base, "policy": next}, root.mods()...)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("re-apply = %d %s", rec.Code, rec.Body.String())
	}
	pendingID = int64(decode(t, rec)["pending"].(map[string]any)["id"].(float64))
	rec = e.do("POST", "/api/v1/admin/network-policy/"+itoa(pendingID)+"/confirm", nil, root.mods()...)
	if rec.Code != http.StatusOK || decode(t, rec)["pending"] != nil || int64(decode(t, rec)["version"].(float64)) != pendingID {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
	}
	// A stale editor cannot overwrite the newer policy.
	if rec := e.do("POST", "/api/v1/admin/network-policy", map[string]any{"baseVersion": base, "policy": next}, root.mods()...); rec.Code != http.StatusConflict || errCode(t, rec) != "policy_conflict" {
		t.Fatalf("stale apply = %d %s", rec.Code, rec.Body.String())
	}
	// Undo proposes the earlier policy as a new pending revision.
	rec = e.do("POST", "/api/v1/admin/network-policy/undo", map[string]any{"baseVersion": pendingID}, root.mods()...)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("undo = %d %s", rec.Code, rec.Body.String())
	}
	undo := decode(t, rec)["pending"].(map[string]any)
	if undo["kind"] != "undo" || len(undo["policy"].(map[string]any)["rules"].([]any)) != 0 {
		t.Fatalf("undo pending = %#v", undo)
	}
	undoID := int64(undo["id"].(float64))
	if rec := e.do("POST", "/api/v1/admin/network-policy/"+itoa(undoID)+"/cancel", nil, root.mods()...); rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d %s", rec.Code, rec.Body.String())
	}
	eff, _ = store.Effective(t.Context())
	if len(eff.Rules) != 2 {
		t.Fatalf("cancel did not restore the confirmed policy: %+v", eff)
	}
	hist := e.do("GET", "/api/v1/admin/network-policy/revisions", nil, root.mods()...)
	for _, want := range []string{`"state":"canceled"`, `"state":"rolled_back"`, `"kind":"migrated"`, `"kind":"undo"`} {
		if !strings.Contains(hist.Body.String(), want) {
			t.Errorf("history missing %s: %s", want, hist.Body.String())
		}
	}
	audit := e.do("GET", "/api/v1/admin/security/audit", nil, root.mods()...)
	for _, want := range []string{"network_policy_applied", "network_policy_confirmed", "network_policy_undo_applied", "network_policy_canceled"} {
		if !strings.Contains(audit.Body.String(), want) {
			t.Errorf("audit missing %s", want)
		}
	}
}

func TestNetworkPolicyConfirmMustPassTheNewPolicy(t *testing.T) {
	e, _ := newPolicyEnv(t)
	root := e.login(e.root)
	base := int64(decode(t, e.do("GET", "/api/v1/admin/network-policy", nil, root.mods()...))["version"].(float64))
	deny := policyBody(true, "block", []string{"SA"}, nil)
	rec := e.do("POST", "/api/v1/admin/network-policy", map[string]any{"baseVersion": base, "policy": deny, "acceptLockoutRisk": true}, root.mods()...)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	id := int64(decode(t, rec)["pending"].(map[string]any)["id"].(float64))
	if rec := e.do("POST", "/api/v1/admin/network-policy/"+itoa(id)+"/confirm", nil, root.mods()...); rec.Code != http.StatusForbidden {
		t.Fatalf("confirm from a denied address = %d %s", rec.Code, rec.Body.String())
	}
}

func TestNetworkPolicyValidation(t *testing.T) {
	e, _ := newPolicyEnv(t)
	root := e.login(e.root)
	for name, p := range map[string]map[string]any{
		"mode":          policyBody(true, "permit", []string{"SA"}, nil),
		"country":       policyBody(true, "allow", []string{"ZZ"}, nil),
		"unknown":       {"geoEnabled": true, "mode": "allow", "countries": []string{"SA"}, "unknownCountry": "maybe"},
		"missing geo":   {"mode": "allow", "countries": []string{"SA"}, "unknownCountry": "deny"},
		"cidr":          policyBody(true, "allow", []string{"SA"}, map[string]any{"rules": []map[string]any{{"action": "block", "cidr": "300.1.1.1"}}}),
		"slash zero":    policyBody(true, "allow", []string{"SA"}, map[string]any{"rules": []map[string]any{{"action": "trust", "cidr": "0.0.0.0/0"}}}),
		"action":        policyBody(true, "allow", []string{"SA"}, map[string]any{"rules": []map[string]any{{"action": "allow", "cidr": "10.0.0.0/8"}}}),
		"end<start":     policyBody(true, "allow", []string{"SA"}, map[string]any{"allowances": []map[string]any{{"country": "US", "start": "2026-11-18T10:00", "end": "2026-11-18T09:00", "reason": "x"}}}),
		"no reason":     policyBody(true, "allow", []string{"SA"}, map[string]any{"allowances": []map[string]any{{"country": "US", "start": "2026-11-18T10:00", "end": "2026-11-19T09:00", "reason": ""}}}),
		"tz":            policyBody(true, "allow", []string{"SA"}, map[string]any{"timeZone": "Local"}),
		"control chars": policyBody(true, "allow", []string{"SA"}, map[string]any{"rules": []map[string]any{{"action": "block", "cidr": "10.0.0.1", "description": "a\nb"}}}),
	} {
		rec := e.do("POST", "/api/v1/admin/network-policy/preview", map[string]any{"policy": p}, root.mods()...)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: preview = %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do("POST", "/api/v1/admin/network-policy/preview", map[string]any{"policy": policyBody(true, "allow", []string{"SA"}, nil), "testAddress": "example.com"}, root.mods()...); rec.Code != http.StatusBadRequest {
		t.Errorf("bad test address = %d", rec.Code)
	}
}

func TestNetworkPolicyPreviewWarningsAreAList(t *testing.T) {
	e, _ := newPolicyEnv(t)
	root := e.login(e.root)
	rec := e.do("POST", "/api/v1/admin/network-policy/preview", map[string]any{"policy": policyBody(true, "allow", []string{"SA"}, nil)}, root.mods()...)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"warnings":[]`) {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body.String())
	}
}
