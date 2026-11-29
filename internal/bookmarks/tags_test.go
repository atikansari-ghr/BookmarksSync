package bookmarks_test

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

func (e *env) tagged(sc bookmarks.Scope, url string, folder int64, tags ...string) bookmarks.Bookmark {
	e.t.Helper()
	b, err := e.svc.CreateBookmark(ctx, sc, bookmarks.BookmarkInput{URL: url, Title: url, Folders: []int64{folder}, Tags: &tags})
	if err != nil {
		e.t.Fatalf("CreateBookmark(%s): %v", url, err)
	}
	return b
}

func (e *env) tagsOf(sc bookmarks.Scope, id int64) string {
	e.t.Helper()
	b, err := e.svc.GetBookmark(ctx, sc, id)
	if err != nil {
		e.t.Fatalf("GetBookmark(%d): %v", id, err)
	}
	t := append([]string(nil), b.Tags...)
	sort.Strings(t)
	return strings.Join(t, ",")
}

func tagCounts(t *testing.T, tags []bookmarks.TagCount) string {
	t.Helper()
	parts := []string{}
	for _, tc := range tags {
		parts = append(parts, fmt.Sprintf("%s=%d", tc.Name, tc.Count))
	}
	return strings.Join(parts, " ")
}

type tagFixture struct {
	alice, bob          identity.User
	asc                 bookmarks.Scope
	shared, hidden      int64
	inShare, both, priv bookmarks.Bookmark
	share               bookmarks.Share
}

// tagSetup: alice has a folder Shared (granted to bob with the given mode) and a private
// folder Hidden. inShare is only in Shared, both is in Shared and Hidden, priv only in Hidden.
func tagSetup(t *testing.T, e *env, mode identity.Mode) tagFixture {
	t.Helper()
	f := tagFixture{alice: e.user("alice"), bob: e.user("bob")}
	f.asc = e.apiPrivate(f.alice)
	other := e.otherRoot(f.asc)
	f.shared = e.folder(f.asc, other, "Shared")
	f.hidden = e.folder(f.asc, other, "Hidden")
	f.inShare = e.tagged(f.asc, "https://in-share.test/", f.shared, "work", "Work", "news")
	f.both = e.tagged(f.asc, "https://both.test/", f.shared, "work")
	_, err := e.svc.UpdateBookmark(ctx, f.asc, f.both.ID, bookmarks.BookmarkUpdate{Folders: &[]int64{f.shared, f.hidden}})
	noErr(t, err)
	f.priv = e.tagged(f.asc, "https://private.test/", f.hidden, "work", "secret")
	f.share, err = e.svc.GrantShare(ctx, f.alice.ID, f.shared, f.bob.ID, mode)
	noErr(t, err)
	return f
}

func (e *env) bobShare(f tagFixture, write bool) bookmarks.Scope {
	e.t.Helper()
	sc, err := e.svc.ShareScopeFor(ctx, f.bob.ID, f.share.ID, write)
	noErr(e.t, err)
	return sc
}

