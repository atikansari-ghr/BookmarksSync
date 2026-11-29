package identity_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
)

const newPassword = "a brand new passphrase"

func invite(t *testing.T, e *factorEnv, name, email string) (identity.User, identity.Invitation, string) {
	t.Helper()
	u, inv, token, err := e.svc.InviteUser(context.Background(), e.alice.ID, identity.NewInvitation{Username: name, FullName: "Carol Example", Email: email})
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	return u, inv, token
}

func TestInvitationCreatesPendingInactiveAccount(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	u, inv, token := invite(t, e, "carol", "Carol@Example.COM")
	if !strings.HasPrefix(token, "bmi1.") || inv.State != identity.InvitationOpen || inv.Delivery != identity.DeliveryPending ||
		inv.Email != "Carol@example.com" || !inv.ExpiresAt.Equal(e.clock.Now().Add(identity.InvitationLifetime)) {
		t.Fatalf("invitation = %+v token %q", inv, token)
	}
	info, err := e.svc.GetUserByID(ctx, u.ID)
	if err != nil || info.State != identity.StatePending || info.Active || info.FullName != "Carol Example" || info.Email != "" {
		t.Fatalf("pending account = %+v, %v", info, err)
	}
	var stored string
	if err := e.db.SQL().QueryRowContext(ctx, `SELECT token_hash FROM user_invitations WHERE id = ?`, inv.ID).Scan(&stored); err != nil || strings.Contains(token, stored) || len(stored) != 64 {
		t.Fatalf("stored token hash %q: %v", stored, err)
	}
	// A pending account cannot sign in or obtain any session, token or credential.
	if _, err := e.svc.VerifyPassword(ctx, "carol", "!pending"); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("pending password login: %v", err)
	}
	if _, _, err := e.svc.CreateSession(ctx, u.ID, ""); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("pending session: %v", err)
	}
	if _, _, err := e.svc.CreateCredential(ctx, identity.NewCredential{UserID: u.ID, Mode: identity.ModeEdit}); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("pending credential: %v", err)
	}
	if _, err := e.svc.UpdateUser(ctx, u.ID, boolp(true), nil); !errors.Is(err, identity.ErrPending) {
		t.Fatalf("activating a pending account: %v", err)
	}
	if err := e.svc.ResetPassword(ctx, u.ID, goodPassword); !errors.Is(err, identity.ErrPending) {
		t.Fatalf("admin password on a pending account: %v", err)
	}
	// The database itself refuses an active pending account.
	if _, err := e.db.SQL().ExecContext(ctx, `UPDATE users SET active = 1 WHERE id = ?`, u.ID); err == nil {
		t.Fatal("CHECK allowed an active pending account")
	}
	if _, _, _, err := e.svc.InviteUser(ctx, e.alice.ID, identity.NewInvitation{Username: "CAROL", Email: "x@example.com"}); !errors.Is(err, identity.ErrExists) {
		t.Fatalf("case-colliding invite: %v", err)
	}
	for _, bad := range []string{"", "no-at", "Carol <c@example.com>", "a@b", "a b@example.com", "a@example.com\n"} {
		if _, _, _, err := e.svc.InviteUser(ctx, e.alice.ID, identity.NewInvitation{Username: "dave", Email: bad}); !errors.Is(err, identity.ErrInvalid) {
			t.Errorf("email %q: %v", bad, err)
		}
	}
}

func TestInvitationInspectDoesNotConsumeAndAcceptIsSingleUse(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	u, _, token := invite(t, e, "carol", "carol@example.com")
	for i := 0; i < 3; i++ {
		p, err := e.svc.InspectInvitation(ctx, token)
		if err != nil || p.Username != "carol" || p.Email != "carol@example.com" {
			t.Fatalf("inspect %d = %+v, %v", i, p, err)
		}
	}
	if _, err := e.svc.AcceptInvitation(ctx, token, "short"); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("short password: %v", err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, "bmi1."+strings.Repeat("A", 43), newPassword); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}
	got, err := e.svc.AcceptInvitation(ctx, token, newPassword)
	if err != nil || got.ID != u.ID || !got.Active {
		t.Fatalf("accept = %+v, %v", got, err)
	}
	info, _ := e.svc.GetUserByID(ctx, u.ID)
	if info.State != identity.StateActive || info.Email != "carol@example.com" || info.PasswordChangeRequired {
		t.Fatalf("activated account = %+v", info)
	}
	if _, err := e.svc.VerifyPassword(ctx, "carol", newPassword); err != nil {
		t.Fatalf("login after accept: %v", err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, token, "another long password"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("replay: %v", err)
	}
	if _, err := e.svc.InspectInvitation(ctx, token); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("inspect after accept: %v", err)
	}
	if _, _, err := e.svc.ResendInvitation(ctx, e.alice.ID, u.ID, ""); !errors.Is(err, identity.ErrNotPending) {
		t.Fatalf("resend to active account: %v", err)
	}
}

