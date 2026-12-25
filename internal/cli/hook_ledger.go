package cli

import (
	"context"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// hookSessionLedger answers the Read guard's questions from hooks.db. The
// ledger is opened for the first question and kept for the rest of the call,
// so a decision that asks two questions opens SQLite once, not twice; close
// lets it go. Opening it moves in what earlier hook calls spooled, which is
// why it is opened writable. A missing or locked ledger answers "not known".
type hookSessionLedger struct {
	root string

	mu     sync.Mutex
	l      *hookledger.Ledger
	failed bool
}

func (h *hookSessionLedger) with(ctx context.Context, f func(*hookledger.Ledger)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.l == nil && !h.failed {
		l, err := hookledger.Open(ctx, h.root)
		if err != nil {
			h.failed = true
			return
		}
		h.l = l
	}
	if h.l != nil {
		f(h.l)
	}
}

// close lets the ledger go, if a question opened it.
func (h *hookSessionLedger) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.l != nil {
		_ = h.l.Close()
		h.l = nil
	}
}

func (h *hookSessionLedger) DeniedRead(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.DeniedRead(ctx, session, hash, time.Now().Add(-hookledger.SessionWindow))
		yes = err == nil && ok
	})
	return yes
}

func (h *hookSessionLedger) Focus(ctx context.Context, session, pathKey string) (line int, ok bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		f, found, err := l.LastFocus(ctx, session, pathKey, time.Now().Add(-hookledger.FocusMaxAge))
		if err == nil && found {
			line, ok = f.Line, true
		}
	})
	return line, ok
}

func (h *hookSessionLedger) NarrowedUnread(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.NarrowedUnread(ctx, session, hash)
		yes = err == nil && ok
	})
	return yes
}

func (h *hookSessionLedger) WriteDenied(ctx context.Context, session, hash string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		ok, err := l.WriteDenied(ctx, session, hash)
		yes = err == nil && ok
	})
	return yes
}

func (h *hookSessionLedger) Shown(ctx context.Context, session, hash string, offset, limit int) (contentHash string, bytes int64, ok bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		c, n, found, err := l.Shown(ctx, session, hash, offset, limit, time.Now().Add(-hookledger.ShownMaxAge))
		if err == nil && found {
			contentHash, bytes, ok = c, n, true
		}
	})
	return contentHash, bytes, ok
}

// SearchExplained is whether the session was given the index's answer to a
// search since its context was last compacted.
func (h *hookSessionLedger) SearchExplained(ctx context.Context, session string) (yes bool) {
	h.with(ctx, func(l *hookledger.Ledger) {
		since := time.Now().Add(-hookledger.SessionWindow)
		if at := hookledger.ForgotAt(session); at.After(since) {
			since = at
		}
		ok, err := l.SearchAnswered(ctx, session, since)
		yes = err == nil && ok
	})
	return yes
}

// SearchesSinceGraph is how many searches the session made since its last
// GraphLume call; 0 when it is not known.
func (h *hookSessionLedger) SearchesSinceGraph(ctx context.Context, session string) (n int) {
	h.with(ctx, func(l *hookledger.Ledger) {
		if c, err := l.SearchesSinceGraph(ctx, session, time.Now()); err == nil {
			n = c
		}
	})
	return n
}
