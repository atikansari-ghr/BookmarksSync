package security

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Block is one stored address block.
type Block struct {
	ID        int64      `json:"id"`
	Address   string     `json:"address"`
	Reason    string     `json:"reason"` // failed_logins | manual
	Failures  int        `json:"failures"`
	Note      string     `json:"note,omitempty"`
	CreatedBy int64      `json:"createdBy,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt *time.Time `json:"expiresAt"`
	LiftedAt  *time.Time `json:"liftedAt"`
	LiftedBy  int64      `json:"liftedBy,omitempty"`
	Active    bool       `json:"active"`
}

func (s *Service) insertBlock(ctx context.Context, key, reason string, failures int, note string, actorID int64, now, expires time.Time) (int64, error) {
	var exp, by, n any
	if !expires.IsZero() {
		exp = expires.UnixMilli()
	}
	if actorID > 0 {
		by = actorID
	}
	if note != "" {
		n = note
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO ip_blocks(address,reason,failures,note,created_by,created_at,expires_at) VALUES (?,?,?,?,?,?,?)`,
		key, reason, failures, n, by, now.UnixMilli(), exp)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Reload replaces the in-memory block cache with the active rows in the database. It
// keeps in-memory automatic blocks whose database write has not completed (id 0).
func (s *Service) Reload(ctx context.Context) error {
	now := s.now()
	rows, err := s.db.QueryContext(ctx, `SELECT id,address,expires_at FROM ip_blocks WHERE lifted_at IS NULL AND (expires_at IS NULL OR expires_at > ?)`, now.UnixMilli())
	if err != nil {
		return fmt.Errorf("security: load blocks: %w", err)
	}
	defer rows.Close()
	fresh := map[string]activeBlock{}
	for rows.Next() {
		var id int64
		var key string
		var exp sql.NullInt64
		if err := rows.Scan(&id, &key, &exp); err != nil {
			return err
		}
		b := activeBlock{id: id}
		if exp.Valid {
			b.expires = time.UnixMilli(exp.Int64)
		}
		fresh[key] = longer(fresh[key], b)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	for k, b := range s.blocks {
		if b.id == 0 && !s.blockedLocked(k, now) {
			continue
		}
		if b.id == 0 {
			fresh[k] = longer(fresh[k], b)
		}
	}
	s.blocks = fresh
	s.mu.Unlock()
	return nil
}

// longer returns whichever block lasts longer; the zero activeBlock never wins.
func longer(a, b activeBlock) activeBlock {
	switch {
	case a.id == 0 && a.expires.IsZero():
		return b
	case a.expires.IsZero():
		return a
	case b.expires.IsZero():
		return b
	case b.expires.After(a.expires):
		return b
	}
	return a
}

// ListBlocks returns active blocks, or with history also expired and lifted ones,
// newest first, at most limit (1-500).
func (s *Service) ListBlocks(ctx context.Context, history bool, limit int) ([]Block, error) {
	if limit < 1 || limit > 500 {
		return nil, fmt.Errorf("%w: limit must be 1-500", ErrInvalid)
	}
	now := s.now().UnixMilli()
	q := `SELECT ` + blockColumns + ` FROM ip_blocks`
	args := []any{}
	if !history {
		q += ` WHERE lifted_at IS NULL AND (expires_at IS NULL OR expires_at > ?)`
		args = append(args, now)
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Block{}
	for rows.Next() {
		b, err := scanBlock(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// CreateBlock adds a manual block for address (see ParseAddress). minutes 0 blocks
// until lifted. actorID 0 records a local CLI action.
func (s *Service) CreateBlock(ctx context.Context, actorID int64, address string, minutes int, note string) (Block, error) {
	key, err := ParseAddress(address)
	if err != nil {
		return Block{}, err
	}
	note = strings.TrimSpace(note)
	if minutes < 0 || minutes > 525600 {
		return Block{}, fmt.Errorf("%w: minutes must be 0-525600", ErrInvalid)
	}
	if utf8.RuneCountInString(note) > 200 || strings.ContainsFunc(note, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return Block{}, fmt.Errorf("%w: note must be at most 200 printable characters", ErrInvalid)
	}
	now := s.now()
	var expires time.Time
	if minutes > 0 {
		expires = now.Add(time.Duration(minutes) * time.Minute)
	}
	id, err := s.insertBlock(ctx, key, "manual", 0, note, actorID, now, expires)
	if err != nil {
		return Block{}, err
	}
	if err := s.Reload(ctx); err != nil {
		return Block{}, err
	}
	s.audit(ctx, Event{Event: EventIPBlockCreated, Outcome: OutcomeSuccess, ActorID: actorID, TargetType: "ip_block", TargetID: id})
	return s.getBlock(ctx, id)
}

// Unblock lifts an active block and clears the address's failure counter.
func (s *Service) Unblock(ctx context.Context, actorID, id int64) (Block, error) {
	if id <= 0 {
		return Block{}, ErrNotFound
	}
	now := s.now()
	var by any
	if actorID > 0 {
		by = actorID
	}
	res, err := s.db.ExecContext(ctx, `UPDATE ip_blocks SET lifted_at=?, lifted_by=? WHERE id=? AND lifted_at IS NULL AND (expires_at IS NULL OR expires_at > ?)`,
		now.UnixMilli(), by, id, now.UnixMilli())
	if err != nil {
		return Block{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Block{}, ErrNotFound
	}
	b, err := s.getBlock(ctx, id)
	if err != nil {
		return Block{}, err
	}
	s.mu.Lock()
	delete(s.failures, b.Address)
	s.mu.Unlock()
	if err := s.Reload(ctx); err != nil {
		return Block{}, err
	}
	s.audit(ctx, Event{Event: EventIPUnblocked, Outcome: OutcomeSuccess, ActorID: actorID, TargetType: "ip_block", TargetID: id})
	return b, nil
}

// UnblockAll lifts every active block (local recovery) and reports how many.
func (s *Service) UnblockAll(ctx context.Context, actorID int64) (int, error) {
	blocks, err := s.ListBlocks(ctx, false, 500)
	if err != nil {
		return 0, err
	}
	n := 0
	for len(blocks) > 0 {
		for _, b := range blocks {
			if _, err := s.Unblock(ctx, actorID, b.ID); err != nil && !errors.Is(err, ErrNotFound) {
				return n, err
			}
			n++
		}
		if blocks, err = s.ListBlocks(ctx, false, 500); err != nil {
			return n, err
		}
	}
	return n, nil
}

const blockColumns = `id,address,reason,failures,COALESCE(note,''),COALESCE(created_by,0),created_at,expires_at,lifted_at,COALESCE(lifted_by,0)`

type scanner interface{ Scan(...any) error }

func scanBlock(row scanner, now int64) (Block, error) {
	var b Block
	var created int64
	var exp, lifted sql.NullInt64
	if err := row.Scan(&b.ID, &b.Address, &b.Reason, &b.Failures, &b.Note, &b.CreatedBy, &created, &exp, &lifted, &b.LiftedBy); err != nil {
		return Block{}, err
	}
	b.CreatedAt = time.UnixMilli(created).UTC()
	if exp.Valid {
		t := time.UnixMilli(exp.Int64).UTC()
		b.ExpiresAt = &t
	}
	if lifted.Valid {
		t := time.UnixMilli(lifted.Int64).UTC()
		b.LiftedAt = &t
	}
	b.Active = !lifted.Valid && (!exp.Valid || exp.Int64 > now)
	return b, nil
}

func (s *Service) getBlock(ctx context.Context, id int64) (Block, error) {
	b, err := scanBlock(s.db.QueryRowContext(ctx, `SELECT `+blockColumns+` FROM ip_blocks WHERE id=?`, id), s.now().UnixMilli())
	if errors.Is(err, sql.ErrNoRows) {
		return Block{}, ErrNotFound
	}
	return b, err
}