func TestInvitationConcurrentAcceptHasOneWinner(t *testing.T) {
	e := newFactorEnv(t)
	_, _, token := invite(t, e, "carol", "carol@example.com")
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.svc.AcceptInvitation(context.Background(), token, newPassword); err == nil {
				wins.Add(1)
			} else if !errors.Is(err, identity.ErrNotFound) && !strings.Contains(err.Error(), "locked") && !strings.Contains(err.Error(), "busy") {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("winners = %d, want 1", wins.Load())
	}
}

func TestInvitationExpiryResendAndCancel(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	u, first, oldToken := invite(t, e, "carol", "carol@example.com")
	if err := e.svc.RecordInvitationDelivery(ctx, first.ID, false); err != nil {
		t.Fatal(err)
	}
	latest, _ := e.svc.LatestInvitations(ctx)
	if latest[u.ID].Delivery != identity.DeliveryFailed || latest[u.ID].DeliveryAt.IsZero() {
		t.Fatalf("delivery = %+v", latest[u.ID])
	}
	e.clock.Advance(identity.InvitationLifetime + time.Minute)
	if _, err := e.svc.InspectInvitation(ctx, oldToken); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("expired inspect: %v", err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, oldToken, newPassword); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("expired accept: %v", err)
	}
	if latest, _ := e.svc.LatestInvitations(ctx); latest[u.ID].State != identity.InvitationExpired {
		t.Fatalf("state = %q, want expired", latest[u.ID].State)
	}
	// Resending supersedes every earlier link, optionally to a corrected address.
	inv, newToken, err := e.svc.ResendInvitation(ctx, e.alice.ID, u.ID, "carol@example.org")
	if err != nil || inv.Email != "carol@example.org" || newToken == oldToken {
		t.Fatalf("resend = %+v, %v", inv, err)
	}
	_, thirdToken, err := e.svc.ResendInvitation(ctx, e.alice.ID, u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.InspectInvitation(ctx, newToken); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("superseded token still works: %v", err)
	}
	if p, err := e.svc.InspectInvitation(ctx, thirdToken); err != nil || p.Email != "carol@example.org" {
		t.Fatalf("latest token = %+v, %v", p, err)
	}
	if err := e.svc.CancelInvitation(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CancelInvitation(ctx, u.ID); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("second cancel: %v", err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, thirdToken, newPassword); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("canceled token accepted: %v", err)
	}
	info, _ := e.svc.GetUserByID(ctx, u.ID)
	latest, _ = e.svc.LatestInvitations(ctx)
	if info.State != identity.StatePending || latest[u.ID].State != identity.InvitationCanceled {
		t.Fatalf("after cancel: %+v %+v", info, latest[u.ID])
	}
}

