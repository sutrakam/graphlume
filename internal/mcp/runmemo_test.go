package mcp

import (
	"context"
	"sync/atomic"
	"testing"
)

func TestRunMemoReadsOncePerContext(t *testing.T) {
	srv := newHandoffServer(t)
	var reads atomic.Int64
	srv.onRunRead = func() { reads.Add(1) }

	ctx := withRunMemo(context.Background())
	var first int64
	for i := 0; i < 3; i++ {
		id, _, err := srv.currentRun(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = id
		} else if id != first {
			t.Fatalf("read %d returned run %d, the first returned %d", i+1, id, first)
		}
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("three reads under one memo went to the store %d times, want 1", n)
	}
	if _, _, err := srv.currentRun(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := reads.Load(); n != 2 {
		t.Errorf("a context without a memo did not read the store: %d reads, want 2", n)
	}
	if _, _, err := srv.currentRun(withRunMemo(context.Background())); err != nil {
		t.Fatal(err)
	}
	if n := reads.Load(); n != 3 {
		t.Errorf("a new call's memo reused an earlier call's read: %d reads, want 3", n)
	}
}