func TestSearchTagsCountsOnlyVisibleBookmarksAndPages(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeView)
	page, err := e.svc.SearchTags(ctx, f.asc, bookmarks.TagQuery{})
	noErr(t, err)
	if got := tagCounts(t, page.Tags); got != "Work=1 news=1 secret=1 work=3" || page.Total != 4 || page.HasMore {
		t.Fatalf("private tags = %q total=%d more=%v", got, page.Total, page.HasMore)
	}
	// Bob sees only the shared subtree: no "secret", and "work" counts 2 distinct records.
	page, err = e.svc.SearchTags(ctx, e.bobShare(f, false), bookmarks.TagQuery{})
	noErr(t, err)
	if got := tagCounts(t, page.Tags); got != "Work=1 news=1 work=2" {
		t.Fatalf("share tags = %q", got)
	}
	// Search is a case-insensitive substring; pagination reports hasMore.
	page, err = e.svc.SearchTags(ctx, f.asc, bookmarks.TagQuery{Search: "WOR", Limit: 1})
	noErr(t, err)
	if got := tagCounts(t, page.Tags); got != "Work=1" || page.Total != 2 || !page.HasMore {
		t.Fatalf("search page 0 = %q total=%d more=%v", got, page.Total, page.HasMore)
	}
	page, err = e.svc.SearchTags(ctx, f.asc, bookmarks.TagQuery{Search: "wor", Page: 1, Limit: 1})
	noErr(t, err)
	if got := tagCounts(t, page.Tags); got != "work=3" || page.HasMore {
		t.Fatalf("search page 1 = %q more=%v", got, page.HasMore)
	}
	page, err = e.svc.SearchTags(ctx, f.asc, bookmarks.TagQuery{Page: 9, Limit: 5})
	noErr(t, err)
	if len(page.Tags) != 0 || page.Total != 4 {
		t.Fatalf("past the end = %+v", page)
	}
}

func TestRenameTagIsExactCaseSensitiveAndRefusesCollisions(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeEdit)
	// "Work" -> "work" collides with the existing "work".
	_, err := e.svc.RenameTag(ctx, f.asc, "Work", "work", false)
	is(t, err, bookmarks.ErrConflict)
	// Preview reports the count and writes nothing.
	before := e.snapshot(f.asc)
	res, err := e.svc.RenameTag(ctx, f.asc, "work", "job", true)
	noErr(t, err)
	if res.Affected != 3 || !res.Preview {
		t.Fatalf("preview = %+v", res)
	}
	if e.snapshot(f.asc) != before {
		t.Fatal("preview wrote")
	}
	res, err = e.svc.RenameTag(ctx, f.asc, "work", "job", false)
	noErr(t, err)
	if res.Affected != 3 {
		t.Fatalf("rename = %+v", res)
	}
	if got := e.tagsOf(f.asc, f.inShare.ID); got != "Work,job,news" {
		t.Fatalf("inShare tags = %q", got)
	}
	// "Work" untouched: case is significant. Now "Work" -> "WORK" is a real rename.
	res, err = e.svc.RenameTag(ctx, f.asc, "Work", "WORK", false)
	noErr(t, err)
	if res.Affected != 1 || e.tagsOf(f.asc, f.inShare.ID) != "WORK,job,news" {
		t.Fatalf("case rename = %+v %q", res, e.tagsOf(f.asc, f.inShare.ID))
	}
	// No-ops: same name, unknown tag.
	for _, c := range [][2]string{{"job", "job"}, {"absent", "other"}} {
		res, err := e.svc.RenameTag(ctx, f.asc, c[0], c[1], false)
		noErr(t, err)
		if res.Affected != 0 {
			t.Fatalf("rename %v = %+v", c, res)
		}
	}
	// Invalid names: empty, too long, invalid UTF-8.
	for _, bad := range []string{"", strings.Repeat("x", bookmarks.MaxTagBytes+1), "\xff"} {
		_, err := e.svc.RenameTag(ctx, f.asc, "job", bad, false)
		is(t, err, bookmarks.ErrInvalid)
	}
}

