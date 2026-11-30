package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Account enrollment and administrator-managed profile fields (spec section 5).
//
// A pending account is created by an email invitation and is always inactive
// (enforced by a CHECK constraint), so every existing active-user guard refuses it
// sessions, API tokens, app credentials and shares. Redeeming the invitation sets the
// password and activates it. A temporary password activates a pending account
// directly, or replaces the password of an existing one; until it is changed every
// sign-in yields only a restricted enrollment session.

const (
	// InvitationLifetime is how long an emailed invitation link can be redeemed.
	InvitationLifetime = 48 * time.Hour
	// TemporaryPasswordLifetime is how long a temporary password can sign in.
	TemporaryPasswordLifetime = 48 * time.Hour

	maxFullNameRunes = 100
	maxEmailBytes    = 254
	invitationPrefix = "bmi1"
	// pendingPasswordHash is not an Argon2id encoding, so it can never verify.
	pendingPasswordHash = "!pending"
	tempPasswordLen     = 20
	// tempPasswordAlphabet omits look-alike characters (0/O, 1/l/I).
	tempPasswordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var (
	// ErrPending refuses an operation that needs an account which has set a password.
	ErrPending = errors.New("account has not been activated")
	// ErrNotPending refuses an invitation operation on an account that is not pending.
	ErrNotPending = errors.New("account is not pending")
	// ErrNotRestricted refuses enrollment completion from an ordinary session.
	ErrNotRestricted = errors.New("no temporary password to replace")
	// ErrSamePassword refuses replacing a temporary password with itself.
	ErrSamePassword = errors.New("the new password must differ from the temporary password")
)

// AccountState is the lifecycle state shown to administrators.
type AccountState string

const (
	StateActive    AccountState = "active"
	StatePending   AccountState = "pending"
	StateSuspended AccountState = "suspended"
)

func accountState(active, pending bool) AccountState {
	switch {
	case pending:
		return StatePending
	case active:
		return StateActive
	default:
		return StateSuspended
	}
}

// InvitationState is an invitation's lifecycle state; "expired" is derived.
type InvitationState string

const (
	InvitationOpen       InvitationState = "open"
	InvitationExpired    InvitationState = "expired"
	InvitationAccepted   InvitationState = "accepted"
	InvitationSuperseded InvitationState = "superseded"
	InvitationCanceled   InvitationState = "canceled"
)

// Delivery is the honest result of handing an invitation to the mail server.
type Delivery string

const (
	DeliveryPending Delivery = "pending"
	DeliverySent    Delivery = "sent"
	DeliveryFailed  Delivery = "failed"
)

// Invitation is the non-secret metadata of an invitation.
type Invitation struct {
	ID         int64
	UserID     int64
	Email      string
	State      InvitationState
	Delivery   Delivery
	CreatedAt  time.Time
	ExpiresAt  time.Time
	DeliveryAt time.Time // zero until a delivery attempt finished
}

// NewInvitation describes an invited account.
type NewInvitation struct {
	Username string
	FullName string
	Email    string
	Admin    bool
}

// InvitationPreview is what the redemption page may show to the token holder.
type InvitationPreview struct {
	Username  string
	FullName  string
	Email     string
	ExpiresAt time.Time
}

// ProfileUpdate changes administrator-managed profile fields; nil leaves a field.
type ProfileUpdate struct {
	Username *string
	FullName *string
}

func validFullName(name string) bool {
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxFullNameRunes || strings.TrimSpace(name) != name {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == '<' || r == '>' {
			return false
		}
	}
	return true
}

// normalizeEmail accepts one bare address (no display name) and lower-cases the
// domain. Accepting it does not verify it: only redeeming an invitation does.
func normalizeEmail(raw string) (string, error) {
	if raw == "" || len(raw) > maxEmailBytes || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "<>\" ,;") {
		return "", fmt.Errorf("%w: email address is invalid", ErrInvalid)
	}
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Name != "" || a.Address != raw {
		return "", fmt.Errorf("%w: email address is invalid", ErrInvalid)
	}
	at := strings.LastIndexByte(raw, '@')
	if at < 1 || at == len(raw)-1 || !strings.Contains(raw[at+1:], ".") {
		return "", fmt.Errorf("%w: email address is invalid", ErrInvalid)
	}
	return raw[:at] + "@" + strings.ToLower(raw[at+1:]), nil
}

