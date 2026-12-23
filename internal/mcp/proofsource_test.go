package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/proofsource"
)

// An answer from an index whose compiler proof was pulled from CI says so,
// with the run and whether it was attested; one built here says nothing.
func TestAnswersSayWhereProofSourceCameFrom(t *testing.T) {
	parallelTest(t)
	meta := t.TempDir()
	fs := newFullServer(t, seedChain, func(d *Deps) { d.MetaDir = meta })
	before := resultText(callTool(t, fs.sess, "callers", map[string]any{"name": "leaf"}))
	if strings.Contains(before, "proof source:") {
		t.Errorf("a local index claims a proof source:\n%s", before)
	}
	if err := proofsource.Save(meta, proofsource.Record{Origin: proofsource.OriginIndexPull, Repo: "acme/shop",
		RunID: 123, RunPath: ".github/workflows/ci.yml", Event: "push", Branch: "main", Attested: true}); err != nil {
		t.Fatal(err)
	}
	after := resultText(callTool(t, fs.sess, "callers", map[string]any{"name": "leaf"}))
	if !strings.Contains(after, "proof source: pulled from CI: an index from run 123") || !strings.Contains(after, "attested") {
		t.Errorf("answer does not name the pulled proof:\n%s", after)
	}
}
