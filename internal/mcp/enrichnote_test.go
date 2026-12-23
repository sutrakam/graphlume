package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/enrich"
)

// TestAnswersSayWhileCompilerProofIsBeingAdded: while background enrichment
// runs, an answer's lower-confidence edges may become exact or be withdrawn;
// the agent is told, with the projects not proven yet.
func TestAnswersSayWhileCompilerProofIsBeingAdded(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	idx := filepath.Join(fs.srv.deps.Config.RepoRoot, ".graphlume")
	if err := enrich.Save(idx, enrich.State{PID: os.Getpid(), Phase: enrich.PhaseRunning, Steps: []enrich.Step{
		{Project: "frontend/web-app", Indexer: "scip-typescript", Status: "running"},
		{Project: "svc", Indexer: "scip-python", Status: "done"},
	}}); err != nil {
		t.Fatal(err)
	}
	during := resultText(callTool(t, fs.sess, "callers", map[string]any{"name": "leaf"}))
	if !strings.Contains(during, "still being added in the background (1 of 2 indexers done)") || !strings.Contains(during, "frontend/web-app") {
		t.Errorf("no enrichment note while it runs:\n%s", during)
	}
	if err := enrich.Save(idx, enrich.State{PID: os.Getpid(), Phase: enrich.PhaseDone}); err != nil {
		t.Fatal(err)
	}
	after := resultText(callTool(t, fs.sess, "callers", map[string]any{"name": "leaf"}))
	if strings.Contains(after, "still being added") {
		t.Errorf("the note outlived the enrichment:\n%s", after)
	}
}
