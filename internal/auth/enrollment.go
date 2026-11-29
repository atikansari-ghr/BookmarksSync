package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

// EnrollmentStore is optional so password-only Identity adapters remain compatible.
// It redeems email invitations and replaces temporary passwords.
type EnrollmentStore interface {
	InspectInvitation(ctx context.Context, token string) (identity.InvitationPreview, error)
	AcceptInvitation(ctx context.Context, token, password string) (identity.User, error)
	CompleteEnrollment(ctx context.Context, userID, sessionID int64, newPassword string) (identity.Session, string, error)
}

// invitationLimits bound anonymous invitation lookups and redemptions per direct peer.
// Tokens carry 256 bits, so this only limits load and log noise.
var invitationLimits = Limits{MaxKeys: 10000, Window: time.Minute, UserFailures: 30, PeerFailures: 30}

func (h *Handler) registerEnrollment(r server.Registrar) {
	store, ok := h.ids.(EnrollmentStore)
	if !ok {
		return
	}
	h.enrollment = store
	h.invitationLimiter = NewLimiter(invitationLimits, h.now)
	// Invitation tokens travel only in POST bodies (the emailed link keeps them in the
	// URL fragment), so neither link scanners nor access logs can consume or record them.
	r.Handle("POST /api/v1/auth/invitation/inspect", noStore(http.HandlerFunc(h.inspectInvitation)))
	r.Handle("POST /api/v1/auth/invitation/accept", noStore(http.HandlerFunc(h.acceptInvitation)))
	r.Handle("POST /api/v1/auth/enrollment/password", h.RequireEnrollmentSession(http.HandlerFunc(h.completeEnrollment)))
}

func (h *Handler) countInvitation(w http.ResponseWriter, r *http.Request) bool {
	reservation, wait := h.invitationLimiter.Reserve("invitation", r.RemoteAddr)
	if reservation == nil {
		writeRateLimited(w, wait)
		return false
	}
	reservation.Fail()
	return true
}

func writeInvitationInvalid(w http.ResponseWriter) {
	server.WriteError(w, http.StatusNotFound, "invitation_invalid", "this invitation link is invalid, expired or already used")
}

func (h *Handler) inspectInvitation(w http.ResponseWriter, r *http.Request) {
	if !h.sameOrigin(r) {
		server.WriteError(w, http.StatusForbidden, "origin_rejected", "cross-origin request rejected")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !decodeBody(w, r, &req) || !h.countInvitation(w, r) {
		return
	}
	p, err := h.enrollment.InspectInvitation(r.Context(), req.Token)
	if err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			writeInvitationInvalid(w)
			return
		}
		h.internal(w, "inspect invitation", err)
		return
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"username": p.Username, "fullName": p.FullName, "email": p.Email, "expiresAt": p.ExpiresAt})
}

func (h *Handler) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	if !h.sameOrigin(r) {
		server.WriteError(w, http.StatusForbidden, "origin_rejected", "cross-origin request rejected")
		return
	}
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeBody(w, r, &req) || !h.countInvitation(w, r) {
		return
	}
	user, err := h.enrollment.AcceptInvitation(r.Context(), req.Token, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrNotFound):
			writeInvitationInvalid(w)
		case errors.Is(err, identity.ErrInvalid):
			server.WriteError(w, http.StatusBadRequest, "validation_failed", "password must be 12-1024 bytes")
		default:
			h.internal(w, "accept invitation", err)
		}
		return
	}
	h.log.Info("auth invitation accepted", "user_id", user.ID, "peer", peerKey(r.RemoteAddr))
	h.securityChanged(user.ID)
	// The new account has no second factor yet, so redemption signs the user in.
	h.issueSession(w, r, user, "auth login succeeded")
}

func (h *Handler) completeEnrollment(w http.ResponseWriter, r *http.Request) {
	st := state(r)
	var req struct {
		NewPassword string `json:"newPassword"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	sess, secret, err := h.enrollment.CompleteEnrollment(r.Context(), st.user.ID, st.sess.ID, req.NewPassword)
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrSamePassword):
			server.WriteError(w, http.StatusBadRequest, "same_password", "choose a password different from the temporary one")
		case errors.Is(err, identity.ErrInvalid):
			server.WriteError(w, http.StatusBadRequest, "validation_failed", "password must be 12-1024 bytes")
		case errors.Is(err, identity.ErrNotRestricted):
			server.WriteError(w, http.StatusConflict, "enrollment_not_required", "this session has no temporary password to replace")
		case errors.Is(err, identity.ErrUnauthorized):
			h.clearCookie(w)
			server.WriteError(w, http.StatusUnauthorized, "unauthenticated", "sign-in required")
		default:
			h.internal(w, "complete enrollment", err)
		}
		return
	}
	h.log.Info("auth temporary password replaced", "user_id", st.user.ID, "session_id", sess.ID)
	h.securityChanged(st.user.ID)
	h.setCookie(w, sess, secret)
	server.WriteJSON(w, http.StatusOK, toState(st.user, sess, secret))
}
