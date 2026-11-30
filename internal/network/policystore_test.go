package network_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/network"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func openStore(t *testing.T, legacy network.Policy) (*database.DB, *clock, func() *network.PolicyStore) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	return db, c, func() *network.PolicyStore {
		return network.NewPolicyStore(db.SQL(), func(context.Context) (network.Policy, error) { return legacy, nil }, network.WithPolicyClock(c.Now))
	}
}

func TestPolicyStoreSeedsFromEarlierSettings(t *testing.T) {
	_, _, newStore := openStore(t, network.Policy{Mode: "block", Countries: []string{"US"}})
	p, err := newStore().Effective(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != "block" || strings.Join(p.Countries, ",") != "US" || !p.GeoEnabled || p.UnknownCountry != "deny" || len(p.Rules) != 0 {
		t.Fatalf("seeded policy = %+v", p)
	}
}

func TestPolicyStoreRollbackSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	db, c, newStore := openStore(t, network.DefaultPolicy())
	s := newStore()
	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next := network.DefaultAccessPolicy()
	next.Countries = []string{"GB"}
	rev, err := s.Apply(ctx, 0, st.Confirmed.ID, next)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Effective(ctx); strings.Join(p.Countries, ",") != "GB" {
		t.Fatalf("pending not enforced: %+v", p)
	}
	// "Crash": a fresh store on the same database after the deadline sees the old policy
	// before any sweeper ran.
	c.Add(2 * time.Minute)
	restarted := newStore()
	if p, _ := restarted.Effective(ctx); strings.Join(p.Countries, ",") != "IN,SA" {
		t.Fatalf("expired pending still enforced after restart: %+v", p)
	}
	expired, err := restarted.ExpirePending(ctx)
	if err != nil || len(expired) != 1 || expired[0].ID != rev.ID {
		t.Fatalf("expired = %+v %v", expired, err)
	}
	var state string
	if err := db.SQL().QueryRow(`SELECT state FROM network_policy_revisions WHERE id=?`, rev.ID).Scan(&state); err != nil || state != "rolled_back" {
		t.Fatalf("state = %q %v", state, err)
	}
	if _, err := restarted.Confirm(ctx, 0, rev.ID); !errors.Is(err, network.ErrNotPending) {
		t.Fatalf("confirm after rollback = %v", err)
	}
}

func TestPolicyStoreConcurrentApplyAllowsOne(t *testing.T) {
	ctx := context.Background()
	_, _, newStore := openStore(t, network.DefaultPolicy())
	a, b := newStore(), newStore()
	st, err := a.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := a
			if i%2 == 1 {
				s = b
			}
			p := network.DefaultAccessPolicy()
			p.Countries = []string{"GB"}
			_, errs[i] = s.Apply(ctx, 0, st.Confirmed.ID, p)
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, network.ErrPolicyPending), errors.Is(err, network.ErrPolicyConflict), strings.Contains(err.Error(), "locked"), strings.Contains(err.Error(), "busy"):
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d applies succeeded, want exactly 1 (%v)", ok, errs)
	}
}

func TestPolicyStoreResetCancelsPendingAndUndoNeedsHistory(t *testing.T) {
	ctx := context.Background()
	_, _, newStore := openStore(t, network.Policy{Mode: "block", Countries: []string{}})
	s := newStore()
	st, _ := s.State(ctx)
	if _, err := s.Undo(ctx, 0, st.Confirmed.ID); !errors.Is(err, network.ErrNothingToUndo) {
		t.Fatalf("undo of seeded revision = %v", err)
	}
	p := network.DefaultAccessPolicy()
	p.TimeZone = "Europe/London"
	p.Rules = []network.NetworkRule{{Action: network.RuleBlock, CIDR: "192.0.2.0/24"}}
	rev, err := s.Apply(ctx, 0, st.Confirmed.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Confirm(ctx, 0, rev.ID); err != nil {
		t.Fatal(err)
	}
	p.Countries = []string{"US"}
	if _, err := s.Apply(ctx, 0, rev.ID, p); err != nil {
		t.Fatal(err)
	}
	reset, err := s.Reset(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = s.State(ctx)
	if st.Pending != nil || st.Confirmed.ID != reset.ID || len(st.Confirmed.Policy.Rules) != 0 || strings.Join(st.Confirmed.Policy.Countries, ",") != "IN,SA" || st.Confirmed.Policy.TimeZone != "Europe/London" {
		t.Fatalf("after reset = %+v pending=%v", st.Confirmed, st.Pending)
	}
	hist, err := s.History(ctx, 10)
	if err != nil || len(hist) != 4 || hist[0].Kind != "reset" || hist[1].State != "canceled" {
		t.Fatalf("history = %+v %v", hist, err)
	}
}
