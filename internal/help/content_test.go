package help_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/docs/guides"
	"github.com/atikansari-ghr/BookmarksSync/internal/help"
	"github.com/atikansari-ghr/BookmarksSync/internal/webui"
)

// The topics spec section 9 requires, so a removed or renamed guide is noticed.
var requiredTopics = []string{
	"user/getting-started", "user/sign-in", "user/bookmarks", "user/sharing", "user/tags", "user/shortcuts",
	"user/trash", "user/import-export", "user/floccus", "user/sync-limits", "user/notifications", "user/account-security",
	"admin/users", "admin/profiles", "admin/network-access", "admin/notifications", "admin/activity-health",
	"admin/backups", "admin/updates", "admin/appearance",
}

func load(t *testing.T) *help.Library {
	t.Helper()
	lib, err := help.Load(guides.FS)
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func TestBundledGuidesAreCompleteAndConsistent(t *testing.T) {
	lib := load(t)
	ids := map[string]bool{}
	for _, a := range lib.All() {
		ids[a.ID()] = true
	}
	for _, id := range requiredTopics {
		if !ids[id] {
			t.Errorf("missing guide %s", id)
		}
	}
	screens := append([]string{"/auth/login"}, webui.WorkspacePages...)
	private := regexp.MustCompile(`\b(?:10|192\.168|172\.(?:1[6-9]|2\d|3[01]))\.\d+\.\d+\b`)
	for _, a := range lib.All() {
		if a.Screen != "" && !slices.Contains(screens, a.Screen) {
			t.Errorf("%s: screen %q is not an app page", a.ID(), a.Screen)
		}
		if !strings.HasPrefix(a.Body, "# "+a.Title+"\n") {
			t.Errorf("%s: body must start with the title as its only H1", a.ID())
		}
		if strings.Count(a.Body, "\n# ") > 0 {
			t.Errorf("%s: more than one H1", a.ID())
		}
		for _, r := range a.Related {
			if !ids[r] {
				t.Errorf("%s: related %q does not exist", a.ID(), r)
			}
			if a.Audience == help.User && strings.HasPrefix(r, help.Admin+"/") {
				t.Errorf("%s: a user guide relates to an administrator guide", a.ID())
			}
		}
		guidesLinks, images, other := help.Links(a.Body)
		for _, g := range guidesLinks {
			if !ids[g] {
				t.Errorf("%s: link to missing guide %q", a.ID(), g)
			}
			if a.Audience == help.User && strings.HasPrefix(g, help.Admin+"/") {
				t.Errorf("%s: a user guide links to an administrator guide", a.ID())
			}
		}
		for _, img := range images {
			name := help.ImageName(img)
			if name == "" || !lib.HasImage(a.Audience, name) {
				t.Errorf("%s: image %q is missing (use images/<name>.png in the same audience)", a.ID(), img)
			}
		}
		for _, o := range other {
			if !strings.HasPrefix(o, "/") && !strings.HasPrefix(o, "https://") {
				t.Errorf("%s: link %q must be a guide, an app path or https", a.ID(), o)
			}
		}
		if private.MatchString(a.Body) {
			t.Errorf("%s: uses a private address; use RFC 5737 examples", a.ID())
		}
	}
}

func TestSearchRanksTitlesAndKeepsAdminContentForAdmins(t *testing.T) {
	lib := load(t)
	res := lib.Search("passkey", false)
	if len(res) == 0 || res[0].Slug != "sign-in" {
		t.Fatalf("passkey search = %+v", res)
	}
	for _, r := range lib.Search("license key", false) {
		if r.Audience == help.Admin {
			t.Fatal("user search returned an administrator guide")
		}
	}
	found := false
	for _, r := range lib.Search("license key", true) {
		found = found || r.Slug == "network-access"
		if r.Snippet == "" || strings.Contains(r.Snippet, "**") {
			t.Errorf("snippet %q", r.Snippet)
		}
	}
	if !found {
		t.Fatal("admin search misses the network access guide")
	}
	if lib.Search("   ", true) != nil || len(lib.Search("zzzz-no-such-word", true)) != 0 {
		t.Fatal("empty or unmatched search returned results")
	}
}
