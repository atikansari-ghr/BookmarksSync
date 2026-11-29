package bookmarks

// Tag manager: search/paginate tags with visible counts, and rename, merge, delete and
// bulk assign/remove within one scope.
//
// Tags are stored per bookmark record (bookmark_tags), not as owner-global tag records,
// so every operation here changes assignments on the bookmarks visible in the scope and
// nothing else. In a share scope a record that is also placed outside the shared subtree
// keeps the change everywhere, exactly like a tag edit through UpdateBookmark. Hidden
// records are never read, counted or changed.
//
// Name rules are the existing ones (validTags): 1..MaxTagBytes bytes of valid UTF-8,
// compared byte-for-byte. There is no trimming, case folding or Unicode normalization,
// so "Work", "work" and "work " are three different tags and renaming "Work" to "work"
// is a real rename. A rename onto a name that already exists in the scope is refused
// with ErrConflict (use merge). Renaming a tag to itself, or naming a tag no visible
// bookmark carries, is a successful no-op that affects 0 bookmarks.
//
// Mutations are collection writes: they need a writable scope, honor Floccus locks and
// revalidate the actor and share grant inside the transaction, all or nothing. A preview
// runs the same selection read-only and reports the affected count without writing. Like
// bookmark tag edits, tag changes do not alter updated_at or Floccus folder hashes.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// MaxTagBulk is the most bookmarks one bulk tag assignment accepts.
const MaxTagBulk = 1000

// TagQuery selects tags for the tag manager. Search is a case-insensitive (ASCII)
// substring filter on the name; Limit 0 returns every match.
type TagQuery struct {
	Search string
	Page   int
	Limit  int
}

// TagPage is one page of tags with the total number of matches.
type TagPage struct {
	Tags    []TagCount
	Total   int
	HasMore bool
}

// TagChangeResult reports how many visible bookmarks an operation changed (or, for a
// preview, would change).
type TagChangeResult struct {
	Affected int
	Preview  bool
}

// SearchTags lists the tags of the bookmarks visible in the scope, filtered and paged.
// Counts are distinct visible bookmarks.
func (s *Service) SearchTags(ctx context.Context, sc Scope, tq TagQuery) (TagPage, error) {
	if len(tq.Search) > MaxSearchTermBytes {
		return TagPage{}, invalid("search is limited to %d bytes", MaxSearchTermBytes)
	}
	if tq.Page < 0 || tq.Limit < 0 {
		return TagPage{}, invalid("invalid pagination")
	}
	if tq.Limit > MaxPageLimit {
		tq.Limit = MaxPageLimit
	}
	all, err := s.ListTags(ctx, sc)
	if err != nil {
		return TagPage{}, err
	}
	matches := all
	if tq.Search != "" {
		needle := strings.ToLower(tq.Search)
		matches = matches[:0:0]
		for _, t := range all {
			if strings.Contains(strings.ToLower(t.Name), needle) {
				matches = append(matches, t)
			}
		}
	}
	page := TagPage{Tags: matches, Total: len(matches)}
	if tq.Limit > 0 {
		start := tq.Page * tq.Limit
		if start > len(matches) {
			start = len(matches)
		}
		end := min(start+tq.Limit, len(matches))
		page.Tags = matches[start:end]
		page.HasMore = end < len(matches)
	}
	if page.Tags == nil {
		page.Tags = []TagCount{}
	}
	return page, nil
}

// RenameTag renames from to to on every visible bookmark carrying from.
func (s *Service) RenameTag(ctx context.Context, sc Scope, from, to string, preview bool) (TagChangeResult, error) {
	if err := validTags(&[]string{from, to}); err != nil {
		return TagChangeResult{}, err
	}
	if from == to {
		return TagChangeResult{Preview: preview}, s.checkTagWritable(ctx, sc)
	}
	return s.tagChange(ctx, sc, preview, func(q queryer) ([]int64, error) {
		clash, err := s.taggedIDs(ctx, q, sc, []string{to})
		if err != nil {
			return nil, err
		}
		if len(clash) > 0 {
			return nil, fmt.Errorf("%w: tag %q already exists; merge instead", ErrConflict, to)
		}
		return s.taggedIDs(ctx, q, sc, []string{from})
	}, func(tx *sql.Tx, ids []int64) error {
		return replaceTags(ctx, tx, ids, []string{from}, to)
	})
}

