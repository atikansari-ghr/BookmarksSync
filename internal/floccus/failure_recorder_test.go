package floccus_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/bookmarks"
	"github.com/atikansari-ghr/BookmarksSync/internal/database"
	"github.com/atikansari-ghr/BookmarksSync/internal/floccus"
	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

type failureLog struct {
	mu      sync.Mutex
	methods []string
}

func (f *failureLog) RecordFailure(_ context.Context, _ *http.Request, method string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.methods = append(f.methods, method)
}

// Only a presented app credential that does not verify counts toward address
// blocking; a missing Authorization header or a valid credential does not.
func TestRejectedAppCredentialsAreReported(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ids := identity.New(db.SQL(), identity.WithPasswordCost(8*1024, 1, 1))
	svc := bookmarks.New(db.SQL())
	u, err := ids.CreateUser(context.Background(), "alice", "website password alice", false)
	if err != nil {
		t.Fatal(err)
	}
	_, secret, err := ids.CreateCredential(context.Background(), identity.NewCredential{UserID: u.ID, Label: "t", Mode: identity.ModeEdit})
	if err != nil {
		t.Fatal(err)
	}
	ad := floccus.New(ids, svc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rec := &failureLog{}
	ad.SetFailureRecorder(rec)
	mux := http.NewServeMux()
	ad.Register(muxRegistrar{mux})
	call := func(user, pass string, basic bool) int {
		r := httptest.NewRequest(http.MethodGet, "/ocs/v2.php/cloud/capabilities?format=json", nil)
		if basic {
			r.SetBasicAuth(user, pass)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if code := call("", "", false); code != http.StatusUnauthorized {
		t.Fatalf("no credentials = %d", code)
	}
	if code := call("alice", "wrong", true); code != http.StatusUnauthorized {
		t.Fatalf("wrong secret = %d", code)
	}
	if code := call("alice", secret, true); code != http.StatusOK {
		t.Fatalf("valid secret = %d", code)
	}
	if len(rec.methods) != 1 || rec.methods[0] != "app_credential" {
		t.Fatalf("reported failures = %v, want [app_credential]", rec.methods)
	}
}

type muxRegistrar struct{ mux *http.ServeMux }

func (m muxRegistrar) Handle(pattern string, h http.Handler) { m.mux.Handle(pattern, h) }
