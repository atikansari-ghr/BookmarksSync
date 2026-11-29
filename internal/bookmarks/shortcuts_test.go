package bookmarks_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

func idPtr(n int64) *int64 { return &n }

func TestShortcutAliasRules(t *testing.T) {
	good := []string{"a", "router", "Wiki_2", "x-y", strings.Repeat("a", 64)}
	bad := []string{"", "1abc", "-x", "_x", "has space", "ünï", "a.b", strings.Repeat("a", 65), "a/b"}
	for _, a := range good {
		if err := bookmarks.ValidateAlias(a); err != nil {
			t.Errorf("alias %q rejected: %v", a, err)
		}
	}
	for _, a := range bad {
		if err := bookmarks.ValidateAlias(a); !errors.Is(err, bookmarks.ErrInvalid) {
			t.Errorf("alias %q accepted", a)
		}
	}
}

func TestSearchTemplateValidationAndEncoding(t *testing.T) {
	good := map[string][2]string{
		"https://en.wikipedia.org/w/index.php?search={query}": {"routing & switching", "https://en.wikipedia.org/w/index.php?search=routing+%26+switching"},
		"https://example.test/search/{query}":                 {"a/b c", "https://example.test/search/a%2Fb%20c"},
		"http://example.test:8080/q?x=1&q={query}&y=2":        {"ünï", "http://example.test:8080/q?x=1&q=%C3%BCn%C3%AF&y=2"},
		"https://example.test/{query}?lang=en":                {"#frag?", "https://example.test/%23frag%3F?lang=en"},
	}
	for tmpl, c := range good {
		got, err := bookmarks.ExpandSearchTemplate(tmpl, c[0])
		if err != nil || got != c[1] {
			t.Errorf("expand %q with %q = %q, %v; want %q", tmpl, c[0], got, err, c[1])
		}
	}
	bad := []string{
		"",
		"https://example.test/search",             // no placeholder
		"https://example.test/{query}/{query}",    // two
		"https://{query}.example.test/",           // host
		"https://example.test:{query}/",           // port
		"{query}://example.test/",                 // scheme
		"https://user:{query}@example.test/x",     // credentials
		"https://user:pw@example.test/?q={query}", // credentials
		"https://example.test/#{query}",           // fragment
		"https://example.test{query}",             // authority
		"javascript:alert({query})",               // scheme
		"data:text/html,{query}",                  // scheme
		"file:///tmp/{query}",                     // scheme
		"ftp://example.test/{query}",              // scheme
		"https:///{query}",                        // no host
		"https://example.test/a b?q={query}",      // whitespace
		"https://example.test/\n?q={query}",       // control
		"//example.test/?q={query}",               // no scheme
		"https://example.test/?q={query}" + strings.Repeat("x", bookmarks.MaxURLBytes), // length
	}
	for _, tmpl := range bad {
		if err := bookmarks.ValidateSearchTemplate(tmpl); !errors.Is(err, bookmarks.ErrInvalid) {
			t.Errorf("template %q accepted", tmpl)
		}
	}
}

