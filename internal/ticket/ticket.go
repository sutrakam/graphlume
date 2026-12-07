// Package ticket orders the processes waiting for one lock file.
//
// Each waiter holds a ticket: a file in <lock>.waiters whose name carries its
// priority, when it started waiting, and its pid, and which it holds a lock
// on while it waits. The lock on the ticket is how others know the waiter is
// alive: if a ticket's lock can be taken, its owner died and the ticket is
// removed. Only the head ticket tries the real lock, so the lock goes to the
// waiters in priority order with aging instead of to whoever polls first.
package ticket

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

// Queue is the waiters of one lock file.
type Queue struct {
	Lock  string        // the lock file the tickets queue for
	Aging time.Duration // a waiter gains one priority level per Aging waited
}

func (q Queue) dir() string { return q.Lock + ".waiters" }

var seq atomic.Int64

// Ticket is one waiter's place.
type Ticket struct {
	path string
	hold *lockfile.Lock
}

// Name is the ticket's file name.
func (t *Ticket) Name() string { return filepath.Base(t.path) }

// Leave gives the place up.
func (t *Ticket) Leave() {
	if t == nil || t.hold == nil {
		return
	}
	_ = os.Remove(t.path)
	_ = t.hold.Unlock()
	t.hold = nil
}

// Enter takes a place at prio.
func (q Queue) Enter(prio int) (*Ticket, error) {
	if err := os.MkdirAll(q.dir(), 0o700); err != nil {
		return nil, fmt.Errorf("ticket: %w", err)
	}
	name := fmt.Sprintf("%d-%d-%d-%d.ticket", prio, time.Now().UnixNano(), os.Getpid(), seq.Add(1))
	p := filepath.Join(q.dir(), name)
	// Lock the file under a name live() ignores, then rename it into place:
	// the lock follows the inode, so a ticket is never visible unlocked, where
	// another waiter's liveness probe would take it for dead (and delete it,
	// or make this TryLock fail with ErrLocked).
	tmp := p + ".new"
	hold, err := lockfile.TryLock(tmp)
	if err != nil {
		return nil, fmt.Errorf("ticket: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		_ = hold.Unlock()
		return nil, fmt.Errorf("ticket: %w", err)
	}
	return &Ticket{path: p, hold: hold}, nil
}

type entry struct {
	name string
	prio int
	at   time.Time
}

func parse(name string) (entry, bool) {
	if !strings.HasSuffix(name, ".ticket") {
		return entry{}, false
	}
	f := strings.Split(strings.TrimSuffix(name, ".ticket"), "-")
	if len(f) != 4 {
		return entry{}, false
	}
	prio, err1 := strconv.Atoi(f[0])
	ns, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil {
		return entry{}, false
	}
	return entry{name: name, prio: prio, at: time.Unix(0, ns)}, true
}

// live lists the live tickets, removing dead ones. own, when set, is a ticket
// this caller holds and need not probe.
func (q Queue) live(own *Ticket) ([]entry, error) {
	des, err := os.ReadDir(q.dir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []entry
	for _, de := range des {
		e, ok := parse(de.Name())
		if !ok {
			continue
		}
		if own == nil || e.name != own.Name() {
			p := filepath.Join(q.dir(), e.name)
			// The probe never creates the ticket: TryLock would recreate
			// one its owner removed (Leave) since the ReadDir, leaving a
			// stray file. A ticket gone by now, or being deleted (Windows
			// refuses to open a delete-pending file), is not waiting.
			probe, err := lockfile.TryLockExisting(p)
			if err == nil {
				// Nobody holds it: its waiter is gone.
				_ = os.Remove(p)
				_ = probe.Unlock()
				continue
			}
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		out = append(out, e)
	}
	now := time.Now()
	sort.Slice(out, func(i, j int) bool {
		ei, ej := q.effective(out[i], now), q.effective(out[j], now)
		if ei != ej {
			return ei < ej
		}
		return out[i].at.Before(out[j].at)
	})
	return out, nil
}

func (q Queue) effective(e entry, now time.Time) int {
	if q.Aging <= 0 {
		return e.prio
	}
	return e.prio - int(now.Sub(e.at)/q.Aging)
}

// Head is the name of the ticket that goes next, "" when none waits.
func (q Queue) Head() (string, error) {
	l, err := q.live(nil)
	if err != nil || len(l) == 0 {
		return "", err
	}
	return l[0].name, nil
}

// ShouldYield reports whether anyone waits; a holder checks it between steps
// and, when true, releases the lock and calls Acquire again.
func (q Queue) ShouldYield() bool {
	l, err := q.live(nil)
	return err == nil && len(l) > 0
}

// pollEvery is how often a waiter looks again.
const pollEvery = 10 * time.Millisecond

// Acquire waits its turn at prio, then takes the lock.
func (q Queue) Acquire(ctx context.Context, prio int) (*lockfile.Lock, error) {
	t, err := q.Enter(prio)
	if err != nil {
		return nil, err
	}
	defer t.Leave()
	for {
		l, err := q.live(t)
		if err != nil {
			return nil, err
		}
		if len(l) > 0 && l[0].name == t.Name() {
			if lk, err := lockfile.TryLock(q.Lock); err == nil {
				return lk, nil
			} else if !errors.Is(err, lockfile.ErrLocked) {
				return nil, err
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}