// MergeTags replaces every source tag with target on the visible bookmarks carrying any
// source. target may be new, already exist, or be one of the sources.
func (s *Service) MergeTags(ctx context.Context, sc Scope, sources []string, target string, preview bool) (TagChangeResult, error) {
	if len(sources) == 0 {
		return TagChangeResult{}, invalid("at least one source tag is required")
	}
	srcs := dedupe(sources)
	if err := validTags(&srcs); err != nil {
		return TagChangeResult{}, err
	}
	if err := validTags(&[]string{target}); err != nil {
		return TagChangeResult{}, err
	}
	others := srcs[:0:0]
	for _, t := range srcs {
		if t != target {
			others = append(others, t)
		}
	}
	if len(others) == 0 {
		return TagChangeResult{Preview: preview}, s.checkTagWritable(ctx, sc)
	}
	return s.tagChange(ctx, sc, preview, func(q queryer) ([]int64, error) {
		return s.taggedIDs(ctx, q, sc, others)
	}, func(tx *sql.Tx, ids []int64) error {
		return replaceTags(ctx, tx, ids, others, target)
	})
}

// DeleteTags removes the tags from every visible bookmark. Bookmarks are never deleted.
func (s *Service) DeleteTags(ctx context.Context, sc Scope, tags []string, preview bool) (TagChangeResult, error) {
	if len(tags) == 0 {
		return TagChangeResult{}, invalid("at least one tag is required")
	}
	list := dedupe(tags)
	if err := validTags(&list); err != nil {
		return TagChangeResult{}, err
	}
	return s.tagChange(ctx, sc, preview, func(q queryer) ([]int64, error) {
		return s.taggedIDs(ctx, q, sc, list)
	}, func(tx *sql.Tx, ids []int64) error {
		return removeTags(ctx, tx, ids, list)
	})
}

