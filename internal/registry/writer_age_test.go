package registry

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// A batch transaction is committed when it is old, not only when it is full,
// so a slow producer cannot hold the write lock (and grow the WAL) for as
// long as it takes to fill a batch.
func TestWriterRotatesByAge(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	w.maxAge = time.Nanosecond
	for i := 0; i < 5; i++ {
		f := &model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if _, err := w.AddFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
		if w.tx != nil && w.n > 1 {
			t.Fatalf("%d rows in one open transaction with maxAge 1ns", w.n)
		}
	}
}

// A zero bound is today's behaviour: a batch commits only when full.
func TestWriterAgeBoundIsOffByDefault(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	if w.maxAge != 0 {
		t.Fatalf("maxAge = %v by default, want 0", w.maxAge)
	}
	for i := 0; i < 3; i++ {
		f := &model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if _, err := w.AddFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	if w.n != 3 {
		t.Fatalf("%d rows in the open transaction, want 3", w.n)
	}
}

// With the default age and a large batch, a quick burst stays in one
// transaction: the age bound does not turn every few rows into a commit.
func TestWriterKeepsAYoungBatchOpen(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	w.maxAge = time.Hour
	for i := 0; i < 5; i++ {
		f := &model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if _, err := w.AddFile(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	if w.n != 5 {
		t.Fatalf("%d rows in the open transaction, want 5", w.n)
	}
}