func TestShortcutCRUDAndPerUserAliasNamespace(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.user("alice"), e.user("bob")
	asc := e.apiPrivate(alice)
	other := e.otherRoot(asc)
	b := e.bm(asc, "https://router.lan/", "Router", e.folder(asc, other, "Net"))

	fixed, err := e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "router", Kind: bookmarks.ShortcutBookmark, BookmarkID: b.ID})
	noErr(t, err)
	if fixed.Name != "router" || !fixed.Available || fixed.URL != "https://router.lan/" || fixed.BookmarkTitle != "Router" {
		t.Fatalf("fixed = %+v", fixed)
	}
	wiki, err := e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "wiki", Name: "Wikipédia", Kind: bookmarks.ShortcutSearch,
		Template: "https://en.wikipedia.org/w/index.php?search={query}"})
	noErr(t, err)
	if !wiki.Available || wiki.URL != "" {
		t.Fatalf("wiki = %+v", wiki)
	}
	// Aliases are unique case-insensitively per user; another user may reuse one.
	_, err = e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "WIKI", Kind: bookmarks.ShortcutSearch, Template: "https://x.test/?q={query}"})
	is(t, err, bookmarks.ErrConflict)
	bobWiki, err := e.svc.CreateShortcut(ctx, bob.ID, bookmarks.ShortcutInput{Alias: "Wiki", Kind: bookmarks.ShortcutSearch, Template: "https://x.test/?q={query}"})
	noErr(t, err)
	// Bob cannot bind alice's private bookmark, read, edit or delete her shortcuts.
	_, err = e.svc.CreateShortcut(ctx, bob.ID, bookmarks.ShortcutInput{Alias: "steal", Kind: bookmarks.ShortcutBookmark, BookmarkID: b.ID})
	is(t, err, bookmarks.ErrNotFound)
	_, err = e.svc.GetShortcut(ctx, bob.ID, fixed.ID)
	is(t, err, bookmarks.ErrNotFound)
	_, err = e.svc.UpdateShortcut(ctx, bob.ID, fixed.ID, bookmarks.ShortcutUpdate{Name: strPtr("x")})
	is(t, err, bookmarks.ErrNotFound)
	is(t, e.svc.DeleteShortcut(ctx, bob.ID, fixed.ID), bookmarks.ErrNotFound)
	l, err := e.svc.LaunchShortcut(ctx, bob.ID, "wiki go")
	noErr(t, err)
	if l.Shortcut.ID != bobWiki.ID || l.URL != "https://x.test/?q=go" {
		t.Fatalf("bob's wiki launch = %+v", l)
	}

	// Kind/field validation.
	for name, in := range map[string]bookmarks.ShortcutInput{
		"bad kind":          {Alias: "a", Kind: "other"},
		"bookmark no id":    {Alias: "a", Kind: bookmarks.ShortcutBookmark},
		"bookmark template": {Alias: "a", Kind: bookmarks.ShortcutBookmark, BookmarkID: b.ID, Template: "https://x.test/?q={query}"},
		"search with id":    {Alias: "a", Kind: bookmarks.ShortcutSearch, BookmarkID: b.ID, Template: "https://x.test/?q={query}"},
		"bad template":      {Alias: "a", Kind: bookmarks.ShortcutSearch, Template: "javascript:{query}"},
		"bad alias":         {Alias: "9", Kind: bookmarks.ShortcutSearch, Template: "https://x.test/?q={query}"},
		"long name":         {Alias: "a", Name: strings.Repeat("n", bookmarks.MaxShortcutNameBytes+1), Kind: bookmarks.ShortcutSearch, Template: "https://x.test/?q={query}"},
	} {
		if _, err := e.svc.CreateShortcut(ctx, alice.ID, in); !errors.Is(err, bookmarks.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Edit: alias (with collision), name, template; kind cannot change.
	_, err = e.svc.UpdateShortcut(ctx, alice.ID, wiki.ID, bookmarks.ShortcutUpdate{Alias: strPtr("Router")})
	is(t, err, bookmarks.ErrConflict)
	up, err := e.svc.UpdateShortcut(ctx, alice.ID, wiki.ID, bookmarks.ShortcutUpdate{Alias: strPtr("WIKI"), Name: strPtr("Wiki EN"), Template: strPtr("https://en.wikipedia.org/wiki/Special:Search/{query}")})
	noErr(t, err)
	if up.Alias != "WIKI" || up.Name != "Wiki EN" || !strings.HasSuffix(up.Template, "/{query}") {
		t.Fatalf("updated = %+v", up)
	}
	_, err = e.svc.UpdateShortcut(ctx, alice.ID, wiki.ID, bookmarks.ShortcutUpdate{BookmarkID: idPtr(b.ID)})
	is(t, err, bookmarks.ErrInvalid)
	_, err = e.svc.UpdateShortcut(ctx, alice.ID, fixed.ID, bookmarks.ShortcutUpdate{Template: strPtr("https://x.test/?q={query}")})
	is(t, err, bookmarks.ErrInvalid)

	list, err := e.svc.ListShortcuts(ctx, alice.ID, "")
	noErr(t, err)
	if len(list) != 2 || list[0].Alias != "router" || list[1].Alias != "WIKI" {
		t.Fatalf("list = %+v", list)
	}
	list, err = e.svc.ListShortcuts(ctx, alice.ID, "wiki en")
	noErr(t, err)
	if len(list) != 1 || list[0].ID != wiki.ID {
		t.Fatalf("search by name = %+v", list)
	}

	// Deleting a shortcut leaves the bookmark.
	noErr(t, e.svc.DeleteShortcut(ctx, alice.ID, fixed.ID))
	if _, err := e.svc.GetBookmark(ctx, asc, b.ID); err != nil {
		t.Fatalf("bookmark gone after shortcut delete: %v", err)
	}
	is(t, e.svc.DeleteShortcut(ctx, alice.ID, fixed.ID), bookmarks.ErrNotFound)
}

func TestShortcutLaunch(t *testing.T) {
	e := newEnv(t)
	alice := e.user("alice")
	asc := e.apiPrivate(alice)
	other := e.otherRoot(asc)
	f := e.folder(asc, other, "Net")
	b := e.bm(asc, "https://router.lan/", "Router", f)
	js := e.bm(asc, "javascript:alert(1)", "JS", f)
	_, err := e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "router", Kind: bookmarks.ShortcutBookmark, BookmarkID: b.ID})
	noErr(t, err)
	_, err = e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "js", Kind: bookmarks.ShortcutBookmark, BookmarkID: js.ID})
	noErr(t, err)
	_, err = e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "wiki", Kind: bookmarks.ShortcutSearch, Template: "https://en.wikipedia.org/w/index.php?search={query}"})
	noErr(t, err)

	cases := []struct {
		input, status, url string
		ignored            bool
	}{
		{"router", bookmarks.LaunchOK, "https://router.lan/", false},
		{"  ROUTER  ", bookmarks.LaunchOK, "https://router.lan/", false},
		{"router extra words", bookmarks.LaunchOK, "https://router.lan/", true},
		{"wiki networking", bookmarks.LaunchOK, "https://en.wikipedia.org/w/index.php?search=networking", false},
		{"Wiki  open\tshortest  path ", bookmarks.LaunchOK, "https://en.wikipedia.org/w/index.php?search=open%09shortest++path", false},
		{"wiki", bookmarks.LaunchMissingQuery, "", false},
		{"wiki    ", bookmarks.LaunchMissingQuery, "", false},
		{"js", bookmarks.LaunchUnsafe, "", false},
	}
	for _, c := range cases {
		l, err := e.svc.LaunchShortcut(ctx, alice.ID, c.input)
		if err != nil || l.Status != c.status || l.URL != c.url || l.QueryIgnored != c.ignored {
			t.Errorf("launch %q = %+v, %v; want %s %q ignored=%v", c.input, l, err, c.status, c.url, c.ignored)
		}
	}
	for _, unknown := range []string{"", "   ", "nope", "9x", "router/x"} {
		if _, err := e.svc.LaunchShortcut(ctx, alice.ID, unknown); !errors.Is(err, bookmarks.ErrNotFound) {
			t.Errorf("launch %q: %v", unknown, err)
		}
	}
	_, err = e.svc.LaunchShortcut(ctx, alice.ID, "wiki "+strings.Repeat("q", bookmarks.MaxShortcutQueryBytes+1))
	is(t, err, bookmarks.ErrInvalid)

	// A fixed alias follows URL edits of its bookmark.
	_, err = e.svc.UpdateBookmark(ctx, asc, b.ID, bookmarks.BookmarkUpdate{URL: strPtr("https://router2.lan/")})
	noErr(t, err)
	l, err := e.svc.LaunchShortcut(ctx, alice.ID, "router")
	noErr(t, err)
	if l.URL != "https://router2.lan/" {
		t.Fatalf("after URL edit: %+v", l)
	}
	// Suspended users cannot launch or list.
	noErr(t, e.ids.SetActive(ctx, "alice", false))
	_, err = e.svc.LaunchShortcut(ctx, alice.ID, "router")
	is(t, err, identity.ErrUnauthorized)
	_, err = e.svc.ListShortcuts(ctx, alice.ID, "")
	is(t, err, identity.ErrUnauthorized)
}

