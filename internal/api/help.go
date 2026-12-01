package api

import (
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/atikansari-ghr/BookmarksSync/docs/guides"
	"github.com/atikansari-ghr/BookmarksSync/internal/help"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

var (
	helpOnce sync.Once
	helpLib  *help.Library
	helpErr  error
)

// helpLibrary loads the embedded guides once.
func helpLibrary() (*help.Library, error) {
	helpOnce.Do(func() { helpLib, helpErr = help.Load(guides.FS) })
	return helpLib, helpErr
}

type helpRef struct {
	Audience string `json:"audience"`
	Slug     string `json:"slug"`
	Title    string `json:"title"`
}

// helpReaderIsAdmin decides from the stored account (not the session snapshot) whether
// administrator guides may be listed or searched for this reader.
func (a *API) helpReaderIsAdmin(r *http.Request) bool {
	p := principalFrom(r)
	u, err := a.ids.GetUserByID(r.Context(), p.user.ID)
	return err == nil && u.Active && u.IsAdmin
}

// serveHelp answers the Help & Guides routes. Administrator articles and images are
// on routes marked Admin (checked by authorize); the index and search include
// administrator content only for an active administrator.
func (a *API) serveHelp(w http.ResponseWriter, r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/help")
	if !ok || r.Method != http.MethodGet {
		return false
	}
	lib, err := helpLibrary()
	if err != nil {
		a.log.Error("help guides unavailable", "err", err)
		server.WriteError(w, http.StatusServiceUnavailable, "help_unavailable", "the guides are unavailable")
		return true
	}
	switch {
	case rest == "":
		admin := a.helpReaderIsAdmin(r)
		writeJSON(w, http.StatusOK, map[string]any{"articles": lib.Index(admin), "admin": admin})
	case rest == "/search":
		q := r.URL.Query().Get("q")
		if !utf8.ValidString(q) || len(q) > help.MaxQuery {
			server.WriteError(w, http.StatusBadRequest, "invalid_query", "search text is too long")
			return true
		}
		results := lib.Search(q, a.helpReaderIsAdmin(r))
		if results == nil {
			results = []help.Result{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": results})
	default:
		aud, kind, name := splitHelpPath(rest)
		if aud == "" {
			return false
		}
		// The router already refused administrator paths to everyone else; this keeps
		// the rule if a route is ever registered without Admin.
		if aud == help.Admin && !a.helpReaderIsAdmin(r) {
			server.WriteError(w, http.StatusForbidden, "admin_required", "administrator access required")
			return true
		}
		switch kind {
		case "articles":
			art, ok := lib.Article(aud, name)
			if !ok {
				server.WriteError(w, http.StatusNotFound, "not_found", "guide not found")
				return true
			}
			admin := aud == help.Admin || a.helpReaderIsAdmin(r)
			related := []helpRef{}
			for _, id := range art.Related {
				ra, rs, _ := strings.Cut(id, "/")
				if ra == help.Admin && !admin {
					continue
				}
				if x, ok := lib.Article(ra, rs); ok {
					related = append(related, helpRef{Audience: x.Audience, Slug: x.Slug, Title: x.Title})
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"article": art, "body": art.Body, "related": related})
		case "images":
			data, ok := lib.Image(aud, name)
			if !ok {
				server.WriteError(w, http.StatusNotFound, "not_found", "image not found")
				return true
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			return false
		}
	}
	return true
}

// splitHelpPath parses "/{audience}/{articles|images}/{name}".
func splitHelpPath(rest string) (aud, kind, name string) {
	parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(parts) != 3 || (parts[0] != help.User && parts[0] != help.Admin) || parts[2] == "" {
		return "", "", ""
	}
	return parts[0], parts[1], parts[2]
}
