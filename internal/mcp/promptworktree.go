package mcp

import (
	"context"
	"fmt"
	"sync"
	"time"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
)

// groundingTree is the working tree's changed files as prompt grounding
// lists them, read with `git status` beside the index lookup rather than
// ahead of it.
//
// THE COST, MEASURED. On a 17,700-file repository the status took 70-180 ms
// and a second process for HEAD 30-50 ms, under load. Grounding ran both
// before its lookup, inside the same 200 ms budget, so 75 of 200 prompts fell
// back ungrounded, and a status cut off at its share of the budget never
// listed a changed file at all. HEAD is now read from the git directory
// (Server.headSHA), the status runs while the lookup does, and a status that
// outlasts the call goes on, bounded by groundingTreeReadLimit, so the next
// call lists what it found and says how old the list is.
//
// One read runs at a time per server; scoped views share it.
type groundingTree struct {
	root string
	read func(ctx context.Context, root string) ([]string, error)

	mu sync.Mutex
	// pending is closed when the read in flight ends; nil when none runs.
	pending chan struct{}
	// have says the last read succeeded, and files is what it listed. A
	// failed read leaves no list rather than an older one.
	have   bool
	files  []string
	readAt time.Time // when the last finished read began
}

// groundingTreeReadLimit bounds one status read, which may outlast the call
// that started it.
const groundingTreeReadLimit = 5 * time.Second

func newGroundingTree(root string) *groundingTree {
	return &groundingTree{root: root, read: acquiregit.TrackedChanges}
}

// begin starts a read unless one is running, and returns a channel closed
// when the running read ends.
func (t *groundingTree) begin() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending != nil {
		return t.pending
	}
	done := make(chan struct{})
	t.pending = done
	started := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), groundingTreeReadLimit)
		defer cancel()
		files, err := t.read(ctx, t.root)
		t.mu.Lock()
		t.have, t.files, t.readAt = err == nil, files, started
		if err != nil {
			t.files = nil
		}
		t.pending = nil
		t.mu.Unlock()
		close(done)
	}()
	return done
}

// changes waits for the read done until waitUntil or until ctx ends, and
// returns the files the last finished read found. When that read began
// before since, the call's start, the note says how old the list is.
func (t *groundingTree) changes(ctx context.Context, done <-chan struct{}, since, waitUntil time.Time) ([]string, string) {
	timer := time.NewTimer(time.Until(waitUntil))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.have {
		return nil, ""
	}
	files := append([]string(nil), t.files...)
	if t.readAt.Before(since) {
		age := time.Since(t.readAt).Round(100 * time.Millisecond)
		return files, fmt.Sprintf("[Uncommitted files as git status listed them %s ago; "+
			"this call's read did not finish inside the grounding budget]", age)
	}
	return files, ""
}