func TestTemporaryPasswordYieldsRestrictedSessionUntilChanged(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	_, oldSecret, err := e.svc.CreateSession(ctx, e.bob.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	cred, credSecret, err := e.svc.CreateCredential(ctx, identity.NewCredential{UserID: e.bob.ID, Mode: identity.ModeEdit})
	if err != nil {
		t.Fatal(err)
	}
	temp, expires, err := e.svc.IssueTemporaryPassword(ctx, e.bob.ID)
	if err != nil || len(temp) != 20 || !expires.Equal(e.clock.Now().Add(identity.TemporaryPasswordLifetime)) {
		t.Fatalf("temporary password %q %v: %v", temp, expires, err)
	}
	if _, _, err := e.svc.ResolveSession(ctx, oldSecret); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("old session survived: %v", err)
	}
	if _, err := e.svc.Authenticate(ctx, "bob", credSecret); err != nil {
		t.Fatalf("floccus credential %d was revoked: %v", cred.ID, err)
	}
	if _, err := e.svc.VerifyPassword(ctx, "bob", goodPassword); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("old password still works: %v", err)
	}
	if _, err := e.svc.VerifyPassword(ctx, "bob", temp); err != nil {
		t.Fatalf("temporary password login: %v", err)
	}
	sess, secret, err := e.svc.CreateSession(ctx, e.bob.ID, "browser")
	if err != nil || !sess.Restricted || !sess.ExpiresAt.Equal(e.clock.Now().Add(identity.EnrollmentSessionTimeout)) {
		t.Fatalf("enrollment session = %+v, %v", sess, err)
	}
	if resolved, _, err := e.svc.ResolveSession(ctx, secret); err != nil || !resolved.Restricted {
		t.Fatalf("resolved = %+v, %v", resolved, err)
	}
	if _, _, err := e.svc.CompleteEnrollment(ctx, e.bob.ID, sess.ID, temp); !errors.Is(err, identity.ErrSamePassword) {
		t.Fatalf("reuse of temporary password: %v", err)
	}
	if _, _, err := e.svc.CompleteEnrollment(ctx, e.bob.ID, sess.ID, "short"); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("short password: %v", err)
	}
	fresh, freshSecret, err := e.svc.CompleteEnrollment(ctx, e.bob.ID, sess.ID, newPassword)
	if err != nil || fresh.Restricted || fresh.ID == sess.ID || fresh.Label != "browser" {
		t.Fatalf("complete = %+v, %v", fresh, err)
	}
	if _, _, err := e.svc.ResolveSession(ctx, secret); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("restricted session survived: %v", err)
	}
	if got, _, err := e.svc.ResolveSession(ctx, freshSecret); err != nil || got.Restricted {
		t.Fatalf("fresh session = %+v, %v", got, err)
	}
	if info, _ := e.svc.GetUserByID(ctx, e.bob.ID); info.PasswordChangeRequired || !info.PasswordExpiresAt.IsZero() {
		t.Fatalf("requirement not cleared: %+v", info)
	}
	if _, err := e.svc.VerifyPassword(ctx, "bob", newPassword); err != nil {
		t.Fatalf("new password: %v", err)
	}
	if next, _, err := e.svc.CreateSession(ctx, e.bob.ID, ""); err != nil || next.Restricted {
		t.Fatalf("later session = %+v, %v", next, err)
	}
	if _, _, err := e.svc.CompleteEnrollment(ctx, e.bob.ID, fresh.ID, "yet another passphrase"); !errors.Is(err, identity.ErrNotRestricted) {
		t.Fatalf("enrollment from an ordinary session: %v", err)
	}
}

func TestTemporaryPasswordExpiresAndExistingAccountsAreNotForced(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	if sess, _, err := e.svc.CreateSession(ctx, e.alice.ID, ""); err != nil || sess.Restricted {
		t.Fatalf("existing account session = %+v, %v", sess, err)
	}
	temp, _, err := e.svc.IssueTemporaryPassword(ctx, e.bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(identity.TemporaryPasswordLifetime)
	if _, err := e.svc.VerifyPassword(ctx, "bob", temp); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("expired temporary password: %v", err)
	}
	// An administrator-chosen password replaces the outstanding temporary one.
	if err := e.svc.ResetPassword(ctx, e.bob.ID, goodPassword); err != nil {
		t.Fatal(err)
	}
	if sess, _, err := e.svc.CreateSession(ctx, e.bob.ID, ""); err != nil || sess.Restricted {
		t.Fatalf("after admin reset = %+v, %v", sess, err)
	}
}

