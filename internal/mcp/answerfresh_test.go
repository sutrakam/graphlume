package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fsx "github.com/sutrakam/graphlume/internal/acquire/fs"
)

func writeAnswerFile(t *testing.T, root, rel, body string) answerFile {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return answerFile{Path: rel, Hash: fsx.HashBytes([]byte(body))}
}

func TestAnswerFreshnessNamesStaleFiles(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	a := writeAnswerFile(t, root, "a.go", "package a")
	b := writeAnswerFile(t, root, "b.go", "package b")
	c := writeAnswerFile(t, root, "c.go", "package c")
	if got := checkAnswerFreshness(context.Background(), root, []answerFile{a, b, c}, answerFreshLimits{}); len(got.Stale) != 0 || got.Lead() != "" {
		t.Fatalf("unchanged files reported stale: %+v", got)
	}
	writeAnswerFile(t, root, "b.go", "package b2")
	if err := os.Remove(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	got := checkAnswerFreshness(context.Background(), root, []answerFile{a, b, c}, answerFreshLimits{})
	if strings.Join(got.Stale, ",") != "b.go,c.go" {
		t.Fatalf("stale = %v, want b.go,c.go", got.Stale)
	}
	if lead := got.Lead(); !strings.HasPrefix(lead, "UNRELIABLE") || !strings.Contains(lead, "b.go") || !strings.Contains(lead, "c.go") {
		t.Fatalf("lead = %q", lead)
	}
}

func TestAnswerFreshnessBounded(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	var files []answerFile
	for _, n := range []string{"1.go", "2.go", "3.go", "4.go"} {
		files = append(files, writeAnswerFile(t, root, n, "package x"))
	}
	// Change the last file: a check limited to two files never reaches it, and
	// says so instead of naming a file it did not hash.
	writeAnswerFile(t, root, "4.go", "package changed")
	got := checkAnswerFreshness(context.Background(), root, files, answerFreshLimits{MaxFiles: 2})
	if got.Checked != 2 || got.Unchecked != 2 || len(got.Stale) != 0 {
		t.Fatalf("file limit: %+v", got)
	}
	if !strings.Contains(got.Note(), "2 of 4") {
		t.Fatalf("note = %q", got.Note())
	}
	// A byte limit smaller than the second file stops before it.
	got = checkAnswerFreshness(context.Background(), root, files, answerFreshLimits{MaxBytes: 12})
	if got.Checked != 1 || got.Unchecked != 3 {
		t.Fatalf("byte limit: %+v", got)
	}
	// A cancelled context checks nothing.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got = checkAnswerFreshness(ctx, root, files, answerFreshLimits{}); got.Checked != 0 || got.Unchecked != 4 {
		t.Fatalf("cancelled: %+v", got)
	}
}