func usernameError() error {
	return fmt.Errorf("%w: username must be 1-%d characters, without ':' control characters or surrounding space", ErrInvalid, maxUsernameRunes)
}

// newInvitationToken returns a token "bmi1.<43 base64url chars>" and its stored hash.
func newInvitationToken() (string, string, error) {
	random, err := newOpaqueSecret()
	if err != nil {
		return "", "", err
	}
	return invitationPrefix + "." + random, hashSecret(random), nil
}

// invitationTokenHash parses a presented token. A malformed token still yields a hash
// (of nothing useful) so lookups take the same path.
func invitationTokenHash(token string) (string, bool) {
	rest, ok := strings.CutPrefix(token, invitationPrefix+".")
	if !ok || len(rest) != 43 {
		return zeroHash, false
	}
	for _, c := range rest {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return zeroHash, false
		}
	}
	return hashSecret(rest), true
}

func generateTemporaryPassword() (string, error) {
	var b strings.Builder
	max := big.NewInt(int64(len(tempPasswordAlphabet)))
	for i := 0; i < tempPasswordLen; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(tempPasswordAlphabet[n.Int64()])
	}
	return b.String(), nil
}

// insertInvitationTx closes any open invitation of userID as superseded and stores a
// new one, returning it and its plaintext token (shown to nobody: it is only mailed).
func (s *Service) insertInvitationTx(ctx context.Context, tx *sql.Tx, actorID, userID int64, email string) (Invitation, string, error) {
	token, hash, err := newInvitationToken()
	if err != nil {
		return Invitation{}, "", err
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `UPDATE user_invitations SET state = 'superseded', closed_at = ? WHERE user_id = ? AND state = 'open'`,
		now.UnixMilli(), userID); err != nil {
		return Invitation{}, "", err
	}
	inv := Invitation{UserID: userID, Email: email, State: InvitationOpen, Delivery: DeliveryPending,
		CreatedAt: msTime(now), ExpiresAt: msTime(now.Add(InvitationLifetime))}
	res, err := tx.ExecContext(ctx, `INSERT INTO user_invitations(user_id, email, token_hash, created_by, created_at, expires_at) VALUES (?,?,?,?,?,?)`,
		userID, email, hash, nullID(actorID), now.UnixMilli(), inv.ExpiresAt.UnixMilli())
	if err != nil {
		return Invitation{}, "", err
	}
	inv.ID, _ = res.LastInsertId()
	return inv, token, nil
}

// InviteUser creates a pending account and its first invitation. The returned token
// must only be delivered by email; it is never shown to the administrator.
func (s *Service) InviteUser(ctx context.Context, actorID int64, in NewInvitation) (User, Invitation, string, error) {
	if !validUsername(in.Username) {
		return User{}, Invitation{}, "", usernameError()
	}
	if !validFullName(in.FullName) {
		return User{}, Invitation{}, "", fmt.Errorf("%w: full name is invalid", ErrInvalid)
	}
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return User{}, Invitation{}, "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, Invitation{}, "", err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO users(username, password_hash, is_admin, active, pending, full_name, created_at) VALUES (?, ?, ?, 0, 1, ?, ?)`,
		in.Username, pendingPasswordHash, b2i(in.Admin), in.FullName, s.now().UnixMilli())
	if err != nil {
		if isUnique(err) {
			return User{}, Invitation{}, "", fmt.Errorf("%w: user %q", ErrExists, in.Username)
		}
		return User{}, Invitation{}, "", err
	}
	id, _ := res.LastInsertId()
	inv, token, err := s.insertInvitationTx(ctx, tx, actorID, id, email)
	if err != nil {
		return User{}, Invitation{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return User{}, Invitation{}, "", err
	}
	return User{ID: id, Username: in.Username, IsAdmin: in.Admin}, inv, token, nil
}

// requirePendingTx returns ErrNotFound for an unknown account and ErrNotPending for
// one that has already been activated.
func requirePendingTx(ctx context.Context, q querier, userID int64) error {
	var pending int
	err := q.QueryRowContext(ctx, `SELECT pending FROM users WHERE id = ?`, userID).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if pending != 1 {
		return ErrNotPending
	}
	return nil
}

