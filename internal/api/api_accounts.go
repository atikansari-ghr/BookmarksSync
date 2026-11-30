package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/atikansari-ghr/BookmarksSync/internal/identity"
	"github.com/atikansari-ghr/BookmarksSync/internal/server"
)

// Account administration (spec section 5): invitations, temporary passwords and
// administrator-only profile fields. Every route here is Admin and Recent.

// AccountAdmin is the identity surface for invitations, temporary passwords and
// profile fields. *identity.Service implements it.
type AccountAdmin interface {
	SearchUsers(context.Context, identity.UserFilter, int, int) ([]identity.UserInfo, error)
	LatestInvitations(context.Context) (map[int64]identity.Invitation, error)
	InviteUser(context.Context, int64, identity.NewInvitation) (identity.User, identity.Invitation, string, error)
	ResendInvitation(context.Context, int64, int64, string) (identity.Invitation, string, error)
	CancelInvitation(context.Context, int64) error
	RecordInvitationDelivery(context.Context, int64, bool) error
	CreateTemporaryUser(context.Context, string, string, bool) (identity.User, string, time.Time, error)
	IssueTemporaryPassword(context.Context, int64) (string, time.Time, error)
	UpdateProfile(context.Context, int64, identity.ProfileUpdate) (identity.UserInfo, error)
	ActiveCredentialCount(context.Context, int64) (int, error)
}

// InvitationMailer delivers invitation links. The notification service implements it.
type InvitationMailer interface {
	EmailConfigured() bool
	SendInvitation(ctx context.Context, destination, link string, expiresAt time.Time) error
}

const invitationSendTimeout = 20 * time.Second

func (a *API) accounts() (AccountAdmin, bool) {
	acc, ok := a.ids.(AccountAdmin)
	return acc, ok
}

func (a *API) mailer() InvitationMailer {
	m, _ := a.notifications.(InvitationMailer)
	if m == nil || !m.EmailConfigured() {
		return nil
	}
	return m
}

func invitationJSON(inv identity.Invitation) map[string]any {
	return map[string]any{"email": inv.Email, "state": inv.State, "delivery": inv.Delivery, "createdAt": inv.CreatedAt,
		"expiresAt": inv.ExpiresAt, "deliveryAt": timeOrNil(inv.DeliveryAt)}
}

func writeAccountError(w http.ResponseWriter, err error) { writeDomainError(w, err) }

// deliverInvitation mails the link synchronously so the administrator sees the real
// outcome, and records it. The token only ever appears in the link's fragment.
func (a *API) deliverInvitation(r *http.Request, acc AccountAdmin, m InvitationMailer, inv identity.Invitation, token string) identity.Invitation {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), invitationSendTimeout)
	defer cancel()
	link := a.system.PublicOrigin + "/auth/invite#token=" + token
	err := m.SendInvitation(ctx, inv.Email, link, inv.ExpiresAt)
	if err != nil {
		a.log.Warn("invitation delivery failed", "user_id", inv.UserID, "error_class", "smtp")
	}
	if recErr := acc.RecordInvitationDelivery(r.Context(), inv.ID, err == nil); recErr != nil {
		a.log.Warn("invitation delivery record failed", "user_id", inv.UserID, "error", recErr)
	}
	inv.Delivery, inv.DeliveryAt = identity.DeliverySent, a.now().UTC()
	if err != nil {
		inv.Delivery = identity.DeliveryFailed
	}
	return inv
}