func TestShareScopeTagChangesStayInsideTheSubtree(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeEdit)
	bsc := e.bobShare(f, true)
	// The hidden record carrying "work" must not be counted or changed; a record placed
	// both inside and outside the share is changed (tags are per record).
	res, err := e.svc.RenameTag(ctx, bsc, "work", "team", false)
	noErr(t, err)
	if res.Affected != 2 {
		t.Fatalf("share rename = %+v", res)
	}
	if got := e.tagsOf(f.asc, f.priv.ID); got != "secret,work" {
		t.Fatalf("hidden record changed: %q", got)
	}
	if got := e.tagsOf(f.asc, f.both.ID); got != "team" {
		t.Fatalf("both = %q", got)
	}
	// A hidden-only tag name is invisible: renaming onto it does not conflict and
	// deleting it affects nothing.
	res, err = e.svc.RenameTag(ctx, bsc, "news", "secret", false)
	noErr(t, err)
	if res.Affected != 1 {
		t.Fatalf("rename onto hidden name = %+v", res)
	}
	res, err = e.svc.DeleteTags(ctx, bsc, []string{"work"}, false)
	noErr(t, err)
	if res.Affected != 0 || e.tagsOf(f.asc, f.priv.ID) != "secret,work" {
		t.Fatalf("delete hidden tag = %+v", res)
	}
	// Bulk assignment on a hidden record is a clear rejection; nothing changes.
	before := e.snapshot(f.asc)
	_, err = e.svc.AssignTags(ctx, bsc, []int64{f.inShare.ID, f.priv.ID}, []string{"x"}, nil, false)
	is(t, err, bookmarks.ErrNotFound)
	if e.snapshot(f.asc) != before {
		t.Fatal("rejected bulk assignment wrote")
	}
}

func TestViewersCannotChangeOrPreviewTags(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeView)
	bsc := e.bobShare(f, true) // view grant: not writable even when write is allowed
	before := e.snapshot(f.asc)
	ops := map[string]func(bool) error{
		"rename": func(p bool) error { _, err := e.svc.RenameTag(ctx, bsc, "work", "x", p); return err },
		"noop":   func(p bool) error { _, err := e.svc.RenameTag(ctx, bsc, "work", "work", p); return err },
		"merge":  func(p bool) error { _, err := e.svc.MergeTags(ctx, bsc, []string{"work", "news"}, "x", p); return err },
		"delete": func(p bool) error { _, err := e.svc.DeleteTags(ctx, bsc, []string{"work"}, p); return err },
		"assign": func(p bool) error {
			_, err := e.svc.AssignTags(ctx, bsc, []int64{f.inShare.ID}, []string{"x"}, nil, p)
			return err
		},
	}
	for name, op := range ops {
		for _, preview := range []bool{false, true} {
			if err := op(preview); !errors.Is(err, bookmarks.ErrForbidden) {
				t.Errorf("%s preview=%v: %v, want forbidden", name, preview, err)
			}
		}
	}
	if e.snapshot(f.asc) != before {
		t.Fatal("viewer changed tags")
	}
}

func TestTagChangesRevalidateRevokedGrants(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeEdit)
	bsc := e.bobShare(f, true) // resolved before the revoke: a stale scope
	noErr(t, e.svc.RevokeShare(ctx, f.alice.ID, f.shared, f.bob.ID))
	before := e.snapshot(f.asc)
	_, err := e.svc.RenameTag(ctx, bsc, "work", "x", false)
	is(t, err, bookmarks.ErrNotFound)
	_, err = e.svc.DeleteTags(ctx, bsc, []string{"work"}, true)
	is(t, err, bookmarks.ErrNotFound)
	_, err = e.svc.AssignTags(ctx, bsc, []int64{f.inShare.ID}, []string{"x"}, nil, false)
	is(t, err, bookmarks.ErrNotFound)
	if e.snapshot(f.asc) != before {
		t.Fatal("revoked grant changed tags")
	}
}

func TestMergeAndDeleteTagsNeverDeleteBookmarks(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeView)
	res, err := e.svc.MergeTags(ctx, f.asc, []string{"Work", "news", "work", "news"}, "work", false)
	noErr(t, err)
	if res.Affected != 1 { // only inShare carries Work/news; work itself is the target
		t.Fatalf("merge = %+v", res)
	}
	if got := e.tagsOf(f.asc, f.inShare.ID); got != "work" {
		t.Fatalf("merged tags = %q", got)
	}
	// Merging a tag into itself only is a no-op.
	res, err = e.svc.MergeTags(ctx, f.asc, []string{"work"}, "work", false)
	noErr(t, err)
	if res.Affected != 0 {
		t.Fatalf("self merge = %+v", res)
	}
	_, err = e.svc.MergeTags(ctx, f.asc, nil, "work", false)
	is(t, err, bookmarks.ErrInvalid)

	res, err = e.svc.DeleteTags(ctx, f.asc, []string{"work", "secret"}, false)
	noErr(t, err)
	if res.Affected != 3 {
		t.Fatalf("delete = %+v", res)
	}
	list, err := e.svc.ListBookmarks(ctx, f.asc, bookmarks.ListQuery{Page: -1})
	noErr(t, err)
	if len(list) != 3 {
		t.Fatalf("bookmarks after tag delete = %d", len(list))
	}
	tags, err := e.svc.ListTags(ctx, f.asc)
	noErr(t, err)
	if len(tags) != 0 {
		t.Fatalf("tags left = %v", tags)
	}
}