// ResendInvitation supersedes every earlier invitation of a pending account (their
// links stop working) and creates a new one, optionally to a corrected address.
// email "" keeps the address of the latest invitation.
func (s *Service) ResendInvitation(ctx context.Context, actorID, userID int64, email string) (Invitation, string, error) {
	if email != "" {
		var err error
		if email, err = normalizeEmail(email); err != nil {
			return Invitation{}, "", err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invitation{}, "", err
	}
	defer tx.Rollback()
	if err := requirePendingTx(ctx, tx, userID); err != nil {
		return Invitation{}, "", err
	}
	if email == "" {
		err := tx.QueryRowContext(ctx, `SELECT email FROM user_invitations WHERE user_id = ? ORDER BY id DESC LIMIT 1`, userID).Scan(&email)
		if errors.Is(err, sql.ErrNoRows) {
			return Invitation{}, "", fmt.Errorf("%w: an email address is required", ErrInvalid)
		}
		if err != nil {
			return Invitation{}, "", err
		}
	}
	inv, token, err := s.insertInvitationTx(ctx, tx, actorID, userID, email)
	if err != nil {
		return Invitation{}, "", err
	}
	return inv, token, tx.Commit()
}

// CancelInvitation closes the open invitation of a pending account. The account stays
// pending (and inactive) until it is invited again or given a temporary password.
func (s *Service) CancelInvitation(ctx context.Context, userID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requirePendingTx(ctx, tx, userID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE user_invitations SET state = 'canceled', closed_at = ? WHERE user_id = ? AND state = 'open'`,
		s.now().UnixMilli(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// RecordInvitationDelivery stores the outcome of one delivery attempt.
func (s *Service) RecordInvitationDelivery(ctx context.Context, invitationID int64, sent bool) error {
	d := DeliveryFailed
	if sent {
		d = DeliverySent
	}
	res, err := s.db.ExecContext(ctx, `UPDATE user_invitations SET delivery = ?, delivery_at = ? WHERE id = ?`, string(d), s.now().UnixMilli(), invitationID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const invitationCols = `id, user_id, email, state, delivery, created_at, expires_at, delivery_at`

func (s *Service) scanInvitation(sc interface{ Scan(...any) error }) (Invitation, error) {
	var inv Invitation
	var state, delivery string
	var created, expires int64
	var deliveryAt sql.NullInt64
	if err := sc.Scan(&inv.ID, &inv.UserID, &inv.Email, &state, &delivery, &created, &expires, &deliveryAt); err != nil {
		return Invitation{}, err
	}
	inv.State, inv.Delivery = InvitationState(state), Delivery(delivery)
	inv.CreatedAt, inv.ExpiresAt = time.UnixMilli(created).UTC(), time.UnixMilli(expires).UTC()
	if deliveryAt.Valid {
		inv.DeliveryAt = time.UnixMilli(deliveryAt.Int64).UTC()
	}
	if inv.State == InvitationOpen && expires <= s.now().UnixMilli() {
		inv.State = InvitationExpired
	}
	return inv, nil
}

// LatestInvitations returns the newest invitation of every pending account, keyed by
// user id, for the administrator's account list.
func (s *Service) LatestInvitations(ctx context.Context) (map[int64]Invitation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+invitationCols+` FROM user_invitations
		WHERE id IN (SELECT MAX(i.id) FROM user_invitations i JOIN users u ON u.id = i.user_id WHERE u.pending = 1 GROUP BY i.user_id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Invitation{}
	for rows.Next() {
		inv, err := s.scanInvitation(rows)
		if err != nil {
			return nil, err
		}
		out[inv.UserID] = inv
	}
	return out, rows.Err()
}

// InspectInvitation reports what the redemption page may show. It never consumes or
// changes the invitation, so link scanners following a GET cannot use it up. Any
// unknown, malformed, expired, closed or already redeemed token is ErrNotFound.
func (s *Service) InspectInvitation(ctx context.Context, token string) (InvitationPreview, error) {
	hash, _ := invitationTokenHash(token)
	var p InvitationPreview
	var expires int64
	err := s.db.QueryRowContext(ctx, `SELECT u.username, u.full_name, i.email, i.expires_at
		FROM user_invitations i JOIN users u ON u.id = i.user_id
		WHERE i.token_hash = ? AND i.state = 'open' AND i.expires_at > ? AND u.pending = 1`, hash, s.now().UnixMilli()).
		Scan(&p.Username, &p.FullName, &p.Email, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return InvitationPreview{}, ErrNotFound
	}
	if err != nil {
		return InvitationPreview{}, err
	}
	p.ExpiresAt = time.UnixMilli(expires).UTC()
	return p, nil
}

// AcceptInvitation redeems an open invitation exactly once: it sets the password,
// activates the account and records the invited address as verified. Concurrent
// redemptions of the same token cannot both succeed.
func (s *Service) AcceptInvitation(ctx context.Context, token, password string) (User, error) {
	hash, wellFormed := invitationTokenHash(token)
	if err := validPassword(password); err != nil {
		return User{}, err
	}
	if !wellFormed {
		return User{}, ErrNotFound
	}
	pwHash, err := s.hashPassword(password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	now := s.now().UnixMilli()
	var invID, userID int64
	var email string
	err = tx.QueryRowContext(ctx, `UPDATE user_invitations SET state = 'accepted', closed_at = ?1
		WHERE token_hash = ?2 AND state = 'open' AND expires_at > ?1
		AND EXISTS (SELECT 1 FROM users u WHERE u.id = user_invitations.user_id AND u.pending = 1)
		RETURNING id, user_id, email`, now, hash).Scan(&invID, &userID, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, active = 1, pending = 0, email = ?, email_verified_at = ?,
		password_must_change = 0, password_expires_at = NULL WHERE id = ? AND pending = 1`, pwHash, email, now, userID); err != nil {
		return User{}, err
	}
	u, err := s.userByID(ctx, tx, userID)
	if err != nil {
		return User{}, err
	}
	return u, tx.Commit()
}

// IssueTemporaryPassword generates a temporary password, stores only its Argon2id
// hash and returns the plaintext once for the administrator to hand over. It
// activates a pending account (closing its open invitation); a suspended account
// stays suspended. Every web session, personal API token and pending second-factor
// flow of the user is revoked; Floccus app credentials are kept.
func (s *Service) IssueTemporaryPassword(ctx context.Context, userID int64) (string, time.Time, error) {
	password, err := generateTemporaryPassword()
	if err != nil {
		return "", time.Time{}, err
	}
	hash, err := s.hashPassword(password)
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	expires := msTime(now.Add(TemporaryPasswordLifetime))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, password_must_change = 1, password_expires_at = ?,
		active = CASE WHEN pending = 1 THEN 1 ELSE active END, pending = 0 WHERE id = ?`, hash, expires.UnixMilli(), userID)
	if err != nil {
		return "", time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", time.Time{}, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_invitations SET state = 'canceled', closed_at = ? WHERE user_id = ? AND state = 'open'`, now.UnixMilli(), userID); err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM auth_flows WHERE user_id = ? AND kind = ? AND consumed_at IS NULL`, userID, flowSecondFactor); err != nil {
		return "", time.Time{}, err
	}
	if err := s.revokeSessionsAndTokens(ctx, tx, userID); err != nil {
		return "", time.Time{}, err
	}
	if err := tx.Commit(); err != nil {
		return "", time.Time{}, err
	}
	return password, expires, nil
}

// CompleteEnrollment replaces a temporary password from the restricted enrollment
// session that sessionID names. In one transaction it clears the requirement, revokes
// that session and every other session and API token, and starts a fresh ordinary
// session whose secret is returned once.
func (s *Service) CompleteEnrollment(ctx context.Context, userID, sessionID int64, newPassword string) (Session, string, error) {
	if err := validPassword(newPassword); err != nil {
		return Session{}, "", err
	}
	var oldHash string
	var mustChange, restricted int
	err := s.db.QueryRowContext(ctx, `SELECT u.password_hash, u.password_must_change, ws.restricted
		FROM web_sessions ws JOIN users u ON u.id = ws.user_id
		WHERE ws.id = ?3 AND ws.user_id = ?4 AND `+liveSessionSQL,
		s.now().UnixMilli(), SessionIdleTimeout.Milliseconds(), sessionID, userID).Scan(&oldHash, &mustChange, &restricted)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, "", ErrUnauthorized
	}
	if err != nil {
		return Session{}, "", err
	}
	if mustChange != 1 || restricted != 1 {
		return Session{}, "", ErrNotRestricted
	}
	if verifyHash(oldHash, newPassword) {
		return Session{}, "", ErrSamePassword
	}
	hash, err := s.hashPassword(newPassword)
	if err != nil {
		return Session{}, "", err
	}
	secret, err := newOpaqueSecret()
	if err != nil {
		return Session{}, "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, "", err
	}
	defer tx.Rollback()
	now := s.now()
	var label string
	err = tx.QueryRowContext(ctx, `UPDATE web_sessions AS ws SET revoked_at = ?1
		WHERE ws.id = ?3 AND ws.user_id = ?4 AND ws.restricted = 1 AND `+liveSessionSQL+` RETURNING label`,
		now.UnixMilli(), SessionIdleTimeout.Milliseconds(), sessionID, userID).Scan(&label)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, "", ErrUnauthorized
	}
	if err != nil {
		return Session{}, "", err
	}
	res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, password_must_change = 0, password_expires_at = NULL
		WHERE id = ? AND active = 1 AND password_must_change = 1 AND password_hash = ?`, hash, userID, oldHash)
	if err != nil {
		return Session{}, "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Session{}, "", ErrNotRestricted // reset or suspended concurrently
	}
	if err := s.revokeSessionsAndTokens(ctx, tx, userID); err != nil {
		return Session{}, "", err
	}
	sess := Session{UserID: userID, Label: label, CreatedAt: msTime(now), LastSeenAt: msTime(now), AuthenticatedAt: msTime(now),
		ExpiresAt: msTime(now.Add(SessionAbsoluteTimeout))}
	err = tx.QueryRowContext(ctx, `INSERT INTO web_sessions(user_id, secret_hash, label, created_at, last_seen_at, authenticated_at, expires_at)
		VALUES (?1, ?2, ?3, ?4, ?4, ?4, ?5) RETURNING id`, userID, hashSecret(secret), label, now.UnixMilli(), sess.ExpiresAt.UnixMilli()).Scan(&sess.ID)
	if err != nil {
		return Session{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, "", err
	}
	return sess, secret, nil
}

// ActiveCredentialCount reports how many unrevoked Floccus app credentials a user has;
// renaming such an account requires updating the username in those Floccus profiles.
func (s *Service) ActiveCredentialCount(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM credentials WHERE user_id = ? AND revoked_at IS NULL`, userID).Scan(&n)
	return n, err
}

// UpdateProfile changes administrator-managed profile fields. The account id,
// bookmarks, shares, credentials (ids, secrets, modes), passkeys and OIDC links are
// untouched. Login names are unique without regard to case (the column collation),
// so a case-only collision or a concurrent rename to the same name is ErrExists.
func (s *Service) UpdateProfile(ctx context.Context, userID int64, up ProfileUpdate) (UserInfo, error) {
	if up.Username == nil && up.FullName == nil {
		return UserInfo{}, fmt.Errorf("%w: no profile fields given", ErrInvalid)
	}
	if up.Username != nil && !validUsername(*up.Username) {
		return UserInfo{}, usernameError()
	}
	if up.FullName != nil && !validFullName(*up.FullName) {
		return UserInfo{}, fmt.Errorf("%w: full name is invalid", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return UserInfo{}, err
	}
	defer tx.Rollback()
	if _, err := s.userByID(ctx, tx, userID); err != nil {
		return UserInfo{}, err
	}
	if up.Username != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET username = ? WHERE id = ?`, *up.Username, userID); err != nil {
			if isUnique(err) {
				return UserInfo{}, fmt.Errorf("%w: user %q", ErrExists, *up.Username)
			}
			return UserInfo{}, err
		}
	}
	if up.FullName != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET full_name = ? WHERE id = ?`, *up.FullName, userID); err != nil {
			return UserInfo{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return UserInfo{}, err
	}
	return s.GetUserByID(ctx, userID)
}

// UserFilter narrows the administrator's account list. Zero values match everything.
type UserFilter struct {
	Query string       // case-insensitive substring of login name, full name or email
	Admin *bool        // role
	State AccountState // lifecycle state
}

// SearchUsers returns at most limit matching users in stable id order (request
// limit+1 to learn whether another page exists).
func (s *Service) SearchUsers(ctx context.Context, f UserFilter, limit, offset int) ([]UserInfo, error) {
	if limit < 1 || limit > 201 || offset < 0 || offset > 200_000_000 || utf8.RuneCountInString(f.Query) > maxUsernameRunes*2 {
		return nil, fmt.Errorf("%w: invalid user page", ErrInvalid)
	}
	where := []string{"1=1"}
	args := []any{}
	if f.Query != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query) + "%"
		where = append(where, `(username LIKE ? ESCAPE '\' OR full_name LIKE ? ESCAPE '\' OR COALESCE(email, '') LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like)
	}
	if f.Admin != nil {
		where = append(where, "is_admin = ?")
		args = append(args, b2i(*f.Admin))
	}
	switch f.State {
	case "":
	case StatePending:
		where = append(where, "pending = 1")
	case StateActive:
		where = append(where, "active = 1")
	case StateSuspended:
		where = append(where, "active = 0 AND pending = 0")
	default:
		return nil, fmt.Errorf("%w: unknown account state", ErrInvalid)
	}
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, `SELECT `+userInfoCols+` FROM users WHERE `+strings.Join(where, " AND ")+` ORDER BY id LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserInfo{}
	for rows.Next() {
		u, err := scanUserInfo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CreateTemporaryUser creates an active account whose generated temporary password
// is returned once; the first sign-in yields only a restricted enrollment session.
func (s *Service) CreateTemporaryUser(ctx context.Context, username, fullName string, admin bool) (User, string, time.Time, error) {
	if !validUsername(username) {
		return User{}, "", time.Time{}, usernameError()
	}
	if !validFullName(fullName) {
		return User{}, "", time.Time{}, fmt.Errorf("%w: full name is invalid", ErrInvalid)
	}
	password, err := generateTemporaryPassword()
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	hash, err := s.hashPassword(password)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	now := s.now()
	expires := msTime(now.Add(TemporaryPasswordLifetime))
	res, err := s.db.ExecContext(ctx, `INSERT INTO users(username, password_hash, is_admin, active, full_name, password_must_change, password_expires_at, created_at)
		VALUES (?, ?, ?, 1, ?, 1, ?, ?)`, username, hash, b2i(admin), fullName, expires.UnixMilli(), now.UnixMilli())
	if err != nil {
		if isUnique(err) {
			return User{}, "", time.Time{}, fmt.Errorf("%w: user %q", ErrExists, username)
		}
		return User{}, "", time.Time{}, err
	}
	id, _ := res.LastInsertId()
	return User{ID: id, Username: username, IsAdmin: admin, Active: true}, password, expires, nil
}

// ValidFullName reports whether name is an acceptable full name (API pre-checks).
func ValidFullName(name string) bool { return validFullName(name) }

// SetProfilePhoto points an account at a stored photo (photoID "" removes it) and
// returns the photo id it replaced, so the caller can delete that file once no
// account references it.
func (s *Service) SetProfilePhoto(ctx context.Context, userID int64, photoID string) (string, error) {
	if photoID != "" && !validPhotoID(photoID) {
		return "", fmt.Errorf("%w: invalid photo id", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var old sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT photo_id FROM users WHERE id = ?`, userID).Scan(&old); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	var next any
	if photoID != "" {
		next = photoID
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET photo_id = ? WHERE id = ?`, next, userID); err != nil {
		if isUnique(err) {
			return "", fmt.Errorf("%w: photo id", ErrExists)
		}
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return old.String, nil
}

// ProfilePhotoOwner returns the account that currently uses photoID (ErrNotFound
// when none does, including for replaced photos).
func (s *Service) ProfilePhotoOwner(ctx context.Context, photoID string) (int64, error) {
	if !validPhotoID(photoID) {
		return 0, ErrNotFound
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE photo_id = ?`, photoID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func validPhotoID(v string) bool {
	return len(v) == 32 && strings.Trim(v, "0123456789abcdef") == ""
}
