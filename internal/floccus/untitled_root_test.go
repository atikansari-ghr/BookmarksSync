package floccus_test

import (
	"strings"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

// Floccus with its server folder set to "/" looks for a top-level folder titled "" and
// creates it when missing, splitting the browser onto a separate empty tree. The server
// refuses that folder so the client fails loudly; untitled subfolders still work.
func TestUntitledTopLevelFolderRefused(t *testing.T) {
	r := newRig(t)
	a := r.account("alice", identity.ModeEdit)
	for _, title := range []string{"", "  "} {
		rs := r.do(&a, "POST", R+"/folder", map[string]any{"parent_folder": -1, "title": title}).fail(t, 400)
		if !strings.Contains(string(rs.raw), "leave the Floccus server folder setting empty") {
			t.Fatalf("message = %s", rs.raw)
		}
	}
	rs := r.do(&a, "POST", R+"/folder", map[string]any{"title": ""})
	rs.fail(t, 400)
	if d := r.do(&a, "GET", R+"/folder?root=-1&layers=1", nil).ok(t).data(); len(d) != 2 {
		t.Fatalf("top-level folders = %d, want the 2 roots", len(d))
	}
	bar, _ := r.roots(a)
	r.mkFolder(a, bar, "")
	r.mkFolder(a, -1, "Named top-level")
}