// AssignTags adds and removes tags on the listed bookmarks. Every id must be visible in
// the scope, or nothing changes (ErrNotFound): a selection is never partly applied. A
// bookmark that would exceed MaxTags fails the whole operation. Affected counts only the
// bookmarks whose tag set actually changes.
func (s *Service) AssignTags(ctx context.Context, sc Scope, ids []int64, add, remove []string, preview bool) (TagChangeResult, error) {
	if len(ids) < 1 || len(ids) > MaxTagBulk {
		return TagChangeResult{}, invalid("bookmarkIds must hold 1 to %d ids", MaxTagBulk)
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id < 1 || seen[id] {
			return TagChangeResult{}, invalid("bookmarkIds must be unique positive ids")
		}
		seen[id] = true
	}
	add, remove = dedupe(add), dedupe(remove)
	if len(add) == 0 && len(remove) == 0 {
		return TagChangeResult{}, invalid("nothing to add or remove")
	}
	if err := validTags(&add); err != nil {
		return TagChangeResult{}, err
	}
	if err := validTags(&remove); err != nil {
		return TagChangeResult{}, err
	}
	removing := map[string]bool{}
	for _, t := range remove {
		removing[t] = true
	}
	for _, t := range add {
		if removing[t] {
			return TagChangeResult{}, invalid("tag %q is both added and removed", t)
		}
	}
	var changed []int64
	sel := func(q queryer) ([]int64, error) {
		changed = changed[:0]
		for _, id := range ids {
			b, err := s.getVisible(ctx, q, sc, id)
			if err != nil {
				return nil, err
			}
			have := map[string]bool{}
			for _, t := range b.Tags {
				have[t] = true
			}
			diff := false
			for _, t := range remove {
				if have[t] {
					delete(have, t)
					diff = true
				}
			}
			for _, t := range add {
				if !have[t] {
					have[t] = true
					diff = true
				}
			}
			if len(have) > MaxTags {
				return nil, invalid("bookmark %d would have more than %d tags", id, MaxTags)
			}
			if diff {
				changed = append(changed, id)
			}
		}
		return changed, nil
	}
	return s.tagChange(ctx, sc, preview, sel, func(tx *sql.Tx, ids []int64) error {
		if err := removeTags(ctx, tx, ids, remove); err != nil {
			return err
		}
		for _, id := range ids {
			for _, t := range add {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO bookmark_tags(bookmark_id, tag) VALUES (?, ?)`, id, t); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// tagChange runs sel to find the affected bookmarks and, unless previewing, apply to
// change them, in one write transaction.
func (s *Service) tagChange(ctx context.Context, sc Scope, preview bool, sel func(queryer) ([]int64, error), apply func(*sql.Tx, []int64) error) (TagChangeResult, error) {
	if preview {
		if err := s.checkTagWritable(ctx, sc); err != nil {
			return TagChangeResult{}, err
		}
		var n int
		err := s.read(ctx, func(q queryer) error {
			ids, err := sel(q)
			n = len(ids)
			return err
		})
		return TagChangeResult{Affected: n, Preview: true}, err
	}
	var n int
	err := s.write(ctx, sc, func(tx *sql.Tx) error {
		ids, err := sel(tx)
		if err != nil {
			return err
		}
		n = len(ids)
		if n == 0 {
			return nil
		}
		return apply(tx, ids)
	})
	if err != nil {
		return TagChangeResult{}, err
	}
	return TagChangeResult{Affected: n}, nil
}

// checkTagWritable refuses previews and no-ops for scopes that could not write, so a
// viewer never sees a successful preview of a change it cannot make.
func (s *Service) checkTagWritable(ctx context.Context, sc Scope) error {
	if !sc.Writable {
		return fmt.Errorf("%w: read-only scope", ErrForbidden)
	}
	return s.read(ctx, func(q queryer) error { return s.revalidate(ctx, q, sc, true) })
}

// taggedIDs returns the visible live bookmarks carrying any of the tags, by id.
func (s *Service) taggedIDs(ctx context.Context, q queryer, sc Scope, tags []string) ([]int64, error) {
	list, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	cte, cond, args := scopeFilter(sc)
	qargs := []any{}
	if cte != "" {
		qargs = append(qargs, args[0])
		args = args[1:]
	}
	qargs = append(qargs, sc.OwnerID)
	qargs = append(qargs, args...)
	qargs = append(qargs, string(list))
	rows, err := q.QueryContext(ctx, cte+`SELECT b.id FROM bookmarks b
		WHERE b.owner_id = ? AND b.deleted_at IS NULL AND EXISTS (
			SELECT 1 FROM placements p JOIN folders f ON f.id = p.folder_id
			WHERE p.bookmark_id = b.id AND p.deleted_at IS NULL AND f.deleted_at IS NULL AND `+cond+`)
		AND EXISTS (SELECT 1 FROM bookmark_tags t WHERE t.bookmark_id = b.id
			AND t.tag IN (SELECT value FROM json_each(?)))
		ORDER BY b.id`, qargs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func replaceTags(ctx context.Context, tx *sql.Tx, ids []int64, from []string, to string) error {
	if err := removeTags(ctx, tx, ids, from); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO bookmark_tags(bookmark_id, tag) VALUES (?, ?)`, id, to); err != nil {
			return err
		}
	}
	return nil
}

func removeTags(ctx context.Context, tx *sql.Tx, ids []int64, tags []string) error {
	if len(tags) == 0 || len(ids) == 0 {
		return nil
	}
	tl, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	il, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM bookmark_tags WHERE bookmark_id IN (SELECT value FROM json_each(?))
		AND tag IN (SELECT value FROM json_each(?))`, string(il), string(tl))
	return err
}

// dedupe returns the distinct values in first-seen order (nil for an empty input).
func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