func TestTemporaryPasswordActivatesPendingButNotSuspended(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	u, _, token := invite(t, e, "carol", "carol@example.com")
	if _, _, err := e.svc.IssueTemporaryPassword(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	info, _ := e.svc.GetUserByID(ctx, u.ID)
	if info.State != identity.StateActive || !info.PasswordChangeRequired || info.Email != "" {
		t.Fatalf("pending account after temp password = %+v", info)
	}
	if _, err := e.svc.AcceptInvitation(ctx, token, newPassword); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("invitation still open: %v", err)
	}
	if _, err := e.svc.UpdateUser(ctx, e.bob.ID, boolp(false), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.IssueTemporaryPassword(ctx, e.bob.ID); err != nil {
		t.Fatal(err)
	}
	if info, _ := e.svc.GetUserByID(ctx, e.bob.ID); info.State != identity.StateSuspended {
		t.Fatalf("suspended account state = %q", info.State)
	}
	if _, _, err := e.svc.IssueTemporaryPassword(ctx, 9999); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
	user, temp, _, err := e.svc.CreateTemporaryUser(ctx, "erin", "Erin", true)
	if err != nil || !user.Active {
		t.Fatalf("temporary user = %+v, %v", user, err)
	}
	if _, err := e.svc.VerifyPassword(ctx, "erin", temp); err != nil {
		t.Fatalf("temporary user login: %v", err)
	}
	if sess, _, err := e.svc.CreateSession(ctx, user.ID, ""); err != nil || !sess.Restricted {
		t.Fatalf("temporary user session = %+v, %v", sess, err)
	}
}

func TestUpdateProfileRenamesWithoutTouchingCredentials(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	cred, secret, err := e.svc.CreateCredential(ctx, identity.NewCredential{UserID: e.bob.ID, Mode: identity.ModeEdit})
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := e.svc.ActiveCredentialCount(ctx, e.bob.ID); n != 1 {
		t.Fatalf("active credentials = %d", n)
	}
	name, full := "robert", "Robert Example"
	info, err := e.svc.UpdateProfile(ctx, e.bob.ID, identity.ProfileUpdate{Username: &name, FullName: &full})
	if err != nil || info.ID != e.bob.ID || info.Username != "robert" || info.FullName != full {
		t.Fatalf("rename = %+v, %v", info, err)
	}
	// Floccus signs in with the login name: the same secret works with the new name only.
	if p, err := e.svc.Authenticate(ctx, "robert", secret); err != nil || p.CredentialID != cred.ID {
		t.Fatalf("new name = %+v, %v", p, err)
	}
	if _, err := e.svc.Authenticate(ctx, "bob", secret); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("old name still accepted: %v", err)
	}
	if _, err := e.svc.VerifyPassword(ctx, "robert", goodPassword); err != nil {
		t.Fatalf("password after rename: %v", err)
	}
	for _, collide := range []string{"alice", "ALICE", "Alice"} {
		if _, err := e.svc.UpdateProfile(ctx, e.bob.ID, identity.ProfileUpdate{Username: &collide}); !errors.Is(err, identity.ErrExists) {
			t.Errorf("rename to %q: %v", collide, err)
		}
	}
	caseOnly := "Robert"
	if info, err := e.svc.UpdateProfile(ctx, e.bob.ID, identity.ProfileUpdate{Username: &caseOnly}); err != nil || info.Username != "Robert" {
		t.Fatalf("case-only rename of self = %+v, %v", info, err)
	}
	for _, bad := range []string{"", " x", "a:b", strings.Repeat("x", 65)} {
		if _, err := e.svc.UpdateProfile(ctx, e.bob.ID, identity.ProfileUpdate{Username: &bad}); !errors.Is(err, identity.ErrInvalid) {
			t.Errorf("username %q: %v", bad, err)
		}
	}
	badName := "<script>"
	if _, err := e.svc.UpdateProfile(ctx, e.bob.ID, identity.ProfileUpdate{FullName: &badName}); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("full name %q: %v", badName, err)
	}
	if _, err := e.svc.UpdateProfile(ctx, e.bob.ID, identity.ProfileUpdate{}); !errors.Is(err, identity.ErrInvalid) {
		t.Errorf("empty update: %v", err)
	}
}

func TestConcurrentRenameToTheSameNameHasOneWinner(t *testing.T) {
	e := newFactorEnv(t)
	var wins, conflicts atomic.Int32
	var wg sync.WaitGroup
	for i, id := range []int64{e.alice.ID, e.bob.ID} {
		wg.Add(1)
		go func(i int, id int64) {
			defer wg.Done()
			name := []string{"shared", "SHARED"}[i]
			_, err := e.svc.UpdateProfile(context.Background(), id, identity.ProfileUpdate{Username: &name})
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, identity.ErrExists):
				conflicts.Add(1)
			default:
				t.Errorf("rename: %v", err)
			}
		}(i, id)
	}
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != 1 {
		t.Fatalf("wins=%d conflicts=%d", wins.Load(), conflicts.Load())
	}
}

func TestSearchUsersFilters(t *testing.T) {
	e := newFactorEnv(t)
	ctx := context.Background()
	invite(t, e, "carol", "carol@example.com")
	if _, err := e.svc.UpdateUser(ctx, e.bob.ID, boolp(false), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateUser(ctx, "root", goodPassword, true); err != nil {
		t.Fatal(err)
	}
	names := func(f identity.UserFilter) string {
		t.Helper()
		list, err := e.svc.SearchUsers(ctx, f, 50, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, u := range list {
			out = append(out, u.Username)
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		f    identity.UserFilter
		want string
	}{
		{identity.UserFilter{}, "alice,bob,carol,root"},
		{identity.UserFilter{State: identity.StatePending}, "carol"},
		{identity.UserFilter{State: identity.StateSuspended}, "bob"},
		{identity.UserFilter{State: identity.StateActive}, "alice,root"},
		{identity.UserFilter{Admin: boolp(true)}, "root"},
		{identity.UserFilter{Query: "EXAMPLE"}, "carol"},
		{identity.UserFilter{Query: "%"}, ""},
	}
	for _, c := range cases {
		if got := names(c.f); got != c.want {
			t.Errorf("filter %+v = %q, want %q", c.f, got, c.want)
		}
	}
	if _, err := e.svc.SearchUsers(ctx, identity.UserFilter{State: "bogus"}, 10, 0); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("bogus state: %v", err)
	}
}
