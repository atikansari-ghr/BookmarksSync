package api_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
)

// The organizer reads a folder's mixed children (bookmarks=true) to reorder without
// moving bookmarks behind folders, and lists the folder's bookmarks in sync order.
func TestFolderMixedChildrenAndPositionListing(t *testing.T) {
	e := newTEnv(t)
	f := bulkSetup(t, e, 3)
	ctx := context.Background()
	sub, err := e.bm.CreateFolder(ctx, f.sc, f.src, "Sub")
	if err != nil {
		t.Fatal(err)
	}
	order := []bookmarks.ChildRef{{Type: "bookmark", ID: f.recs[2]}, {Type: "folder", ID: sub.ID}, {Type: "bookmark", ID: f.recs[0]}, {Type: "bookmark", ID: f.recs[1]}}
	if err := e.bm.SetChildOrder(ctx, f.sc, f.src, order); err != nil {
		t.Fatal(err)
	}
	alice := e.login(e.alice)

	rec := e.do("GET", fmt.Sprintf("/api/v1/folders?parent=%d&depth=1&bookmarks=true", f.src), nil, alice.mods()...)
	if rec.Code != http.StatusOK {
		t.Fatalf("children: %d %s", rec.Code, rec.Body.String())
	}
	var got []bookmarks.ChildRef
	for _, n := range decode(t, rec)["folders"].([]any) {
		m := n.(map[string]any)
		got = append(got, bookmarks.ChildRef{Type: m["type"].(string), ID: int64(m["id"].(float64))})
	}
	if !reflect.DeepEqual(got, order) {
		t.Fatalf("mixed children = %v, want %v", got, order)
	}

	ids := func(path string) []int64 {
		t.Helper()
		rec := e.do("GET", path, nil, alice.mods()...)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		var out []int64
		for _, it := range decode(t, rec)["items"].([]any) {
			out = append(out, int64(it.(map[string]any)["id"].(float64)))
		}
		return out
	}
	if got, want := ids(fmt.Sprintf("/api/v1/bookmarks?folder=%d&sort=position", f.src)), []int64{f.recs[2], f.recs[0], f.recs[1]}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sort=position = %v, want %v", got, want)
	}
	if got := ids(fmt.Sprintf("/api/v1/bookmarks?folder=%d", f.src)); !reflect.DeepEqual(got, f.recs) {
		t.Fatalf("default order = %v, want %v", got, f.recs)
	}

	for _, bad := range []string{
		"/api/v1/bookmarks?sort=position",
		fmt.Sprintf("/api/v1/bookmarks?folder=%d&sort=title", f.src),
		fmt.Sprintf("/api/v1/folders?parent=%d&depth=2&bookmarks=true", f.src),
		fmt.Sprintf("/api/v1/folders?parent=%d&depth=1&bookmarks=yes", f.src),
	} {
		if rec := e.do("GET", bad, nil, alice.mods()...); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d, want 400", bad, rec.Code)
		}
	}
}
