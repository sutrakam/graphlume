package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/workspace"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

func TestWorkspaceDetectCLI(t *testing.T) {
	parallelTest(t)
	tmp := t.TempDir()

	// 1. Single repo test
	g := &Global{
		cfg: config.Config{RepoRoot: tmp},
	}
	cmd := newWorkspaceDetectCmd(g)
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("detect run error: %v", err)
	}
	if !strings.Contains(out.String(), "Single repository") {
		t.Errorf("expected 'Single repository', got: %s", out.String())
	}

	// 2. Monorepo partitioned test with JSON
	svcDir1 := filepath.Join(tmp, "services", "auth")
	if err := os.MkdirAll(svcDir1, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svcDir1, "go.mod"), []byte("module auth\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	svcDir2 := filepath.Join(tmp, "services", "billing")
	if err := os.MkdirAll(svcDir2, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svcDir2, "go.mod"), []byte("module billing\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	g.JSON = true
	cmdJSON := newWorkspaceDetectCmd(g)
	var jsonOut bytes.Buffer
	cmdJSON.SetOut(&jsonOut)
	if err := cmdJSON.RunE(cmdJSON, nil); err != nil {
		t.Fatalf("detect run JSON error: %v", err)
	}

	var topo workspace.WorkspaceTopology
	if err := json.Unmarshal(jsonOut.Bytes(), &topo); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if !topo.IsWorkspace || len(topo.Services) != 2 {
		t.Errorf("expected 2 services detected, got: %+v", topo)
	}
}

func TestWorkspaceListCLI(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	// Pre-populate registry; the folder exists, so the project is not "missing".
	if err := os.MkdirAll(filepath.Join(fakeHome, "src", "my-service"), 0o755); err != nil {
		t.Fatal(err)
	}
	entry := multirepo.ProjectEntry{
		ID:            "my-service",
		RootPath:      filepath.Join(fakeHome, "src", "my-service"),
		DBPath:        filepath.Join(fakeHome, "src", "my-service", ".graphlume", "index.db"),
		Mode:          "single_repo",
		LastIndexedAt: "2026-11-21T12:00:00Z",
	}
	if err := multirepo.RegisterProject(context.Background(), fakeHome, entry); err != nil {
		t.Fatalf("register project: %v", err)
	}

	g := &Global{}
	cmd := newWorkspaceListCmd(g)
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("workspace list error: %v", err)
	}
	if !strings.Contains(out.String(), "my-service") || !strings.Contains(out.String(), "indexed") {
		t.Errorf("expected my-service in output, got: %s", out.String())
	}

	// Test JSON output
	g.JSON = true
	var jsonOut bytes.Buffer
	cmdJSON := newWorkspaceListCmd(g)
	cmdJSON.SetOut(&jsonOut)
	if err := cmdJSON.RunE(cmdJSON, nil); err != nil {
		t.Fatalf("workspace list JSON error: %v", err)
	}

	var reg multirepo.GlobalRegistry
	if err := json.Unmarshal(jsonOut.Bytes(), &reg); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(reg.Projects) != 1 || reg.Projects[0].ID != "my-service" {
		t.Errorf("expected my-service project entry, got: %+v", reg)
	}
}

func TestWorkspaceListMarksMissing(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	live := filepath.Join(fakeHome, "src", "live")
	if err := os.MkdirAll(filepath.Join(live, ".graphlume"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(live, ".graphlume", "index.db"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(fakeHome, "src", "gone")
	for _, e := range []multirepo.ProjectEntry{
		{ID: "live-svc", RootPath: live, Mode: "single_repo", LastIndexedAt: "2026-11-21T12:00:00Z"},
		{ID: "gone-svc", RootPath: gone, Mode: "single_repo", LastIndexedAt: "2026-11-20T12:00:00Z"},
	} {
		if err := multirepo.RegisterProject(context.Background(), fakeHome, e); err != nil {
			t.Fatal(err)
		}
	}
	was := projectProcesses
	t.Cleanup(func() { projectProcesses = was })
	projectProcesses = func() ([]procreg.Entry, error) {
		return []procreg.Entry{{PID: os.Getpid() + 1, Command: "serve", Project: live}, {PID: os.Getpid() + 2, Command: "watch", Project: live}}, nil
	}

	cmd := newWorkspaceListCmd(&Global{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	var liveLine, goneLine string
	for _, l := range strings.Split(out.String(), "\n") {
		switch {
		case strings.Contains(l, "/live"):
			liveLine = l
		case strings.Contains(l, "/gone"):
			goneLine = l
		}
	}
	if !strings.Contains(goneLine, "missing") {
		t.Errorf("deleted folder should show missing: %q in %s", goneLine, out.String())
	}
	if strings.Contains(liveLine, "missing") {
		t.Errorf("existing folder must not show missing: %q", liveLine)
	}
	if !strings.Contains(liveLine, "2.0 KiB") || !strings.Contains(liveLine, "serving") || !strings.Contains(liveLine, "watched") || !strings.Contains(liveLine, "2026-11-21") {
		t.Errorf("want size, serving and last indexed in %q", liveLine)
	}
}

func TestWorkspacePrune(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	live := filepath.Join(fakeHome, "src", "live")
	if err := os.MkdirAll(live, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(fakeHome, "src", "gone")
	for _, e := range []multirepo.ProjectEntry{
		{ID: "live", RootPath: live, Mode: "single_repo"},
		{ID: "gone", RootPath: gone, Mode: "single_repo"},
	} {
		if err := multirepo.RegisterProject(context.Background(), fakeHome, e); err != nil {
			t.Fatal(err)
		}
	}
	ids := func() []string {
		reg, err := multirepo.LoadGlobalRegistry(fakeHome)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range reg.Projects {
			out = append(out, p.ID)
		}
		return out
	}

	// --dry-run reports and changes nothing.
	cmd := newWorkspacePruneCmd(&Global{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Flags().Set("dry-run", "true"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !strings.Contains(out.String(), "gone") || strings.Contains(out.String(), "live") {
		t.Errorf("dry run output: %s", out.String())
	}
	if len(ids()) != 2 {
		t.Fatalf("dry run changed the registry: %v", ids())
	}

	// Without a terminal to ask on and without --yes, nothing is dropped:
	// a missing folder may be on a drive that is not mounted.
	cmd = newWorkspacePruneCmd(&Global{})
	out.Reset()
	var errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	if err := cmd.RunE(cmd, nil); err == nil || exitFor(err, false) != exitCodeUsage {
		t.Fatalf("prune without --yes and no terminal: want a usage refusal, got %v", err)
	}
	if len(ids()) != 2 || !strings.Contains(errb.String(), "gone") {
		t.Fatalf("refused prune changed the registry or did not list the entry: %v\n%s", ids(), errb.String())
	}

	// With --yes, a real run drops only the missing folder.
	cmd = newWorkspacePruneCmd(&Global{})
	out.Reset()
	cmd.SetOut(&out)
	if err := cmd.Flags().Set("yes", "true"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if got := ids(); len(got) != 1 || got[0] != "live" {
		t.Fatalf("after prune: %v", got)
	}
	if !strings.Contains(out.String(), "gone") {
		t.Errorf("prune output: %s", out.String())
	}
}
