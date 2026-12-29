package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// TestAServerSaysSoWhenItsIndexWasUpgradedUnderIt: after an upgrade a desktop
// client's old server answered "no such column: kind" to every question.
func TestAServerSaysSoWhenItsIndexWasUpgradedUnderIt(t *testing.T) {
	root := indexedProject(t)
	g := testGlobal(t, root)
	ctx := context.Background()
	srv, stop, err := openAgentServer(ctx, g, agentServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	inv, err := srv.NewInvoker(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()
	ask := func() (string, bool) {
		res, err := inv.Call(ctx, "search", json.RawMessage(`{"query":"main"}`))
		if err != nil {
			t.Fatal(err)
		}
		return res.Text, res.IsError
	}
	if text, isErr := ask(); isErr {
		t.Fatalf("before the upgrade: %s", text)
	}

	db, err := store.Open(ctx, store.Options{Path: g.DBPath()})
	if err != nil {
		t.Fatal(err)
	}
	latest, err := store.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations SELECT ?, name || '_next', checksum, applied_unix FROM schema_migrations ORDER BY version DESC LIMIT 1`, latest+1); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	text, isErr := ask()
	if !isErr {
		t.Errorf("a server older than its index still answers:\n%s", text)
	}
	for _, want := range []string{"newer graphlume", "quit the agent's application", "do not rebuild"} {
		if !strings.Contains(text, want) {
			t.Errorf("the answer does not say %q:\n%s", want, text)
		}
	}
}

// TestCursorsProjectEntryNamesTheWorkspace: Cursor's agent host starts servers
// in a folder of its own, so an entry naming no project never found one.
func TestCursorsProjectEntryNamesTheWorkspace(t *testing.T) {
	home, root := isolateHome(t), t.TempDir()
	path := filepath.Join(root, ".cursor", "mcp.json")
	// As the server's own message has the user run it, in a project Cursor has
	// left nothing in, on a machine whose PATH does not show it.
	t.Setenv("PATH", t.TempDir())
	if _, err := installClients(home, root, testSpec, false, false, true, []string{"cursor"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own file
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		MCPServers map[string]struct{ Args []string } `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(doc.MCPServers["graphlume"].Args, " ")
	if !strings.HasPrefix(args, "--project ${workspaceFolder} ") {
		t.Errorf("the entry does not name the workspace: %q", args)
	}
	if strings.Contains(string(b), root) {
		t.Errorf("a file the team commits holds a path of this machine:\n%s", b)
	}
	shared, err := os.ReadFile(filepath.Join(home, ".cursor", "mcp.json")) //nolint:gosec // G304: the test's own file
	if err == nil && strings.Contains(string(shared), "workspaceFolder") {
		t.Errorf("the entry every project shares names a workspace:\n%s", shared)
	}
}

// TestAnEmptyFolderInNoRepositoryIsNoProject: in the agent host's own folder
// the answer told the agent to run init and index there.
func TestAnEmptyFolderInNoRepositoryIsNoProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".state"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !holdsNoProject(dir) {
		t.Error("an empty folder outside any repository is taken for a project")
	}
	if err := os.WriteFile(filepath.Join(dir, "main.py"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if holdsNoProject(dir) {
		t.Error("a folder with source in it is not taken for a project")
	}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if holdsNoProject(repo) {
		t.Error("a new repository is not taken for a project")
	}
}