func TestAssignTagsIsAllOrNothingAndCountsRealChanges(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeView)
	ids := []int64{f.inShare.ID, f.both.ID, f.priv.ID}
	res, err := e.svc.AssignTags(ctx, f.asc, ids, []string{"news"}, []string{"secret"}, true)
	noErr(t, err)
	// inShare already has news and no secret: unchanged. both: +news. priv: +news -secret.
	if res.Affected != 2 || !res.Preview {
		t.Fatalf("preview = %+v", res)
	}
	res, err = e.svc.AssignTags(ctx, f.asc, ids, []string{"news"}, []string{"secret"}, false)
	noErr(t, err)
	if res.Affected != 2 {
		t.Fatalf("assign = %+v", res)
	}
	if e.tagsOf(f.asc, f.priv.ID) != "news,work" || e.tagsOf(f.asc, f.both.ID) != "news,work" {
		t.Fatal("assign result wrong")
	}
	// Validation: add and remove overlap, empty lists, duplicates, bad ids.
	for name, call := range map[string]func() error{
		"overlap": func() error {
			_, err := e.svc.AssignTags(ctx, f.asc, ids, []string{"a"}, []string{"a"}, false)
			return err
		},
		"empty": func() error { _, err := e.svc.AssignTags(ctx, f.asc, ids, nil, nil, false); return err },
		"dup ids": func() error {
			_, err := e.svc.AssignTags(ctx, f.asc, []int64{f.priv.ID, f.priv.ID}, []string{"a"}, nil, false)
			return err
		},
		"no ids": func() error { _, err := e.svc.AssignTags(ctx, f.asc, nil, []string{"a"}, nil, false); return err },
	} {
		if err := call(); !errors.Is(err, bookmarks.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Exceeding MaxTags on one record fails the whole selection.
	many := make([]string, bookmarks.MaxTags)
	for i := range many {
		many[i] = fmt.Sprintf("t%03d", i)
	}
	before := e.snapshot(f.asc)
	_, err = e.svc.AssignTags(ctx, f.asc, ids, many, nil, false)
	is(t, err, bookmarks.ErrInvalid)
	if e.snapshot(f.asc) != before {
		t.Fatal("over-limit assignment wrote")
	}
}

func TestTagChangesHonorFloccusLocksAndKeepHashes(t *testing.T) {
	e := newEnv(t)
	f := tagSetup(t, e, identity.ModeView)
	locker := e.private(f.alice, identity.ModeEdit)
	h1, err := e.svc.FolderHash(ctx, locker, bookmarks.RootID)
	noErr(t, err)
	noErr(t, e.svc.AcquireLock(ctx, locker))
	_, err = e.svc.RenameTag(ctx, f.asc, "work", "x", false)
	is(t, err, bookmarks.ErrLocked)
	noErr(t, e.svc.ReleaseLock(ctx, locker))
	_, err = e.svc.RenameTag(ctx, f.asc, "work", "x", false)
	noErr(t, err)
	h2, err := e.svc.FolderHash(ctx, locker, bookmarks.RootID)
	noErr(t, err)
	if h1 != h2 {
		t.Fatalf("tag rename changed the Floccus hash: %s -> %s", h1, h2)
	}
}
