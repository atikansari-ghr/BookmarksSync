package network

import (
	"context"
	"net/netip"
)

type connNoteKey struct{}

// ConnNote collects what the request pipeline learned about one request so the
// outermost recorder (security.Observe) can describe the connection after the
// response: how the gate resolved the client, which rule decided, and which account
// signed in. The recorder owns the note; inner layers only fill fields in.
type ConnNote struct {
	// Evaluated is true once the gate resolved an address and evaluated the policy.
	Evaluated bool
	Client    netip.Addr
	// ViaTrustedProxy is true when the client came from a trusted proxy's
	// X-Forwarded-For chain instead of the TCP peer.
	ViaTrustedProxy bool
	Allowed         bool
	Reason          string
	Rule            string
	Country         string
	// User is the account that authenticated the request, if any.
	User string
}

// WithConnNote returns a context carrying a fresh note and the note itself.
func WithConnNote(ctx context.Context) (context.Context, *ConnNote) {
	n := &ConnNote{}
	return context.WithValue(ctx, connNoteKey{}, n), n
}

func connNoteFrom(ctx context.Context) *ConnNote {
	n, _ := ctx.Value(connNoteKey{}).(*ConnNote)
	return n
}

// NoteUser records the authenticated account name for the connection view.
func NoteUser(ctx context.Context, username string) {
	if n := connNoteFrom(ctx); n != nil && username != "" {
		n.User = username
	}
}
