package bookmarks_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

func listIDs(t *testing.T, e *env, sc bookmarks.Scope, lq bookmarks.ListQuery) []int64 {
	t.Helper()
	if lq.Limit == 0 {
		lq.Limit = 200
	}
	got, err := e.svc.ListBookmarks(ctx, sc, lq)
	if err != nil {
		t.Fatalf("ListBookmarks(%+v): %v", lq, err)
	}
	ids := []int64{}
	for _, b := range got {
		ids = append(ids, b.ID)
	}
	return ids
}

// A folder listing is driven by that folder's placements. It must return exactly the
// records the collection-wide listing returns for the same folder and filters: duplicate
// placements, trashed records, favorites, tags, search terms and share scopes included.
func TestFolderListingMatchesCollectionListing(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.user("alice"), e.user("bob")
	asc := e.apiPrivate(alice)
	bar, other := e.roots(asc)
	work := e.folder(asc, bar, "Work")
	deep := e.folder(asc, work, "Deep")
	shared := e.folder(asc, other, "Shared")
	folders := []int64{bar, work, deep, shared}
	var all []bookmarks.Bookmark
	for i := 0; i < 40; i++ {
		f := folders[i%len(folders)]
		tags := []string{fmt.Sprintf("t%d", i%3)}
		b, err := e.svc.CreateBookmark(ctx, asc, bookmarks.BookmarkInput{URL: fmt.Sprintf("https://site%d.example.com/p%d", i%5, i), Title: fmt.Sprintf("Page %d", i), Folders: []int64{f}, Tags: &tags})
		noErr(t, err)
		all = append(all, b)
	}
	// Duplicate placements, a trashed record and some favorites.
	multi := e.bm(asc, "https://multi.example.com/", "Multi", work, deep, bar)
	all = append(all, multi)
	if _, err := e.svc.CreateBookmark(ctx, asc, bookmarks.BookmarkInput{URL: all[2].URL, Title: all[2].Title, Folders: []int64{shared}}); err != nil {
		t.Fatal(err)
	}
	noErr(t, e.svc.DeleteBookmark(ctx, asc, all[5].ID))
	noErr(t, e.svc.SetFavorite(ctx, asc, all[6].ID, true))
	noErr(t, e.svc.SetFavorite(ctx, asc, all[10].ID, true))

	yes, no := true, false
	filters := []bookmarks.ListQuery{
		{}, {Tags: []string{"t1"}}, {Search: []string{"site3"}}, {Search: []string{"page", "1"}},
		{Favorite: &yes}, {Favorite: &no}, {URL: all[2].URL},
	}
	check := func(sc bookmarks.Scope, folder int64) {
		t.Helper()
		for _, f := range filters {
			whole := f
			whole.FolderID = 0
			whole.Page = -1
			var want []int64
			got, err := e.svc.ListBookmarks(ctx, sc, whole)
			noErr(t, err)
			for _, b := range got {
				for _, in := range b.Folders {
					if in == folder {
						want = append(want, b.ID)
						break
					}
				}
			}
			byFolder := f
			byFolder.FolderID = folder
			ids := listIDs(t, e, sc, byFolder)
			if len(want) == 0 {
				want = []int64{}
			}
			if !reflect.DeepEqual(ids, want) {
				t.Fatalf("folder %d filter %+v: got %v, want %v", folder, f, ids, want)
			}
		}
	}
	for _, f := range folders {
		check(asc, f)
	}
	// A share recipient sees the shared subtree only; a folder outside it lists nothing.
	sh, err := e.svc.GrantShare(ctx, alice.ID, work, bob.ID, identity.ModeView)
	noErr(t, err)
	bsc, err := e.svc.ShareScopeFor(ctx, bob.ID, sh.ID, false)
	noErr(t, err)
	check(bsc, deep)
	if _, err := e.svc.ListBookmarks(ctx, bsc, bookmarks.ListQuery{FolderID: shared, Limit: 50}); err == nil {
		if ids := listIDs(t, e, bsc, bookmarks.ListQuery{FolderID: shared}); len(ids) != 0 {
			t.Fatalf("share scope listed a folder outside the share: %v", ids)
		}
	}
	// Paging stays stable.
	p0 := listIDs(t, e, asc, bookmarks.ListQuery{FolderID: bar, Limit: 4})
	p1 := listIDs(t, e, asc, bookmarks.ListQuery{FolderID: bar, Limit: 4, Page: 1})
	allBar := listIDs(t, e, asc, bookmarks.ListQuery{FolderID: bar})
	if !reflect.DeepEqual(append(p0, p1...), allBar[:8]) {
		t.Fatalf("paging: %v + %v vs %v", p0, p1, allBar)
	}
}

