package cli

import (
	"context"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// hookSessionLedger answers the Read guard's questions from hooks.db. Each
// question opens the ledger read-only and closes it; a missing or locked
// ledger answers "not known".
type hookSessionLedger struct{ root string }

func (h hookSessionLedger) with(ctx context.Context, f func(*hookledger.Ledger)) {
	l, err := hookledger.OpenReadOnly(ctx, h.root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	f(l)
}

func (h hookSessionLedger) DeniedRead(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.DeniedRead(ctx, session, hash, time.Now().Add(-hookledger.SessionWindow))
		yes = err == nil && ok
	})
	return yes
}

func (h hookSessionLedger) Focus(ctx context.Context, session, pathKey string) (line int, ok bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		f, found, err := l.LastFocus(ctx, session, pathKey, time.Now().Add(-hookledger.FocusMaxAge))
		if err == nil && found {
			line, ok = f.Line, true
		}
	})
	return line, ok
}

func (h hookSessionLedger) NarrowedUnread(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.NarrowedUnread(ctx, session, hash)
		yes = err == nil && ok
	})
	return yes
}

func (h hookSessionLedger) WriteDenied(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.WriteDenied(ctx, session, hash)
		yes = err == nil && ok
	})
	return yes
}

// SearchesSinceGraph is how many searches the session made since its last
// GraphLume call; 0 when it is not known.
func (h hookSessionLedger) SearchesSinceGraph(ctx context.Context, session string) (n int) {
	h.with(ctx, func(l *hookledger.Ledger) {
		if c, err := l.SearchesSinceGraph(ctx, session, time.Now()); err == nil {
			n = c
		}
	})
	return n
}
