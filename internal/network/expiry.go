package network

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"
)

// Expiry kinds reported by CheckExpiries.
const (
	ExpiryAllowance   = "allowance" // a temporary country allowance reached its end
	ExpiryTrustedRule = "trusted"   // a trusted IP/CIDR rule reached its expiry
	ExpiryBlockedRule = "blocked"   // a blocked IP/CIDR rule reached its expiry
)

// Expiry is one temporary access rule that stopped applying.
type Expiry struct {
	Kind    string
	Country string // allowances
	CIDR    string // rules
	At      time.Time
}

// maxExpiriesPerCheck bounds the work of one check; the rest follow on the next one.
const maxExpiriesPerCheck = 100

// CheckExpiries reports every temporary allowance and expiring rule of the confirmed
// policy whose end passed since the previous check, oldest first, then records the
// new check time. If report fails, the check time is moved only past the expiries
// already reported, so a failed one is reported again on the next check.
//
// The first check after an upgrade only records the current time: rules that ended
// before it are not reported. A pending (unconfirmed) change is ignored until it is
// confirmed, and a rule an administrator removed before its end is never reported.
func (s *PolicyStore) CheckExpiries(ctx context.Context, report func(Expiry) error) error {
	now := s.now().UTC()
	var checked int64
	err := s.db.QueryRowContext(ctx, `SELECT checked_at FROM access_expiry_cursor WHERE id=1`).Scan(&checked)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO access_expiry_cursor(id,checked_at) VALUES (1,?)`, now.UnixMilli())
		return err
	}
	if err != nil {
		return err
	}
	since := time.UnixMilli(checked).UTC()
	if !now.After(since) {
		return nil
	}
	st, err := s.State(ctx)
	if err != nil {
		return err
	}
	due := expiriesBetween(st.Confirmed.Policy, since, now)
	cursor := now
	if len(due) > maxExpiriesPerCheck {
		due = due[:maxExpiriesPerCheck]
		cursor = due[len(due)-1].At
	}
	for _, e := range due {
		if err := report(e); err != nil {
			if mv := e.At.Add(-time.Millisecond); mv.After(since) {
				_, _ = s.db.ExecContext(ctx, `UPDATE access_expiry_cursor SET checked_at=? WHERE id=1 AND checked_at<?`, mv.UnixMilli(), mv.UnixMilli())
			}
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE access_expiry_cursor SET checked_at=? WHERE id=1 AND checked_at<?`, cursor.UnixMilli(), cursor.UnixMilli())
	return err
}

// expiriesBetween returns the allowances and rules ending in (since, until], sorted by
// end time.
func expiriesBetween(p AccessPolicy, since, until time.Time) []Expiry {
	in := func(t time.Time) bool { return t.After(since) && !t.After(until) }
	var out []Expiry
	for _, a := range p.Allowances {
		if in(a.End) {
			out = append(out, Expiry{Kind: ExpiryAllowance, Country: a.Country, At: a.End.UTC()})
		}
	}
	for _, r := range p.Rules {
		if r.ExpiresAt == nil || !in(*r.ExpiresAt) {
			continue
		}
		kind := ExpiryTrustedRule
		if r.Action == RuleBlock {
			kind = ExpiryBlockedRule
		}
		out = append(out, Expiry{Kind: kind, CIDR: r.CIDR, At: r.ExpiresAt.UTC()})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// RunExpiryChecks calls CheckExpiries every interval until ctx ends.
func (s *PolicyStore) RunExpiryChecks(ctx context.Context, interval time.Duration, report func(Expiry) error, onError func(error)) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.CheckExpiries(ctx, report); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
