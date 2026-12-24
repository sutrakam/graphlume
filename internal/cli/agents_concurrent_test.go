package cli

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// TestFourAgentsShareTheStores: four agents, each opening the files for
// itself as separate servers do, write and read the notes (agent_notes), the
// savings events (telemetry_events) and the locks (agent_locks) at once. No
// call fails, SQLITE_BUSY included, and no write is lost.
func TestFourAgentsShareTheStores(t *testing.T) {
	isolateHome(t)
	root := hookProject(t)
	g := &Global{cfg: config.Config{RepoRoot: root}}
	const agents, rounds = 4, 11
	ctx, since := context.Background(), time.Now().Add(-time.Minute)
	scope := sharedstore.LockScopeOf(root)
	var wg sync.WaitGroup
	for a := range agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			step := func(what string, err error) {
				if err != nil {
					t.Errorf("agent %d: %s: %v", a, what, err)
				}
			}
			for i := range rounds {
				word := fmt.Sprintf("agent%dround%d", a, i)
				step("write a note", withWritableNotes(ctx, g.DBPath(), func(reg *registry.Registry) error {
					run, err := reg.CurrentRun(ctx)
					if err != nil {
						return err
					}
					_, err = reg.AddAgentNote(ctx, run.ID, registry.NewNote{Path: "billing/charge.go", Text: word, Session: word})
					return err
				}))
				step("search the notes", withNotes(ctx, g, func(reg *registry.Registry, runID int64) error {
					_, _, err := reg.SearchAgentNotes(ctx, runID, registry.NoteSearch{Limit: 5})
					return err
				}))

				step("write an event", hookledger.RecordEvent(ctx, root, hookledger.Event{Time: time.Now(), Source: hookledger.SourceReadSymbol, Shown: 1}))
				l, err := hookledger.OpenReadOnly(ctx, root)
				step("open the events", err)
				if err == nil {
					_, err = l.EventsSince(ctx, since)
					step("read the events", err)
					step("close the events", l.Close())
				}

				step("lock and release", withLocks(ctx, scope, func(l *sharedstore.Locks) error {
					held, _, err := l.Acquire(ctx, sharedstore.LockRequest{Targets: []sharedstore.LockTarget{{Path: word}}, Worktree: word}, time.Now())
					if err != nil {
						return err
					}
					if i%2 == 1 {
						_, err = l.Release(ctx, held[0].ID, time.Now())
					}
					return err
				}))
				_, err = sharedstore.LiveLocks(ctx, scope.Common, time.Now())
				step("read the locks", err)
			}
		}()
	}
	wg.Wait()

	l, err := hookledger.OpenReadOnly(ctx, root)
	must(t, err)
	defer func() { _ = l.Close() }()
	if events, err := l.EventsSince(ctx, since); err != nil || len(events) != agents*rounds {
		t.Errorf("%d events of %d were kept, %v", len(events), agents*rounds, err)
	}
	if live, err := sharedstore.LiveLocks(ctx, scope.Common, time.Now()); err != nil || len(live) != agents*(rounds/2+1) {
		t.Errorf("%d locks are live, want %d, %v", len(live), agents*(rounds/2+1), err)
	}
	must(t, withNotes(ctx, g, func(reg *registry.Registry, runID int64) error {
		notes, _, err := reg.SearchAgentNotes(ctx, runID, registry.NoteSearch{Limit: 100})
		if len(notes) != registry.MaxAgentNotesPerSymbol {
			t.Errorf("%d notes are kept, want the newest %d", len(notes), registry.MaxAgentNotesPerSymbol)
		}
		return err
	}))
}