// Trash, purge and share revocation disable a fixed alias without exposing the cached
// URL, and nothing relinks it to another record with the same URL.
func TestShortcutAccessIsCheckedAtEveryReadAndLaunch(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.user("alice"), e.user("bob")
	asc := e.apiPrivate(alice)
	other := e.otherRoot(asc)
	shared := e.folder(asc, other, "Shared")
	own := e.bm(asc, "https://own.test/", "Own", e.folder(asc, other, "Mine"))
	sb := e.bm(asc, "https://shared.test/", "Shared", shared)
	sh, err := e.svc.GrantShare(ctx, alice.ID, shared, bob.ID, identity.ModeView)
	noErr(t, err)

	ownCut, err := e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "own", Kind: bookmarks.ShortcutBookmark, BookmarkID: own.ID})
	noErr(t, err)
	bobCut, err := e.svc.CreateShortcut(ctx, bob.ID, bookmarks.ShortcutInput{Alias: "team", Kind: bookmarks.ShortcutBookmark, BookmarkID: sb.ID})
	noErr(t, err)
	if !bobCut.Available || bobCut.URL != "https://shared.test/" {
		t.Fatalf("bob's shared shortcut = %+v", bobCut)
	}

	unavailable := func(user int64, id int64, alias string) {
		t.Helper()
		got, err := e.svc.GetShortcut(ctx, user, id)
		noErr(t, err)
		if got.Available || got.URL != "" || got.BookmarkTitle != "" {
			t.Fatalf("%s should be unavailable without details: %+v", alias, got)
		}
		l, err := e.svc.LaunchShortcut(ctx, user, alias)
		noErr(t, err)
		if l.Status != bookmarks.LaunchUnavailable || l.URL != "" || l.Shortcut.URL != "" {
			t.Fatalf("%s launch = %+v", alias, l)
		}
	}

	// Revoke: bob's shortcut is disabled; re-sharing restores access to the same id.
	noErr(t, e.svc.RevokeShare(ctx, alice.ID, shared, bob.ID))
	unavailable(bob.ID, bobCut.ID, "team")
	// He cannot rebind to it either.
	_, err = e.svc.UpdateShortcut(ctx, bob.ID, bobCut.ID, bookmarks.ShortcutUpdate{BookmarkID: idPtr(sb.ID)})
	is(t, err, bookmarks.ErrNotFound)
	_ = sh
	_, err = e.svc.GrantShare(ctx, alice.ID, shared, bob.ID, identity.ModeView)
	noErr(t, err)
	if got, _ := e.svc.GetShortcut(ctx, bob.ID, bobCut.ID); !got.Available {
		t.Fatal("re-shared bookmark still unavailable")
	}
	// Moving the bookmark out of the shared subtree disables it for bob.
	mine := e.folder(asc, other, "Moved")
	noErr(t, e.svc.MoveBookmarks(ctx, asc, []int64{sb.ID}, shared, mine))
	unavailable(bob.ID, bobCut.ID, "team")

	// Trash disables, restore re-enables; a new record with the same URL is not adopted.
	noErr(t, e.svc.DeleteBookmark(ctx, asc, own.ID))
	unavailable(alice.ID, ownCut.ID, "own")
	e.bm(asc, "https://own.test/", "Own again", mine)
	unavailable(alice.ID, ownCut.ID, "own")
	_, err = e.svc.RestoreTrash(ctx, asc, "bookmark", own.ID)
	noErr(t, err)
	if got, _ := e.svc.GetShortcut(ctx, alice.ID, ownCut.ID); !got.Available || got.BookmarkID != own.ID {
		t.Fatalf("restored = %+v", got)
	}
	// Purge leaves the shortcut permanently unavailable but listed.
	noErr(t, e.svc.DeleteBookmark(ctx, asc, own.ID))
	noErr(t, e.svc.PurgeTrash(ctx, asc, "bookmark", own.ID))
	unavailable(alice.ID, ownCut.ID, "own")
	got, err := e.svc.GetShortcut(ctx, alice.ID, ownCut.ID)
	noErr(t, err)
	if got.BookmarkID != 0 {
		t.Fatalf("purged binding = %+v", got)
	}
	// The user can deliberately rebind it to a visible bookmark.
	sb2 := e.bm(asc, "https://rebound.test/", "Rebound", mine)
	got, err = e.svc.UpdateShortcut(ctx, alice.ID, ownCut.ID, bookmarks.ShortcutUpdate{BookmarkID: idPtr(sb2.ID)})
	noErr(t, err)
	if !got.Available || got.URL != "https://rebound.test/" {
		t.Fatalf("rebound = %+v", got)
	}
}

