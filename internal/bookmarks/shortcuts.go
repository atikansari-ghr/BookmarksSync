package bookmarks

// Personal keyword shortcuts (see migration 0016). A shortcut is private metadata of one
// user, like a favorite: it needs no collection edit right and takes no Floccus lock,
// and it never changes a bookmark, revision or hash.
//
// A bookmark shortcut is bound to an immutable bookmark id and resolves to that record's
// current URL only while the user can still see the record, through their own collection
// or a live incoming share. Access is re-derived on every list, read and launch; an
// unavailable shortcut reports no URL, title or other cached detail.
//
// A search shortcut holds an http(s) URL template with exactly one {query} placeholder in
// the path or query string. The query is URL-encoded as a path segment or query
// component, and the result is returned for the client to open: nothing is fetched,
// evaluated or logged server-side.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

const (
	ShortcutBookmark = "bookmark"
	ShortcutSearch   = "search"

	MaxShortcuts          = 1000 // per user
	MaxShortcutNameBytes  = 256
	MaxShortcutQueryBytes = 1024
	QueryPlaceholder      = "{query}"
)

var aliasRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

// Shortcut is one shortcut as its owner sees it now. URL and BookmarkTitle are set only
// for an available bookmark shortcut.
type Shortcut struct {
	ID            int64
	Alias         string
	Name          string
	Kind          string
	BookmarkID    int64 // 0 for search shortcuts and purged bookmarks
	Template      string
	Available     bool
	URL           string
	BookmarkTitle string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// ShortcutInput creates a shortcut. Name defaults to the alias when empty.
type ShortcutInput struct {
	Alias      string
	Name       string
	Kind       string
	BookmarkID int64
	Template   string
}

// ShortcutUpdate changes the non-nil fields. The kind cannot change; BookmarkID applies
// only to bookmark shortcuts and Template only to search shortcuts.
type ShortcutUpdate struct {
	Alias      *string
	Name       *string
	BookmarkID *int64
	Template   *string
}

// Launch outcomes.
const (
	LaunchOK           = "ok"
	LaunchMissingQuery = "missing_query"
	LaunchUnavailable  = "unavailable"
	// LaunchUnsafe: the bookmark's current URL uses a scheme a launch never opens
	// (javascript:, file:, ...). The URL stays visible on the bookmark itself.
	LaunchUnsafe = "unsafe_url"
)

// launchable reports whether a fixed alias may open u.
func launchable(u string) bool {
	i := strings.IndexByte(u, ':')
	if i <= 0 {
		return false
	}
	switch strings.ToLower(u[:i]) {
	case "http", "https", "ftp", "ftps":
		return true
	}
	return false
}

// ShortcutLaunch is the destination for one explicit launch. URL is empty unless Status
// is LaunchOK. QueryIgnored is set when text followed a fixed (bookmark) alias.
type ShortcutLaunch struct {
	Shortcut     Shortcut
	Status       string
	URL          string
	QueryIgnored bool
}

// ValidateAlias reports whether a is an acceptable alias.
func ValidateAlias(a string) error {
	if !aliasRE.MatchString(a) {
		return invalid("alias must be 1-64 ASCII letters, digits, '-' or '_' starting with a letter")
	}
	return nil
}

func validShortcutName(n string) error {
	if len(n) > MaxShortcutNameBytes || !utf8.ValidString(n) || strings.ContainsRune(n, 0) {
		return invalid("name must be at most %d bytes of valid UTF-8", MaxShortcutNameBytes)
	}
	return nil
}

// ValidateSearchTemplate checks a search URL template: http or https, a host, no
// credentials, no whitespace or control characters, and exactly one {query} placeholder
// placed in the path or query string (never in the scheme, host, port or fragment).
func ValidateSearchTemplate(t string) error {
	_, err := placeholderPart(t)
	return err
}

// placeholderPart validates t and reports whether its placeholder sits in the query
// string (true) or the path (false).
func placeholderPart(t string) (inQuery bool, err error) {
	if len(t) > MaxURLBytes || !utf8.ValidString(t) {
		return false, invalid("template must be at most %d bytes of valid UTF-8", MaxURLBytes)
	}
	for _, r := range t {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false, invalid("template must not contain whitespace or control characters")
		}
	}
	if strings.Count(t, QueryPlaceholder) != 1 {
		return false, invalid("template must contain exactly one %s placeholder", QueryPlaceholder)
	}
	u, err := url.Parse(strings.Replace(t, QueryPlaceholder, "q", 1))
	if err != nil {
		return false, invalid("template is not a valid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false, invalid("template must be an http or https URL")
	}
	if u.Host == "" || u.Opaque != "" {
		return false, invalid("template must include a host")
	}
	if u.User != nil {
		return false, invalid("template must not contain credentials")
	}
	// The authority ends at the first '/', '?' or '#' after "scheme://".
	idx := strings.Index(t, QueryPlaceholder)
	sep := strings.Index(t, "://")
	if sep < 0 {
		return false, invalid("template must include a host")
	}
	rest := t[sep+3:]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 || idx < sep+3+end {
		return false, invalid("the %s placeholder must be in the path or query string", QueryPlaceholder)
	}
	before := t[:idx]
	if strings.Contains(before, "#") {
		return false, invalid("the %s placeholder must be in the path or query string", QueryPlaceholder)
	}
	return strings.Contains(before, "?"), nil
}

// ExpandSearchTemplate fills a valid template with an encoded query.
func ExpandSearchTemplate(t, query string) (string, error) {
	inQuery, err := placeholderPart(t)
	if err != nil {
		return "", err
	}
	enc := url.PathEscape(query)
	if inQuery {
		enc = url.QueryEscape(query)
	}
	return strings.Replace(t, QueryPlaceholder, enc, 1), nil
}

func (s *Service) activeUser(ctx context.Context, q queryer, userID int64) error {
	var active int
	err := q.QueryRowContext(ctx, `SELECT active FROM users WHERE id = ?`, userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || err == nil && active != 1 {
		return identity.ErrUnauthorized
	}
	return err
}

// shortcutTarget returns the bookmark as userID can see it now: in their own collection,
// or through any live incoming share whose subtree holds a live placement of it.
func (s *Service) shortcutTarget(ctx context.Context, q queryer, userID, bookmarkID int64) (Bookmark, bool, error) {
	var owner int64
	err := q.QueryRowContext(ctx, `SELECT owner_id FROM bookmarks WHERE id = ? AND deleted_at IS NULL`, bookmarkID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return Bookmark{}, false, nil
	}
	if err != nil {
		return Bookmark{}, false, err
	}
	scopes := []Scope{}
	if owner == userID {
		scopes = append(scopes, Scope{OwnerID: userID, Actor: userID})
	} else {
		rows, err := q.QueryContext(ctx, `SELECT sh.folder_id FROM shares sh JOIN folders f ON f.id = sh.folder_id
			JOIN users o ON o.id = sh.owner_id
			WHERE sh.owner_id = ? AND sh.recipient_id = ? AND f.deleted_at IS NULL AND o.active = 1 ORDER BY sh.id`, owner, userID)
		if err != nil {
			return Bookmark{}, false, err
		}
		for rows.Next() {
			var folder int64
			if err := rows.Scan(&folder); err != nil {
				rows.Close()
				return Bookmark{}, false, err
			}
			scopes = append(scopes, Scope{OwnerID: owner, RootFolderID: folder, Actor: userID})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return Bookmark{}, false, err
		}
	}
	for _, sc := range scopes {
		b, err := s.getVisible(ctx, q, sc, bookmarkID)
		if err == nil {
			return b, true, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return Bookmark{}, false, err
		}
	}
	return Bookmark{}, false, nil
}

const shortcutCols = `id, alias, name, kind, bookmark_id, template, created_at, updated_at`

func (s *Service) scanShortcut(ctx context.Context, q queryer, userID int64, row interface{ Scan(...any) error }) (Shortcut, error) {
	var sh Shortcut
	var bid sql.NullInt64
	var tmpl sql.NullString
	var created, updated int64
	if err := row.Scan(&sh.ID, &sh.Alias, &sh.Name, &sh.Kind, &bid, &tmpl, &created, &updated); err != nil {
		return Shortcut{}, err
	}
	sh.BookmarkID, sh.Template = bid.Int64, tmpl.String
	sh.CreatedAt, sh.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	return sh, nil
}

// resolveAccess fills Available/URL/BookmarkTitle from current access.
func (s *Service) resolveAccess(ctx context.Context, q queryer, userID int64, sh *Shortcut) error {
	if sh.Kind == ShortcutSearch {
		sh.Available = true
		return nil
	}
	sh.Available, sh.URL, sh.BookmarkTitle = false, "", ""
	if sh.BookmarkID == 0 {
		return nil
	}
	b, ok, err := s.shortcutTarget(ctx, q, userID, sh.BookmarkID)
	if err != nil || !ok {
		return err
	}
	sh.Available, sh.URL, sh.BookmarkTitle = true, b.URL, b.Title
	return nil
}

// ListShortcuts lists the user's shortcuts by alias. search, when set, is a
// case-insensitive (ASCII) substring filter on alias or name.
func (s *Service) ListShortcuts(ctx context.Context, userID int64, search string) ([]Shortcut, error) {
	if len(search) > MaxSearchTermBytes {
		return nil, invalid("search is limited to %d bytes", MaxSearchTermBytes)
	}
	out := []Shortcut{}
	err := s.read(ctx, func(q queryer) error {
		if err := s.activeUser(ctx, q, userID); err != nil {
			return err
		}
		like := "%" + escapeLike(search) + "%"
		rows, err := q.QueryContext(ctx, `SELECT `+shortcutCols+` FROM shortcuts WHERE user_id = ?
			AND (alias LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\') ORDER BY alias, id`, userID, like, like)
		if err != nil {
			return err
		}
		for rows.Next() {
			sh, err := s.scanShortcut(ctx, q, userID, rows)
			if err != nil {
				rows.Close()
				return err
			}
			out = append(out, sh)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range out {
			if err := s.resolveAccess(ctx, q, userID, &out[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func (s *Service) getShortcut(ctx context.Context, q queryer, userID, id int64) (Shortcut, error) {
	sh, err := s.scanShortcut(ctx, q, userID, q.QueryRowContext(ctx, `SELECT `+shortcutCols+` FROM shortcuts WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Shortcut{}, ErrNotFound
	}
	if err != nil {
		return Shortcut{}, err
	}
	return sh, s.resolveAccess(ctx, q, userID, &sh)
}

// GetShortcut returns one of the user's shortcuts; another user's is ErrNotFound.
func (s *Service) GetShortcut(ctx context.Context, userID, id int64) (Shortcut, error) {
	var out Shortcut
	err := s.read(ctx, func(q queryer) error {
		if err := s.activeUser(ctx, q, userID); err != nil {
			return err
		}
		var err error
		out, err = s.getShortcut(ctx, q, userID, id)
		return err
	})
	return out, err
}

func (s *Service) aliasTaken(ctx context.Context, q queryer, userID int64, alias string, except int64) error {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM shortcuts WHERE user_id = ? AND alias = ? AND id <> ?`, userID, alias, except).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: alias %q is already in use", ErrConflict, alias)
}

// CreateShortcut creates a shortcut for userID. A bookmark shortcut needs a bookmark the
// user can see now (else ErrNotFound); an alias already used by this user (any case) is
// ErrConflict.
func (s *Service) CreateShortcut(ctx context.Context, userID int64, in ShortcutInput) (Shortcut, error) {
	if err := ValidateAlias(in.Alias); err != nil {
		return Shortcut{}, err
	}
	if in.Name == "" {
		in.Name = in.Alias
	}
	if err := validShortcutName(in.Name); err != nil {
		return Shortcut{}, err
	}
	var bid, tmpl any
	switch in.Kind {
	case ShortcutBookmark:
		if in.BookmarkID < 1 || in.Template != "" {
			return Shortcut{}, invalid("a bookmark shortcut needs a bookmarkId and no template")
		}
		bid = in.BookmarkID
	case ShortcutSearch:
		if in.BookmarkID != 0 {
			return Shortcut{}, invalid("a search shortcut takes no bookmarkId")
		}
		if err := ValidateSearchTemplate(in.Template); err != nil {
			return Shortcut{}, err
		}
		tmpl = in.Template
	default:
		return Shortcut{}, invalid("kind must be bookmark or search")
	}
	var out Shortcut
	err := s.shortcutTx(ctx, userID, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM shortcuts WHERE user_id = ?`, userID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxShortcuts {
			return invalid("at most %d shortcuts", MaxShortcuts)
		}
		if err := s.aliasTaken(ctx, tx, userID, in.Alias, 0); err != nil {
			return err
		}
		if in.Kind == ShortcutBookmark {
			if _, ok, err := s.shortcutTarget(ctx, tx, userID, in.BookmarkID); err != nil {
				return err
			} else if !ok {
				return ErrNotFound
			}
		}
		now := s.ms()
		res, err := tx.ExecContext(ctx, `INSERT INTO shortcuts(user_id, alias, name, kind, bookmark_id, template, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, userID, in.Alias, in.Name, in.Kind, bid, tmpl, now, now)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		out, err = s.getShortcut(ctx, tx, userID, id)
		return err
	})
	return out, err
}

// UpdateShortcut edits one of the user's shortcuts. Rebinding a bookmark shortcut needs a
// bookmark the user can see now; an unavailable shortcut keeps its binding until the
// user deliberately rebinds or deletes it.
func (s *Service) UpdateShortcut(ctx context.Context, userID, id int64, up ShortcutUpdate) (Shortcut, error) {
	if up.Alias != nil {
		if err := ValidateAlias(*up.Alias); err != nil {
			return Shortcut{}, err
		}
	}
	if up.Name != nil {
		if *up.Name == "" {
			return Shortcut{}, invalid("name must not be empty")
		}
		if err := validShortcutName(*up.Name); err != nil {
			return Shortcut{}, err
		}
	}
	if up.Template != nil {
		if err := ValidateSearchTemplate(*up.Template); err != nil {
			return Shortcut{}, err
		}
	}
	if up.BookmarkID != nil && *up.BookmarkID < 1 {
		return Shortcut{}, invalid("bookmarkId must be a positive id")
	}
	var out Shortcut
	err := s.shortcutTx(ctx, userID, func(tx *sql.Tx) error {
		cur, err := s.getShortcut(ctx, tx, userID, id)
		if err != nil {
			return err
		}
		if up.Template != nil && cur.Kind != ShortcutSearch || up.BookmarkID != nil && cur.Kind != ShortcutBookmark {
			return invalid("the shortcut kind cannot change")
		}
		now := s.ms()
		if up.Alias != nil {
			if err := s.aliasTaken(ctx, tx, userID, *up.Alias, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE shortcuts SET alias = ?, updated_at = ? WHERE id = ?`, *up.Alias, now, id); err != nil {
				return err
			}
		}
		if up.Name != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE shortcuts SET name = ?, updated_at = ? WHERE id = ?`, *up.Name, now, id); err != nil {
				return err
			}
		}
		if up.Template != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE shortcuts SET template = ?, updated_at = ? WHERE id = ?`, *up.Template, now, id); err != nil {
				return err
			}
		}
		if up.BookmarkID != nil {
			if _, ok, err := s.shortcutTarget(ctx, tx, userID, *up.BookmarkID); err != nil {
				return err
			} else if !ok {
				return ErrNotFound
			}
			if _, err := tx.ExecContext(ctx, `UPDATE shortcuts SET bookmark_id = ?, updated_at = ? WHERE id = ?`, *up.BookmarkID, now, id); err != nil {
				return err
			}
		}
		out, err = s.getShortcut(ctx, tx, userID, id)
		return err
	})
	return out, err
}

// DeleteShortcut removes one of the user's shortcuts. The bookmark is untouched.
func (s *Service) DeleteShortcut(ctx context.Context, userID, id int64) error {
	return s.shortcutTx(ctx, userID, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM shortcuts WHERE id = ? AND user_id = ?`, id, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// LaunchShortcut resolves command input "alias [query...]" for an explicit launch. The
// alias is matched case-insensitively; the query is the rest of the input with outer
// whitespace removed. An unknown alias is ErrNotFound.
func (s *Service) LaunchShortcut(ctx context.Context, userID int64, input string) (ShortcutLaunch, error) {
	if len(input) > MaxShortcutQueryBytes+128 || !utf8.ValidString(input) {
		return ShortcutLaunch{}, invalid("input is too long or not valid UTF-8")
	}
	input = strings.TrimSpace(input)
	alias, query := input, ""
	if i := strings.IndexFunc(input, unicode.IsSpace); i >= 0 {
		alias, query = input[:i], strings.TrimSpace(input[i:])
	}
	if len(query) > MaxShortcutQueryBytes {
		return ShortcutLaunch{}, invalid("query longer than %d bytes", MaxShortcutQueryBytes)
	}
	if ValidateAlias(alias) != nil {
		return ShortcutLaunch{}, ErrNotFound
	}
	var out ShortcutLaunch
	err := s.read(ctx, func(q queryer) error {
		if err := s.activeUser(ctx, q, userID); err != nil {
			return err
		}
		var id int64
		err := q.QueryRowContext(ctx, `SELECT id FROM shortcuts WHERE user_id = ? AND alias = ?`, userID, alias).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		sh, err := s.getShortcut(ctx, q, userID, id)
		if err != nil {
			return err
		}
		out.Shortcut = sh
		switch {
		case sh.Kind == ShortcutBookmark && !sh.Available:
			out.Status = LaunchUnavailable
		case sh.Kind == ShortcutBookmark && !launchable(sh.URL):
			out.Status = LaunchUnsafe
		case sh.Kind == ShortcutBookmark:
			out.Status, out.URL, out.QueryIgnored = LaunchOK, sh.URL, query != ""
		case query == "":
			out.Status = LaunchMissingQuery
		default:
			u, err := ExpandSearchTemplate(sh.Template, query)
			if err != nil {
				return err
			}
			out.Status, out.URL = LaunchOK, u
		}
		return nil
	})
	return out, err
}

func (s *Service) shortcutTx(ctx context.Context, userID int64, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.activeUser(ctx, tx, userID); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
