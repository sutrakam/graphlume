package sched

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestRunsByPriorityThenAge(t *testing.T) {
	q := New(time.Hour)
	var mu sync.Mutex
	var order []string
	gate := make(chan struct{})
	// The first job holds the worker so the next three queue up behind it.
	q.Submit("hold", 0, func(context.Context) { <-gate })
	time.Sleep(10 * time.Millisecond)
	for _, j := range []struct {
		key  string
		prio int
	}{{"idle", 3}, {"bg", 2}, {"agent", 0}} {
		key := j.key
		q.Submit(key, j.prio, func(context.Context) { mu.Lock(); order = append(order, key); mu.Unlock() })
	}
	close(gate)
	q.Close()
	if want := []string{"agent", "bg", "idle"}; len(order) != 3 || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
		t.Errorf("order = %v, want %v", order, want)
	}
}

func TestAgingLetsOldWorkOvertake(t *testing.T) {
	q := New(20 * time.Millisecond)
	var order []string
	var mu sync.Mutex
	gate := make(chan struct{})
	q.Submit("hold", 0, func(context.Context) { <-gate })
	q.Submit("old-idle", 3, func(context.Context) { mu.Lock(); order = append(order, "old-idle"); mu.Unlock() })
	time.Sleep(100 * time.Millisecond) // waited 5 aging periods: effective 3-5 = -2
	q.Submit("new-agent", 0, func(context.Context) { mu.Lock(); order = append(order, "new-agent"); mu.Unlock() })
	close(gate)
	q.Close()
	if len(order) != 2 || order[0] != "old-idle" {
		t.Errorf("order = %v, want old-idle first", order)
	}
}

func TestSameKeyCoalescesWhileQueued(t *testing.T) {
	q := New(time.Hour)
	gate := make(chan struct{})
	q.Submit("hold", 0, func(context.Context) { <-gate })
	runs := 0
	var dones []<-chan struct{}
	for i := 0; i < 5; i++ {
		dones = append(dones, q.Submit("check", 1, func(context.Context) { runs++ }))
	}
	close(gate)
	for _, d := range dones {
		<-d
	}
	q.Close()
	if runs != 1 {
		t.Errorf("five submissions of one queued key ran %d times, want 1", runs)
	}
}

func TestCloseCancelsTheRunningJob(t *testing.T) {
	q := New(time.Hour)
	started := make(chan struct{})
	q.Submit("long", 0, func(ctx context.Context) { close(started); <-ctx.Done() })
	<-started
	done := make(chan struct{})
	go func() { q.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel the running job")
	}
}