// ByPosition keeps the folder's mixed child order (the order browsers sync), including
// after a reorder that interleaves folders and bookmarks.
func TestFolderListingByPositionKeepsSyncOrder(t *testing.T) {
	e := newEnv(t)
	alice := e.user("alice")
	asc := e.apiPrivate(alice)
	bar, _ := e.roots(asc)
	box := e.folder(asc, bar, "Box")
	b1 := e.bm(asc, "https://one.example.com/", "One", box)
	sub := e.folder(asc, box, "Sub")
	b2 := e.bm(asc, "https://two.example.com/", "Two", box)
	b3 := e.bm(asc, "https://three.example.com/", "Three", box)
	order := []bookmarks.ChildRef{{Type: "bookmark", ID: b3.ID}, {Type: "folder", ID: sub}, {Type: "bookmark", ID: b1.ID}, {Type: "bookmark", ID: b2.ID}}
	noErr(t, e.svc.SetChildOrder(ctx, asc, box, order))

	if got, want := listIDs(t, e, asc, bookmarks.ListQuery{FolderID: box, ByPosition: true}), []int64{b3.ID, b1.ID, b2.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("by position = %v, want %v", got, want)
	}
	if got, want := listIDs(t, e, asc, bookmarks.ListQuery{FolderID: box}), []int64{b1.ID, b2.ID, b3.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("by id = %v, want %v", got, want)
	}
	// The mixed children listing is what a client sends back to reorder.
	kids, err := e.svc.Children(ctx, asc, box, 1)
	noErr(t, err)
	var refs []bookmarks.ChildRef
	for _, k := range kids {
		refs = append(refs, bookmarks.ChildRef{Type: k.Type, ID: k.ID})
	}
	if !reflect.DeepEqual(refs, order) {
		t.Fatalf("children = %v, want %v", refs, order)
	}
}

// The folder-only tree skips placements entirely but must equal the folder skeleton of
// the full tree.
func TestFolderTreeEqualsFolderSkeleton(t *testing.T) {
	e := newEnv(t)
	alice := e.user("alice")
	asc := e.apiPrivate(alice)
	bar, other := e.roots(asc)
	a := e.folder(asc, bar, "A")
	e.bm(asc, "https://x.example.com/", "X", a)
	b := e.folder(asc, a, "B")
	e.folder(asc, b, "C")
	e.bm(asc, "https://y.example.com/", "Y", bar)
	e.folder(asc, other, "D")
	var strip func([]bookmarks.Node) []bookmarks.Node
	strip = func(ns []bookmarks.Node) []bookmarks.Node {
		out := []bookmarks.Node{}
		for _, n := range ns {
			if n.Type != "folder" {
				continue
			}
			n.Children = strip(n.Children)
			out = append(out, n)
		}
		return out
	}
	full, err := e.svc.Children(ctx, asc, bookmarks.RootID, -1)
	noErr(t, err)
	tree, err := e.svc.FolderTree(ctx, asc, bookmarks.RootID, -1)
	noErr(t, err)
	if !reflect.DeepEqual(tree, strip(full)) {
		t.Fatalf("folder tree differs from the full tree's folders:\n%+v\n%+v", tree, strip(full))
	}
}
