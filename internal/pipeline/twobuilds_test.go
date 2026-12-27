package pipeline

import (
	"context"
	"fmt"
	"testing"

	"github.com/sutrakam/graphlume/internal/extractver"
)

// Two builds holding one index settle: the later one reads the files the
// earlier one left, and the earlier one leaves those alone. A server started
// before an upgrade and a watcher started after it are two such builds, and
// each used to read the other's files again for as long as both ran.
func TestTwoBuildsDoNotRedoEachOthersWork(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	})
	version := func(path string) string {
		t.Helper()
		var v string
		if err := h.db.QueryRowContext(ctx, `SELECT extractor_version FROM files WHERE path = ?`, path).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	producer := func() string {
		t.Helper()
		run, err := h.reg.Run(ctx, h.runID)
		if err != nil {
			t.Fatal(err)
		}
		return run.ProducerVersion
	}
	pass := func(build string) IncrementalStats {
		t.Helper()
		stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: build})
		if err != nil {
			t.Fatal(err)
		}
		return stats
	}

	// The later build's pass: every file at a version this one has not reached.
	pass("1.2.0")
	var shared, lang int
	if _, err := fmt.Sscanf(extractver.Of("go"), "%d.%d", &shared, &lang); err != nil {
		t.Fatal(err)
	}
	newer := fmt.Sprintf("%d.%d", shared, lang+1)
	if _, err := h.db.ExecContext(ctx, `UPDATE files SET extractor_version = ?`, newer); err != nil {
		t.Fatal(err)
	}

	// This build, the earlier release, has nothing to do, however often it looks.
	for range 2 {
		if s := pass("1.1.0"); s.Modified != 0 || s.ReResolved != 0 {
			t.Fatalf("the earlier build read %d files and re-resolved %d, want none", s.Modified, s.ReResolved)
		}
		if got := producer(); got != "1.2.0" {
			t.Fatalf("producer = %q, want the later build kept", got)
		}
		if a, b := version("a.go"), version("b.go"); a != newer || b != newer {
			t.Fatalf("versions = %s, %s, want both %s", a, b, newer)
		}
	}

	// It still takes in an edit, that file only, and says which build read it:
	// the later build reads that one again, and the two are settled.
	h.write("b.go", "package p\n\nfunc B() {}\n\nfunc C() {}\n")
	if s := pass("1.1.0"); s.Modified != 1 {
		t.Fatalf("an edit made the earlier build read %d files, want 1", s.Modified)
	}
	if a, b := version("a.go"), version("b.go"); a != newer || b != extractver.Of("go") {
		t.Fatalf("versions after the edit = %s, %s, want %s, %s", a, b, newer, extractver.Of("go"))
	}
	if got := producer(); got != "1.2.0" {
		t.Fatalf("producer after the edit = %q, want 1.2.0", got)
	}
	if _, ok := h.symbolNames()["C"]; !ok {
		t.Error("the edit is not in the index")
	}

	// The other direction is an upgrade, and is still taken.
	if pass("1.3.0"); producer() != "1.3.0" {
		t.Errorf("producer = %q after a later build's pass, want 1.3.0", producer())
	}
}
