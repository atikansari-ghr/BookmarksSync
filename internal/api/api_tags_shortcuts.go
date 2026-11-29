package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

// serveTags lists tags (GET /api/v1/tags) and runs tag manager actions
// (POST /api/v1/tags/{rename,merge,delete,assign}). Every action works in the selected
// scope (the private collection, or ?share= for a shared subtree) and accepts
// "preview": true to report the affected count without writing.
func (a *API) serveTags(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p != "/api/v1/tags" && !strings.HasPrefix(p, "/api/v1/tags/") {
		return false
	}
	write := r.Method != http.MethodGet
	sc, err := a.scope(r, write)
	if err != nil {
		writeDomainError(w, err)
		return true
	}
	if p == "/api/v1/tags" {
		if r.Method != http.MethodGet {
			return false
		}
		page, e1 := queryInt(r, "page", 0)
		limit, e2 := queryInt(r, "limit", 0)
		if e1 != nil || e2 != nil || page < 0 || page > 1_000_000 || limit < 0 {
			server.WriteError(w, 400, "invalid_request", "invalid pagination")
			return true
		}
		effective := min(limit, bookmarks.MaxPageLimit)
		res, err := a.bm.SearchTags(r.Context(), sc, bookmarks.TagQuery{Search: r.URL.Query().Get("q"), Page: int(page), Limit: int(effective)})
		if err != nil {
			writeDomainError(w, err)
			return true
		}
		out := make([]map[string]any, 0, len(res.Tags))
		for _, t := range res.Tags {
			out = append(out, map[string]any{"name": t.Name, "count": t.Count})
		}
		writeJSON(w, 200, map[string]any{"tags": out, "total": res.Total, "page": page, "limit": effective, "hasMore": res.HasMore})
		return true
	}
	if r.Method != http.MethodPost {
		return false
	}
	var res bookmarks.TagChangeResult
	switch strings.TrimPrefix(p, "/api/v1/tags/") {
	case "rename":
		var in struct {
			From    string `json:"from"`
			To      string `json:"to"`
			Preview bool   `json:"preview"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		res, err = a.bm.RenameTag(r.Context(), sc, in.From, in.To, in.Preview)
	case "merge":
		var in struct {
			Sources []string `json:"sources"`
			Target  string   `json:"target"`
			Preview bool     `json:"preview"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		res, err = a.bm.MergeTags(r.Context(), sc, in.Sources, in.Target, in.Preview)
	case "delete":
		var in struct {
			Tags    []string `json:"tags"`
			Preview bool     `json:"preview"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		res, err = a.bm.DeleteTags(r.Context(), sc, in.Tags, in.Preview)
	case "assign":
		var in struct {
			BookmarkIDs []int64  `json:"bookmarkIds"`
			Add         []string `json:"add"`
			Remove      []string `json:"remove"`
			Preview     bool     `json:"preview"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		res, err = a.bm.AssignTags(r.Context(), sc, in.BookmarkIDs, in.Add, in.Remove, in.Preview)
	default:
		return false
	}
	if err != nil {
		writeDomainError(w, err)
		return true
	}
	scope := "private"
	if sc.RootFolderID != 0 {
		scope = "share"
	}
	writeJSON(w, 200, map[string]any{"affected": res.Affected, "preview": res.Preview, "scope": scope})
	return true
}

func shortcutJSON(s bookmarks.Shortcut) map[string]any {
	m := map[string]any{
		"id": s.ID, "alias": s.Alias, "name": s.Name, "kind": s.Kind, "available": s.Available,
		"bookmarkId": nil, "template": nil, "url": nil, "bookmarkTitle": nil,
		"createdAt": s.CreatedAt.UTC().Format(time.RFC3339Nano), "updatedAt": s.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	if s.Kind == bookmarks.ShortcutBookmark && s.BookmarkID != 0 {
		m["bookmarkId"] = s.BookmarkID
	}
	if s.Kind == bookmarks.ShortcutSearch {
		m["template"] = s.Template
	}
	if s.Available && s.URL != "" {
		m["url"], m["bookmarkTitle"] = s.URL, s.BookmarkTitle
	}
	return m
}

// serveShortcuts manages the caller's personal keyword shortcuts and resolves explicit
// launches. Shortcuts are per user; another user's id is not found. A launch returns
// the destination for the client to open and never fetches it.
func (a *API) serveShortcuts(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p != "/api/v1/shortcuts" && !strings.HasPrefix(p, "/api/v1/shortcuts/") {
		return false
	}
	user := principalFrom(r).user.ID
	ctx := r.Context()
	if p == "/api/v1/shortcuts" {
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query().Get("q")
			list, err := a.bm.ListShortcuts(ctx, user, q)
			if err != nil {
				writeDomainError(w, err)
				return true
			}
			out := make([]map[string]any, 0, len(list))
			for _, s := range list {
				out = append(out, shortcutJSON(s))
			}
			writeJSON(w, 200, map[string]any{"shortcuts": out})
			return true
		case http.MethodPost:
			var in struct {
				Alias      string `json:"alias"`
				Name       string `json:"name"`
				Kind       string `json:"kind"`
				BookmarkID int64  `json:"bookmarkId"`
				Template   string `json:"template"`
			}
			if !decodeJSON(w, r, &in) {
				return true
			}
			s, err := a.bm.CreateShortcut(ctx, user, bookmarks.ShortcutInput{Alias: in.Alias, Name: in.Name, Kind: in.Kind, BookmarkID: in.BookmarkID, Template: in.Template})
			if err != nil {
				writeDomainError(w, err)
				return true
			}
			writeJSON(w, 201, shortcutJSON(s))
			return true
		}
		return false
	}
	if p == "/api/v1/shortcuts/launch" {
		if r.Method != http.MethodPost {
			return false
		}
		var in struct {
			Input string `json:"input"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		l, err := a.bm.LaunchShortcut(ctx, user, in.Input)
		if err != nil {
			writeDomainError(w, err)
			return true
		}
		var u any
		if l.Status == bookmarks.LaunchOK {
			u = l.URL
		}
		writeJSON(w, 200, map[string]any{"status": l.Status, "url": u, "queryIgnored": l.QueryIgnored, "shortcut": shortcutJSON(l.Shortcut)})
		return true
	}
	id, e := requestID(r, "id")
	if e != nil {
		writeDomainError(w, bookmarks.ErrNotFound)
		return true
	}
	switch r.Method {
	case http.MethodGet:
		s, err := a.bm.GetShortcut(ctx, user, id)
		if err != nil {
			writeDomainError(w, err)
		} else {
			writeJSON(w, 200, shortcutJSON(s))
		}
		return true
	case http.MethodPatch:
		var in struct {
			Alias      *string `json:"alias"`
			Name       *string `json:"name"`
			BookmarkID *int64  `json:"bookmarkId"`
			Template   *string `json:"template"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		s, err := a.bm.UpdateShortcut(ctx, user, id, bookmarks.ShortcutUpdate{Alias: in.Alias, Name: in.Name, BookmarkID: in.BookmarkID, Template: in.Template})
		if err != nil {
			writeDomainError(w, err)
		} else {
			writeJSON(w, 200, shortcutJSON(s))
		}
		return true
	case http.MethodDelete:
		if err := a.bm.DeleteShortcut(ctx, user, id); err != nil {
			writeDomainError(w, err)
		} else {
			empty(w)
		}
		return true
	}
	return false
}