// createAccount answers POST /api/v1/admin/users. method selects how the account
// gets its first password:
//   - "password" (default, the original behavior): the administrator chooses it;
//   - "temporary": the server generates one, shown once, that must be changed;
//   - "invitation": a pending account and an emailed single-use link. This requires
//     configured email and never falls back to another method silently.
func (a *API) createAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		FullName string `json:"fullName"`
		Password string `json:"password"`
		Admin    bool   `json:"isAdmin"`
		Method   string `json:"method"`
		Email    string `json:"email"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if !identity.ValidFullName(in.FullName) {
		server.WriteError(w, 400, "validation_failed", "full name is invalid")
		return
	}
	acc, hasAccounts := a.accounts()
	var (
		userID    int64
		extra     = map[string]any{}
		activity  = "user_created"
		createErr error
	)
	switch in.Method {
	case "", "password":
		if in.Email != "" {
			server.WriteError(w, 400, "validation_failed", "email is only used with method invitation")
			return
		}
		var u identity.User
		u, createErr = a.ids.CreateUser(r.Context(), in.Username, in.Password, in.Admin)
		if createErr == nil && in.FullName != "" && hasAccounts {
			name := in.FullName
			if _, err := acc.UpdateProfile(r.Context(), u.ID, identity.ProfileUpdate{FullName: &name}); err != nil {
				a.log.Warn("set full name after create failed", "user_id", u.ID, "error", err)
			}
		}
		userID = u.ID
	case "temporary":
		if !hasAccounts {
			server.WriteError(w, 501, "not_supported", "temporary passwords are unavailable")
			return
		}
		if in.Password != "" || in.Email != "" {
			server.WriteError(w, 400, "validation_failed", "a temporary password is generated by the server")
			return
		}
		u, password, expires, err := acc.CreateTemporaryUser(r.Context(), in.Username, in.FullName, in.Admin)
		createErr, userID = err, u.ID
		extra["temporaryPassword"] = password
		extra["temporaryPasswordExpiresAt"] = expires
	case "invitation":
		if !hasAccounts {
			server.WriteError(w, 501, "not_supported", "invitations are unavailable")
			return
		}
		if in.Password != "" {
			server.WriteError(w, 400, "validation_failed", "an invited user chooses their own password")
			return
		}
		m := a.mailer()
		if m == nil || a.system.PublicOrigin == "" {
			server.WriteError(w, 409, "email_not_configured", "configure email delivery first, or create the account with a temporary password")
			return
		}
		u, inv, token, err := acc.InviteUser(r.Context(), principalFrom(r).user.ID, identity.NewInvitation{Username: in.Username, FullName: in.FullName, Email: in.Email, Admin: in.Admin})
		createErr, userID, activity = err, u.ID, "user_invited"
		if err == nil {
			extra["invitation"] = invitationJSON(a.deliverInvitation(r, acc, m, inv, token))
		}
	default:
		server.WriteError(w, 400, "validation_failed", "method must be password, temporary or invitation")
		return
	}
	if createErr != nil {
		writeAccountError(w, createErr)
		return
	}
	a.recordAdminActivity(r, activity, "user", userID)
	info, err := a.ids.GetUserByID(r.Context(), userID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	out := userJSON(info)
	for k, v := range extra {
		out[k] = v
	}
	writeJSON(w, 201, out)
}

// listAccounts answers GET /api/v1/admin/users with optional q, role (admin|user)
// and state (active|pending|suspended) filters.
func (a *API) listAccounts(w http.ResponseWriter, r *http.Request) {
	page, e1 := queryInt(r, "page", 0)
	limit, e2 := queryInt(r, "limit", 50)
	if e1 != nil || e2 != nil || page < 0 || page > 1_000_000 || limit < 1 {
		server.WriteError(w, 400, "invalid_request", "invalid pagination")
		return
	}
	q := r.URL.Query()
	filter := identity.UserFilter{Query: strings.TrimSpace(q.Get("q")), State: identity.AccountState(q.Get("state"))}
	switch q.Get("role") {
	case "":
	case "admin", "user":
		admin := q.Get("role") == "admin"
		filter.Admin = &admin
	default:
		server.WriteError(w, 400, "invalid_request", "role must be admin or user")
		return
	}
	effective := min(limit, 200)
	offset := int(page * effective)
	var users []identity.UserInfo
	var err error
	invitations := map[int64]identity.Invitation{}
	if acc, ok := a.accounts(); ok {
		users, err = acc.SearchUsers(r.Context(), filter, int(effective+1), offset)
		if err == nil {
			invitations, err = acc.LatestInvitations(r.Context())
		}
	} else if filter == (identity.UserFilter{}) {
		users, err = a.ids.ListUsersPage(r.Context(), int(effective+1), offset)
	} else {
		server.WriteError(w, 400, "invalid_request", "filters are unavailable")
		return
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	stats, err := a.bm.Stats(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	hasMore := int64(len(users)) > effective
	if hasMore {
		users = users[:effective]
	}
	themeDefaults, err := a.ids.ListUserThemeDefaults(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	styleDefaults, err := a.ids.ListUserStyleDefaults(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		row := userJSON(u)
		st := stats[u.ID]
		conns, err := a.ids.ListCredentials(r.Context(), u.ID)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		activeConnections := 0
		for _, c := range conns {
			if !c.Revoked {
				activeConnections++
			}
		}
		row["bookmarkCount"] = st.Bookmarks
		row["folderCount"] = st.Folders
		row["storageBytes"] = st.StorageBytes
		row["connectionCount"] = activeConnections
		row["themeDefault"] = nil
		if theme, ok := themeDefaults[u.ID]; ok {
			row["themeDefault"] = theme
		}
		row["styleDefault"] = nil
		if style, ok := styleDefaults[u.ID]; ok {
			row["styleDefault"] = style
		}
		if inv, ok := invitations[u.ID]; ok {
			row["invitation"] = invitationJSON(inv)
		}
		out = append(out, row)
	}
	writeJSON(w, 200, map[string]any{"users": out, "page": page, "limit": effective, "hasMore": hasMore})
}

// serveAccountAdmin handles the per-account enrollment and profile routes.
func (a *API) serveAccountAdmin(w http.ResponseWriter, r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/admin/users/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || (parts[1] != "invitation" && parts[1] != "temporary-password" && parts[1] != "profile") {
		return false
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id <= 0 {
		writeDomainError(w, identity.ErrNotFound)
		return true
	}
	acc, ok := a.accounts()
	if !ok {
		server.WriteError(w, 501, "not_supported", "account enrollment is unavailable")
		return true
	}
	switch {
	case parts[1] == "invitation" && r.Method == http.MethodPost:
		var in struct {
			Email string `json:"email"`
		}
		if !decodeJSON(w, r, &in) {
			return true
		}
		m := a.mailer()
		if m == nil || a.system.PublicOrigin == "" {
			server.WriteError(w, 409, "email_not_configured", "configure email delivery first, or issue a temporary password")
			return true
		}
		inv, token, err := acc.ResendInvitation(r.Context(), principalFrom(r).user.ID, id, in.Email)
		if err != nil {
			writeAccountError(w, err)
			return true
		}
		a.recordAdminActivity(r, "invitation_resent", "user", id)
		writeJSON(w, 200, map[string]any{"invitation": invitationJSON(a.deliverInvitation(r, acc, m, inv, token))})
	case parts[1] == "invitation" && r.Method == http.MethodDelete:
		if err := acc.CancelInvitation(r.Context(), id); err != nil {
			writeAccountError(w, err)
			return true
		}
		a.recordAdminActivity(r, "invitation_canceled", "user", id)
		empty(w)
	case parts[1] == "temporary-password" && r.Method == http.MethodPost:
		password, expires, err := acc.IssueTemporaryPassword(r.Context(), id)
		if err != nil {
			writeAccountError(w, err)
			return true
		}
		a.recordAdminActivity(r, "temporary_password_issued", "user", id)
		a.queueUserNotification(id, "security")
		writeJSON(w, 200, map[string]any{"temporaryPassword": password, "expiresAt": expires})
	case parts[1] == "profile" && r.Method == http.MethodPatch:
		a.updateProfile(w, r, acc, id)
	default:
		return false
	}
	return true
}

// updateProfile renames an account or changes its full name. Floccus authenticates
// with the login name, so renaming an account that has active app credentials needs
// acknowledgeConnectionImpact: those Floccus profiles must be edited to the new name.
// Credentials themselves (ids, secrets, modes, shares) are kept, not rotated, and no
// alias for the old name is created.
func (a *API) updateProfile(w http.ResponseWriter, r *http.Request, acc AccountAdmin, id int64) {
	var in struct {
		Username    *string `json:"username"`
		FullName    *string `json:"fullName"`
		Acknowledge bool    `json:"acknowledgeConnectionImpact"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	before, err := a.ids.GetUserByID(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	renamed := in.Username != nil && *in.Username != before.Username
	connections := 0
	if renamed {
		if connections, err = acc.ActiveCredentialCount(r.Context(), id); err != nil {
			writeDomainError(w, err)
			return
		}
		if connections > 0 && !in.Acknowledge {
			writeJSON(w, 409, map[string]any{"error": map[string]any{"code": "rename_affects_connections",
				"message": "this account has Floccus connections that sign in with the current login name; confirm to rename"},
				"connectionCount": connections})
			return
		}
	}
	info, err := acc.UpdateProfile(r.Context(), id, identity.ProfileUpdate{Username: in.Username, FullName: in.FullName})
	if err != nil {
		writeAccountError(w, err)
		return
	}
	a.recordAdminActivity(r, "profile_updated", "user", id)
	if renamed {
		a.queueUserNotification(id, "security")
	}
	out := userJSON(info)
	if renamed && connections > 0 {
		out["connectionsNeedUpdate"] = connections
	}
	writeJSON(w, 200, out)
}
