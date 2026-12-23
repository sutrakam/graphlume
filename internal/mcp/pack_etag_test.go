package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// withoutRevision drops the one metadata line that names the index run, so two
// answers compare on what the agent reads.
func withoutRevision(text string) string {
	var out []string
	for _, ln := range strings.Split(text, "\n") {
		if !strings.HasPrefix(ln, "index_revision:") {
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n")
}

func packArgsFor() map[string]any {
	return map[string]any{"action": "pack", "query": "look at pkg/ok.go:4-5 and Add", "symbols": []string{"entry"}}
}

func TestPackByteStableAcrossCalls(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))
	a := resultText(callTool(t, fs.sess, "graphlume", packArgsFor()))
	b := resultText(callTool(t, fs.sess, "graphlume", packArgsFor()))
	if a != b {
		t.Fatalf("two identical pack calls differ:\n--- first\n%s\n--- second\n%s", a, b)
	}
	if !strings.Contains(a, "etag: ") {
		t.Fatalf("pack answer carries no etag:\n%s", a)
	}
}

func TestPackByteStableAcrossUnrelatedReindex(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))
	before := resultText(callTool(t, fs.sess, "graphlume", packArgsFor()))

	ctx := context.Background()
	run, err := fs.reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	seedChain(ctx, fs.reg, run.ID)
	if err := fs.reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	after := resultText(callTool(t, fs.sess, "graphlume", packArgsFor()))
	if withoutRevision(before) != withoutRevision(after) {
		t.Fatalf("a reindex that touched nothing the pack used changed its body:\n--- before\n%s\n--- after\n%s", before, after)
	}
}

func TestPackUnchangedSinceEtag(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))
	args := packArgsFor()
	tag := etagOf(t, callTool(t, fs.sess, "graphlume", args))
	if tag == "" {
		t.Fatal("no etag")
	}
	args["if_none_match"] = tag
	text := resultText(callTool(t, fs.sess, "graphlume", args))
	if !strings.Contains(text, "not_modified: unchanged since "+tag) {
		t.Fatalf("matching if_none_match did not answer unchanged:\n%s", text)
	}
	if strings.Contains(text, "func Add") {
		t.Fatalf("the unchanged answer repeated the body:\n%s", text)
	}
}

func TestEtagChangesWhenUsedSymbolChanges(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))
	args := packArgsFor()
	tag := etagOf(t, callTool(t, fs.sess, "graphlume", args))
	if err := os.WriteFile(filepath.Join(root, "pkg", "ok.go"),
		[]byte("package pkg\n\n// Add adds.\nfunc Add(a, b int) int {\n\treturn a + b + 1\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args["if_none_match"] = tag
	res := callTool(t, fs.sess, "graphlume", args)
	text := resultText(res)
	if strings.Contains(text, "unchanged since") {
		t.Fatalf("old etag still answered unchanged after a cited line changed:\n%s", text)
	}
	if after := etagOf(t, res); after == "" || after == tag {
		t.Fatalf("etag did not change: %q -> %q", tag, after)
	}
}
