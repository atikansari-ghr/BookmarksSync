package network_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/network"
)

func TestCheckExpiriesReportsEachEndOnceAcrossRestarts(t *testing.T) {
	ctx := context.Background()
	_, c, newStore := openStore(t, network.DefaultPolicy())
	s := newStore()
	var got []network.Expiry
	report := func(e network.Expiry) error { got = append(got, e); return nil }

	// The first check only records a baseline.
	if err := s.CheckExpiries(ctx, report); err != nil || len(got) != 0 {
		t.Fatalf("baseline: %v %+v", err, got)
	}
	now := c.Now()
	p := network.DefaultAccessPolicy()
	p.Allowances = []network.CountryAllowance{{Country: "FR", Start: now.Add(-time.Hour), End: now.Add(10 * time.Minute), Reason: "trip"}}
	trustEnd, blockEnd := now.Add(20*time.Minute), now.Add(5*time.Minute)
	p.Rules = []network.NetworkRule{
		{Action: network.RuleTrust, CIDR: "198.51.100.0/24", Description: "office", ExpiresAt: &trustEnd},
		{Action: network.RuleBlock, CIDR: "203.0.113.7/32", Description: "abuse", ExpiresAt: &blockEnd},
		{Action: network.RuleTrust, CIDR: "192.0.2.0/24", Description: "permanent"},
	}
	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.Apply(ctx, 0, st.Confirmed.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	// Unconfirmed changes are not reported.
	c.Add(6 * time.Minute)
	if err := s.CheckExpiries(ctx, report); err != nil || len(got) != 0 {
		t.Fatalf("pending reported: %v %+v", err, got)
	}
	// The pending change rolled back; apply it again and confirm. The block that
	// ended while it was pending is behind the cursor and stays silent.
	c.Add(2 * time.Minute)
	if _, err := s.ExpirePending(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ = s.State(ctx)
	rev, err = s.Apply(ctx, 0, st.Confirmed.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Confirm(ctx, 0, rev.ID); err != nil {
		t.Fatal(err)
	}

	// A failing report is retried on the next check, by a restarted store.
	c.Add(3 * time.Minute) // allowance ended at +10
	fail := errors.New("down")
	if err := s.CheckExpiries(ctx, func(network.Expiry) error { return fail }); !errors.Is(err, fail) {
		t.Fatalf("err = %v", err)
	}
	restarted := newStore()
	if err := restarted.CheckExpiries(ctx, report); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Kind != network.ExpiryAllowance || got[0].Country != "FR" {
		t.Fatalf("after allowance end: %+v", got)
	}
	if err := restarted.CheckExpiries(ctx, report); err != nil || len(got) != 1 {
		t.Fatalf("repeated: %v %+v", err, got)
	}
	c.Add(10 * time.Minute) // trusted rule ended at +20
	if err := restarted.CheckExpiries(ctx, report); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Kind != network.ExpiryTrustedRule || got[1].CIDR != "198.51.100.0/24" {
		t.Fatalf("after rule end: %+v", got)
	}
}
