package network

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// DefaultConfirmWindow is how long an applied policy stays pending before it is
// rolled back automatically unless an administrator confirms it through the new
// policy.
const DefaultConfirmWindow = 120 * time.Second

var (
	ErrPolicyConflict = errors.New("the access policy was changed by someone else; reload and try again")
	ErrPolicyPending  = errors.New("another access policy change is waiting for confirmation")
	ErrNotPending     = errors.New("that access policy change is no longer waiting for confirmation")
	ErrNothingToUndo  = errors.New("there is no earlier access policy to return to")
)

// Revision is one stored policy version.
type Revision struct {
	ID         int64        `json:"id"`
	State      string       `json:"state"`
	Kind       string       `json:"kind"`
	BaseID     int64        `json:"baseId,omitempty"`
	ActorID    int64        `json:"actorId,omitempty"`
	CreatedAt  time.Time    `json:"createdAt"`
	ConfirmBy  *time.Time   `json:"confirmBy,omitempty"`
	ResolvedAt *time.Time   `json:"resolvedAt,omitempty"`
	ResolvedBy int64        `json:"resolvedBy,omitempty"`
	Policy     AccessPolicy `json:"-"`
}

// PolicyState is the confirmed revision, the pending one (if still inside its
// confirmation window) and the policy the gate enforces right now.
type PolicyState struct {
	Confirmed Revision
	Pending   *Revision
}

// Effective returns the policy the gate enforces.
func (s PolicyState) Effective() Revision {
	if s.Pending != nil {
		return *s.Pending
	}
	return s.Confirmed
}

// PolicyStore keeps versioned access policies in SQLite. Every request reads the
// small revision header so CLI recovery and other processes apply immediately; the
// parsed document is cached by revision id.
type PolicyStore struct {
	db            *sql.DB
	legacy        PolicyLoader
	now           func() time.Time
	confirmWindow time.Duration

	mu        sync.Mutex
	cacheID   int64
	cachePol  AccessPolicy
	seedOnce  sync.Mutex
	hasSeeded bool
}

type PolicyStoreOption func(*PolicyStore)

func WithPolicyClock(now func() time.Time) PolicyStoreOption {
	return func(s *PolicyStore) { s.now = now }
}

func WithConfirmWindow(d time.Duration) PolicyStoreOption {
	return func(s *PolicyStore) { s.confirmWindow = d }
}

// NewPolicyStore opens the store. legacy loads the earlier country mode/list
// settings and is used once to seed the first revision.
func NewPolicyStore(db *sql.DB, legacy PolicyLoader, opts ...PolicyStoreOption) *PolicyStore {
	s := &PolicyStore{db: db, legacy: legacy, now: time.Now, confirmWindow: DefaultConfirmWindow}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *PolicyStore) ConfirmWindow() time.Duration { return s.confirmWindow }

func (s *PolicyStore) seed(ctx context.Context) error {
	s.seedOnce.Lock()
	defer s.seedOnce.Unlock()
	if s.hasSeeded {
		return nil
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM network_policy_revisions WHERE state='confirmed'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		legacy := DefaultPolicy()
		if s.legacy != nil {
			var err error
			if legacy, err = s.legacy(ctx); err != nil {
				return fmt.Errorf("load earlier country policy: %w", err)
			}
		}
		policy, err := AccessPolicyFromLegacy(legacy).Normalize()
		if err != nil {
			return err
		}
		doc, err := json.Marshal(policy)
		if err != nil {
			return err
		}
		now := s.now().UnixMilli()
		if _, err := s.db.ExecContext(ctx, `INSERT INTO network_policy_revisions(policy,state,kind,created_at,resolved_at)
			SELECT ?,'confirmed','migrated',?,? WHERE NOT EXISTS (SELECT 1 FROM network_policy_revisions WHERE state='confirmed')`, string(doc), now, now); err != nil {
			return err
		}
	}
	s.hasSeeded = true
	return nil
}

const revisionColumns = `id,state,kind,COALESCE(base_id,0),COALESCE(actor_id,0),created_at,confirm_by,resolved_at,COALESCE(resolved_by,0)`

type rowScanner interface{ Scan(...any) error }

