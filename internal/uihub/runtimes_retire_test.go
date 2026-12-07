package uihub

import (
	"context"
	"errors"
	"testing"
	"time"
)

// waitFlight waits until a build for id is in flight.
func waitFlight(t *testing.T, r *Runtimes, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		_, ok := r.flights[id]
		r.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no build for %s started", id)
}

// A detach that lands while the project's runtime is being built must not
// leave that runtime cached, holding the index open.
func TestRuntimesRetireDuringABuildDoesNotKeepIt(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	f.gate = make(chan struct{})
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	type got struct {
		release func()
		err     error
	}
	done := make(chan got, 1)
	go func() {
		_, release, err := r.Acquire(context.Background(), Project{ID: "a"}, "")
		done <- got{release, err}
	}()
	waitFlight(t, r, "a")
	r.Retire("a")
	close(f.gate)
	g := <-done
	if g.err != nil {
		t.Fatalf("the request that started the build failed: %v", g.err)
	}
	if r.Open("a") {
		t.Error("a runtime built across a retire was cached")
	}
	g.release()
	if _, closed := f.counts("a"); closed != 1 {
		t.Errorf("closed %d, want the runtime closed at its last release", closed)
	}
}

// Hold is what a cleanup takes before deleting a project's files: it waits
// for a build in flight, closes it, and refuses new ones until released.
func TestRuntimesHoldWaitsForABuildAndRefusesNewOnes(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	f.gate = make(chan struct{})
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	served := make(chan func(), 1)
	go func() {
		_, release, err := r.Acquire(context.Background(), Project{ID: "a"}, "")
		if err != nil {
			served <- func() {}
			return
		}
		served <- release
	}()
	waitFlight(t, r, "a")

	held := make(chan func(), 1)
	go func() {
		unhold, err := r.Hold(context.Background(), "a")
		if err != nil {
			t.Error(err)
		}
		held <- unhold
	}()
	select {
	case <-held:
		t.Fatal("Hold returned while a build was in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(f.gate)
	release := <-served
	select {
	case <-held:
		t.Fatal("Hold returned while the built runtime was still serving")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	var unhold func()
	select {
	case unhold = <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("Hold did not return after the runtime was released")
	}
	if _, closed := f.counts("a"); closed != 1 {
		t.Errorf("closed %d, want 1 before Hold returned", closed)
	}
	if _, _, err := r.Acquire(context.Background(), Project{ID: "a"}, ""); !errors.Is(err, ErrHeld) {
		t.Errorf("Acquire during a hold: %v, want ErrHeld", err)
	}
	unhold()
	acquire(t, r, "a")()
}

func TestRuntimesHoldGivesUpWithItsContext(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	busy := acquire(t, r, "a")
	defer busy()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := r.Hold(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the context's", err)
	}
	// A hold that gave up does not stay in force.
	busy()
	acquire(t, r, "a")()
}
