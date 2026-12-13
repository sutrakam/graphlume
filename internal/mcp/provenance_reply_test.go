package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skeleton and prompt answers name the committed run, so their provenance
// line describes the index that exists instead of "revision 0, no commit".
func TestSkeletonAndPromptNameTheCurrentRun(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	root := srv.deps.Config.RepoRoot
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc A() int {\n\treturn 1\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, resp, err := srv.runSkeleton(context.Background(), nil, skeletonArgs{Path: "a.go"})
	if err != nil || resp == nil {
		t.Fatalf("skeleton: %v", err)
	}
	if resp.IndexRevision == 0 || resp.IndexStatus == "" {
		t.Fatalf("skeleton answered index_revision %d status %q", resp.IndexRevision, resp.IndexStatus)
	}
	if resp.Provenance == nil || resp.Provenance.BuiltAtSHA != builtSHA ||
		!strings.Contains(resp.Provenance.Caveat, "working tree") {
		t.Fatalf("skeleton provenance = %+v", resp.Provenance)
	}

	srv.deps.Config.PromptGrounding.Enabled = true
	_, resp, err = srv.runPromptGrounding(context.Background(), nil, promptArgs{Task: "fix the flow"})
	if err != nil || resp == nil {
		t.Fatalf("prompt: %v", err)
	}
	if resp.IndexRevision == 0 || resp.IndexStatus == "" {
		t.Fatalf("prompt answered index_revision %d status %q", resp.IndexRevision, resp.IndexStatus)
	}
}

// A skeleton is the answer, not one match among many: it is returned whole up
// to the response's size bound, and the bodies a Python skeleton prunes are
// counted.
func TestSkeletonReturnsTheWholeSkeletonAndCountsPythonBodies(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	root := srv.deps.Config.RepoRoot
	var b strings.Builder
	b.WriteString("import os\n\n")
	for i := 0; i < 60; i++ {
		b.WriteString("def f" + strings.Repeat("x", i%7) + "_" + string(rune('a'+i%26)) + "(a, b):\n    \"\"\"Doc.\"\"\"\n    return a + b\n\n")
	}
	b.WriteString("def last_one():\n    return 1\n")
	if err := os.WriteFile(filepath.Join(root, "m.py"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	_, resp, err := srv.skeletonFromTree(context.Background(), nil, skeletonArgs{Path: "m.py"})
	if err != nil || resp == nil || len(resp.Items) != 1 {
		t.Fatalf("skeleton: %v %+v", err, resp)
	}
	if !strings.Contains(resp.Summary, "61 bodies pruned") {
		t.Fatalf("summary does not count the Python bodies: %s", resp.Summary)
	}
	if ex := resp.Items[0].Excerpt; !strings.Contains(ex, "def last_one") || strings.Contains(ex, "(truncated)") {
		t.Fatalf("the skeleton was cut: %d bytes, ends %q", len(ex), ex[max(0, len(ex)-80):])
	}
}
