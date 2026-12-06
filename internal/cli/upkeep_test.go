package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

func upkeepOf(t *testing.T, root string) upkeepReport {
	t.Helper()
	out, err := run(t, root, "upkeep")
	if err != nil {
		t.Fatalf("upkeep: %v\n%s", err, out)
	}
	var u upkeepReport
	if err := json.Unmarshal([]byte(out), &u); err != nil {
		t.Fatalf("upkeep printed no JSON: %v\n%s", err, out)
	}
	return u
}

// The portal's header, Index Health and Agents pages read one answer: how far
// compiler proof has got, what keeps the index current, whether Claude Code
// can call GraphLume, and whether an estate is configured.
func TestUpkeepReportsProofKeepCurrentClaudeAndEstate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	if err := enrich.Save(filepath.Join(root, IndexDir), enrich.State{
		Phase: enrich.PhaseDone, Finished: time.Now().Unix(),
		Steps: []enrich.Step{
			{Project: ".", Indexer: "scip-go", Status: "done"},
			{Project: "web", Indexer: "scip-typescript", Status: "failed", Code: "oom"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	u := upkeepOf(t, root)
	p := u.CompilerProof
	if !p.Present || p.Running || p.Phase != "done" || p.Done != 2 || p.Total != 2 || p.Failed != 1 {
		t.Errorf("compiler_proof = %+v; want present, done 2 of 2, 1 failed", p)
	}
	if !strings.Contains(p.Summary, "1 failed") {
		t.Errorf("summary %q does not name the failure", p.Summary)
	}
	if u.KeepCurrent.Mode != "none" || u.KeepCurrent.Watchers != 0 || u.KeepCurrent.Hooks["post_commit"] {
		t.Errorf("keep_current = %+v; a repository with no hooks and no watcher is kept current by nothing", u.KeepCurrent)
	}
	if u.ClaudeCode.MCP.Status != "warn" || !strings.Contains(u.ClaudeCode.MCP.Remedy, "graphlume install") {
		t.Errorf("claude_code.mcp = %+v; nothing registered it", u.ClaudeCode.MCP)
	}
	if u.Estate.Configured {
		t.Errorf("estate = %+v; none is configured", u.Estate)
	}
	if u.Processes == nil {
		t.Error("processes is null; an empty list is []")
	}
}

func TestUpkeepSeesAClaudeRegistrationAndShortensTheHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := isolate(t)
	seedIndex(t, root)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"mcpServers":{"graphlume":{"command":"graphlume","args":["serve"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	u := upkeepOf(t, root)
	if u.ClaudeCode.MCP.Status != "ok" {
		t.Fatalf("claude_code.mcp = %+v; ~/.claude.json registers graphlume", u.ClaudeCode.MCP)
	}
	if strings.Contains(u.ClaudeCode.MCP.Detail, home) || !strings.Contains(u.ClaudeCode.MCP.Detail, "~/.claude.json") {
		t.Errorf("detail %q: the home directory is written as ~", u.ClaudeCode.MCP.Detail)
	}
}

func TestUpkeepReportsABrokenEstateFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	writeFiles(t, root, map[string]string{".graphlume.yml": "estate: estate.yml\n", "estate.yml": "members: []\n"})
	u := upkeepOf(t, root)
	if !u.Estate.Configured || u.Estate.File != "estate.yml" || !strings.Contains(u.Estate.Error, "lists no members") {
		t.Errorf("estate = %+v; want configured, estate.yml, and the loader's error", u.Estate)
	}
}

// TestUpkeepListsEachIndexerForThePortalsProgress: the Raise accuracy panel
// shows each indexer and where it is, from the same answer as the pill.
func TestUpkeepListsEachIndexerForThePortalsProgress(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	if u := upkeepOf(t, root); u.CompilerProof.Steps == nil || len(u.CompilerProof.Steps) != 0 {
		t.Errorf("steps before any run = %#v, want []", u.CompilerProof.Steps)
	}
	if err := enrich.Save(filepath.Join(root, IndexDir), enrich.State{
		Phase: enrich.PhaseDone, Finished: time.Now().Unix(),
		Steps: []enrich.Step{
			{Project: ".", Indexer: "scip-go", Status: "done"},
			{Project: "web", Indexer: "scip-typescript", Status: "failed", Code: "oom"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	want := []upkeepStep{
		{Project: ".", Indexer: "scip-go", Status: "done"},
		{Project: "web", Indexer: "scip-typescript", Status: "failed", Code: "oom"},
	}
	if got := upkeepOf(t, root).CompilerProof.Steps; !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %#v, want %#v", got, want)
	}
}