func scanRevision(row rowScanner, withPolicy bool) (Revision, error) {
	var r Revision
	var created int64
	var confirm, resolved sql.NullInt64
	var doc string
	dest := []any{&r.ID, &r.State, &r.Kind, &r.BaseID, &r.ActorID, &created, &confirm, &resolved, &r.ResolvedBy}
	if withPolicy {
		dest = append(dest, &doc)
	}
	if err := row.Scan(dest...); err != nil {
		return Revision{}, err
	}
	r.CreatedAt = time.UnixMilli(created).UTC()
	if confirm.Valid {
		t := time.UnixMilli(confirm.Int64).UTC()
		r.ConfirmBy = &t
	}
	if resolved.Valid {
		t := time.UnixMilli(resolved.Int64).UTC()
		r.ResolvedAt = &t
	}
	if withPolicy {
		if err := json.Unmarshal([]byte(doc), &r.Policy); err != nil {
			return Revision{}, fmt.Errorf("stored access policy %d is unreadable: %w", r.ID, err)
		}
		p, err := r.Policy.Normalize()
		if err != nil {
			return Revision{}, fmt.Errorf("stored access policy %d is invalid: %w", r.ID, err)
		}
		r.Policy = p
	}
	return r, nil
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *PolicyStore) state(ctx context.Context, q querier) (PolicyState, error) {
	var st PolicyState
	confirmed, err := scanRevision(q.QueryRowContext(ctx, `SELECT `+revisionColumns+`,policy FROM network_policy_revisions
		WHERE state='confirmed' ORDER BY id DESC LIMIT 1`), true)
	if err != nil {
		return PolicyState{}, err
	}
	st.Confirmed = confirmed
	pending, err := scanRevision(q.QueryRowContext(ctx, `SELECT `+revisionColumns+`,policy FROM network_policy_revisions WHERE state='pending'`), true)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return PolicyState{}, err
	default:
		// An expired pending revision is never effective, even before the sweeper
		// records its rollback.
		if pending.ConfirmBy != nil && s.now().Before(*pending.ConfirmBy) && pending.ID > confirmed.ID {
			st.Pending = &pending
		}
	}
	return st, nil
}

// State returns the confirmed and pending revisions, seeding the first revision
// from the earlier settings when needed.
func (s *PolicyStore) State(ctx context.Context) (PolicyState, error) {
	if err := s.seed(ctx); err != nil {
		return PolicyState{}, err
	}
	return s.state(ctx, s.db)
}

// Effective returns the policy to enforce now. It is called for every request.
func (s *PolicyStore) Effective(ctx context.Context) (AccessPolicy, error) {
	if err := s.seed(ctx); err != nil {
		return AccessPolicy{}, err
	}
	var id int64
	var confirmBy sql.NullInt64
	var state string
	err := s.db.QueryRowContext(ctx, `SELECT id,state,confirm_by FROM network_policy_revisions
		WHERE state='pending' OR state='confirmed' ORDER BY (state='pending') DESC, id DESC LIMIT 1`).Scan(&id, &state, &confirmBy)
	if err != nil {
		return AccessPolicy{}, err
	}
	if state == "pending" && (!confirmBy.Valid || !s.now().Before(time.UnixMilli(confirmBy.Int64))) {
		err = s.db.QueryRowContext(ctx, `SELECT id FROM network_policy_revisions WHERE state='confirmed' ORDER BY id DESC LIMIT 1`).Scan(&id)
		if err != nil {
			return AccessPolicy{}, err
		}
	}
	s.mu.Lock()
	if s.cacheID == id {
		p := s.cachePol
		s.mu.Unlock()
		return p, nil
	}
	s.mu.Unlock()
	rev, err := scanRevision(s.db.QueryRowContext(ctx, `SELECT `+revisionColumns+`,policy FROM network_policy_revisions WHERE id=?`, id), true)
	if err != nil {
		return AccessPolicy{}, err
	}
	s.mu.Lock()
	s.cacheID, s.cachePol = rev.ID, rev.Policy
	s.mu.Unlock()
	return rev.Policy, nil
}