// Shortcuts are personal metadata: they do not need write access to the collection,
// are not blocked by a Floccus lock and never change the Floccus hash.
func TestShortcutsAreSeparateFromSyncState(t *testing.T) {
	e := newEnv(t)
	alice := e.user("alice")
	asc := e.apiPrivate(alice)
	b := e.bm(asc, "https://x.test/", "X", e.otherRoot(asc))
	locker := e.private(alice, identity.ModeEdit)
	h1, err := e.svc.FolderHash(ctx, locker, bookmarks.RootID)
	noErr(t, err)
	noErr(t, e.svc.AcquireLock(ctx, locker))
	cut, err := e.svc.CreateShortcut(ctx, alice.ID, bookmarks.ShortcutInput{Alias: "x", Kind: bookmarks.ShortcutBookmark, BookmarkID: b.ID})
	noErr(t, err)
	_, err = e.svc.UpdateShortcut(ctx, alice.ID, cut.ID, bookmarks.ShortcutUpdate{Name: strPtr("Renamed")})
	noErr(t, err)
	h2, err := e.svc.FolderHash(ctx, locker, bookmarks.RootID)
	noErr(t, err)
	if h1 != h2 {
		t.Fatal("shortcut changed the Floccus hash")
	}
	// Bookmark edits keep the shortcut.
	noErr(t, e.svc.ReleaseLock(ctx, locker))
	_, err = e.svc.UpdateBookmark(ctx, asc, b.ID, bookmarks.BookmarkUpdate{Title: strPtr("Y"), Tags: &[]string{"t"}})
	noErr(t, err)
	e.reopen()
	got, err := e.svc.GetShortcut(ctx, alice.ID, cut.ID)
	noErr(t, err)
	if got.Name != "Renamed" || got.BookmarkTitle != "Y" {
		t.Fatalf("after edit + reopen = %+v", got)
	}
}