func (s *PolicyStore) insertPending(ctx context.Context, tx *sql.Tx, actor, baseVersion int64, policy AccessPolicy, kind string) (Revision, error) {
	st, err := s.state(ctx, tx)
	if err != nil {
		return Revision{}, err
	}
	if st.Confirmed.ID != baseVersion {
		return Revision{}, ErrPolicyConflict
	}
	if err := s.expireLocked(ctx, tx); err != nil {
		return Revision{}, err
	}
	var pending int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM network_policy_revisions WHERE state='pending'`).Scan(&pending); err != nil {
		return Revision{}, err
	}
	if pending > 0 {
		return Revision{}, ErrPolicyPending
	}
	doc, err := json.Marshal(policy)
	if err != nil {
		return Revision{}, err
	}
	now := s.now()
	deadline := now.Add(s.confirmWindow)
	res, err := tx.ExecContext(ctx, `INSERT INTO network_policy_revisions(policy,state,kind,base_id,actor_id,created_at,confirm_by)
		VALUES (?,'pending',?,?,?,?,?)`, string(doc), kind, baseVersion, nullID(actor), now.UnixMilli(), deadline.UnixMilli())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Revision{}, ErrPolicyPending
		}
		return Revision{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Revision{}, err
	}
	created := time.UnixMilli(now.UnixMilli()).UTC()
	confirm := time.UnixMilli(deadline.UnixMilli()).UTC()
	return Revision{ID: id, State: "pending", Kind: kind, BaseID: baseVersion, ActorID: actor, CreatedAt: created, ConfirmBy: &confirm, Policy: policy}, nil
}

// Apply stores policy as a pending revision that is enforced immediately and rolled
// back unless confirmed within the confirmation window. baseVersion must be the
// current confirmed revision so a stale editor cannot overwrite newer changes.
func (s *PolicyStore) Apply(ctx context.Context, actor, baseVersion int64, policy AccessPolicy) (Revision, error) {
	policy, err := policy.Normalize()
	if err != nil {
		return Revision{}, err
	}
	if err := s.seed(ctx); err != nil {
		return Revision{}, err
	}
	return s.inTx(ctx, func(tx *sql.Tx) (Revision, error) {
		return s.insertPending(ctx, tx, actor, baseVersion, policy, "apply")
	})
}

// Undo proposes the policy that was confirmed before the current one, as a new
// pending revision. It never rewrites history and fails if baseVersion is stale.
func (s *PolicyStore) Undo(ctx context.Context, actor, baseVersion int64) (Revision, error) {
	if err := s.seed(ctx); err != nil {
		return Revision{}, err
	}
	return s.inTx(ctx, func(tx *sql.Tx) (Revision, error) {
		st, err := s.state(ctx, tx)
		if err != nil {
			return Revision{}, err
		}
		if st.Confirmed.ID != baseVersion {
			return Revision{}, ErrPolicyConflict
		}
		if st.Confirmed.BaseID == 0 {
			return Revision{}, ErrNothingToUndo
		}
		prev, err := scanRevision(tx.QueryRowContext(ctx, `SELECT `+revisionColumns+`,policy FROM network_policy_revisions WHERE id=?`, st.Confirmed.BaseID), true)
		if err != nil {
			return Revision{}, err
		}
		return s.insertPending(ctx, tx, actor, baseVersion, prev.Policy, "undo")
	})
}

// Confirm makes a pending revision permanent. It must be called while the revision
// is still inside its confirmation window.
func (s *PolicyStore) Confirm(ctx context.Context, actor, id int64) (Revision, error) {
	return s.resolvePending(ctx, actor, id, "confirmed")
}

// Cancel immediately returns to the confirmed policy.
func (s *PolicyStore) Cancel(ctx context.Context, actor, id int64) (Revision, error) {
	return s.resolvePending(ctx, actor, id, "canceled")
}

func (s *PolicyStore) resolvePending(ctx context.Context, actor, id int64, state string) (Revision, error) {
	return s.inTx(ctx, func(tx *sql.Tx) (Revision, error) {
		rev, err := scanRevision(tx.QueryRowContext(ctx, `SELECT `+revisionColumns+`,policy FROM network_policy_revisions WHERE id=? AND state='pending'`, id), true)
		if errors.Is(err, sql.ErrNoRows) {
			return Revision{}, ErrNotPending
		}
		if err != nil {
			return Revision{}, err
		}
		now := s.now()
		if rev.ConfirmBy == nil || !now.Before(*rev.ConfirmBy) {
			if err := s.expireLocked(ctx, tx); err != nil {
				return Revision{}, err
			}
			return Revision{}, ErrNotPending
		}
		if _, err := tx.ExecContext(ctx, `UPDATE network_policy_revisions SET state=?,resolved_at=?,resolved_by=? WHERE id=? AND state='pending'`,
			state, now.UnixMilli(), nullID(actor), id); err != nil {
			return Revision{}, err
		}
		rev.State = state
		t := time.UnixMilli(now.UnixMilli()).UTC()
		rev.ResolvedAt = &t
		rev.ResolvedBy = actor
		return rev, nil
	})
}

// ExpirePending rolls back every pending revision whose deadline passed and returns
// them so the caller can audit each rollback.
func (s *PolicyStore) ExpirePending(ctx context.Context) ([]Revision, error) {
	var expired []Revision
	_, err := s.inTx(ctx, func(tx *sql.Tx) (Revision, error) {
		rows, err := tx.QueryContext(ctx, `SELECT `+revisionColumns+` FROM network_policy_revisions WHERE state='pending' AND confirm_by<=?`, s.now().UnixMilli())
		if err != nil {
			return Revision{}, err
		}
		for rows.Next() {
			r, err := scanRevision(rows, false)
			if err != nil {
				rows.Close()
				return Revision{}, err
			}
			expired = append(expired, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return Revision{}, err
		}
		return Revision{}, s.expireLocked(ctx, tx)
	})
	if err != nil {
		return nil, err
	}
	return expired, nil
}

func (s *PolicyStore) expireLocked(ctx context.Context, tx *sql.Tx) error {
	now := s.now().UnixMilli()
	_, err := tx.ExecContext(ctx, `UPDATE network_policy_revisions SET state='rolled_back',resolved_at=MAX(confirm_by,?) WHERE state='pending' AND confirm_by<=?`, now, now)
	return err
}

// Reset is the local CLI recovery path: it cancels any pending change and confirms
// the default policy immediately, without a confirmation window.
func (s *PolicyStore) Reset(ctx context.Context) (Revision, error) {
	if err := s.seed(ctx); err != nil {
		return Revision{}, err
	}
	policy, err := DefaultAccessPolicy().Normalize()
	if err != nil {
		return Revision{}, err
	}
	return s.inTx(ctx, func(tx *sql.Tx) (Revision, error) {
		st, err := s.state(ctx, tx)
		if err != nil {
			return Revision{}, err
		}
		// Keep the display time zone; it never affects access.
		policy.TimeZone = st.Confirmed.Policy.TimeZone
		now := s.now().UnixMilli()
		if _, err := tx.ExecContext(ctx, `UPDATE network_policy_revisions SET state='canceled',resolved_at=? WHERE state='pending'`, now); err != nil {
			return Revision{}, err
		}
		doc, err := json.Marshal(policy)
		if err != nil {
			return Revision{}, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO network_policy_revisions(policy,state,kind,base_id,created_at,resolved_at) VALUES (?,'confirmed','reset',?,?,?)`,
			string(doc), st.Confirmed.ID, now, now)
		if err != nil {
			return Revision{}, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return Revision{}, err
		}
		t := time.UnixMilli(now).UTC()
		return Revision{ID: id, State: "confirmed", Kind: "reset", BaseID: st.Confirmed.ID, CreatedAt: t, ResolvedAt: &t, Policy: policy}, nil
	})
}

// History lists the newest revisions, without their policy documents.
func (s *PolicyStore) History(ctx context.Context, limit int) ([]Revision, error) {
	if limit < 1 || limit > 200 {
		limit = 50
	}
	if err := s.seed(ctx); err != nil {
		return nil, err
	}
	if _, err := s.ExpirePending(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+revisionColumns+` FROM network_policy_revisions ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Revision{}
	for rows.Next() {
		r, err := scanRevision(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PolicyStore) inTx(ctx context.Context, fn func(*sql.Tx) (Revision, error)) (Revision, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Revision{}, err
	}
	defer tx.Rollback()
	r, err := fn(tx)
	if err != nil {
		return Revision{}, err
	}
	if err := tx.Commit(); err != nil {
		return Revision{}, err
	}
	return r, nil
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

// RunExpiry rolls back unconfirmed revisions as their deadlines pass, calling
// onRollback for each so it can be audited. Enforcement never waits for this loop:
// an expired revision stops being effective at its deadline regardless.
func (s *PolicyStore) RunExpiry(ctx context.Context, interval time.Duration, onRollback func(Revision)) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		expired, err := s.ExpirePending(ctx)
		if err == nil && onRollback != nil {
			for _, r := range expired {
				onRollback(r)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
