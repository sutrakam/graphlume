package indexer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestSvelteProjectsNeedASvelteConfig(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{
		"web/package.json":     `{}`,
		"web/svelte.config.js": `export default {}`,
		"api/package.json":     `{}`,
		"kit/package.json":     `{}`,
		"kit/svelte.config.ts": `export default {}`,
	})
	steps := []Step{
		{Project: Project{Language: LangTypeScript, Dir: "web"}},
		{Project: Project{Language: LangTypeScript, Dir: "api"}},
		{Project: Project{Language: LangPython, Dir: "web"}},
		{Project: Project{Language: LangTypeScript, Dir: "kit"}, Blocked: true},
	}
	got := svelteProjects(root, steps)
	if len(got) != 1 || got[0] != "web" {
		t.Fatalf("svelteProjects = %v, want [web]", got)
	}
}

func TestSetupOffersSvelte2TSXForASvelteProject(t *testing.T) {
	offer := func(plan Plan) *SetupItem {
		for _, it := range SetupItems(plan, SetupEnv{GOOS: "linux"}) {
			if it.Key == "indexer:svelte2tsx" {
				return &it
			}
		}
		return nil
	}
	plan := Plan{RepoRoot: "/r", ProvisionPolicy: config.ProvisionPrompt, SvelteProjects: []string{"."}}
	it := offer(plan)
	if it == nil {
		t.Fatal("no svelte2tsx offer for a Svelte project without it")
	}
	if it.Kind != SetupIndexer || !it.DefaultYes || it.Install == nil || !it.Install.Pin.Library {
		t.Fatalf("offer %+v: want a pinned [Y/n] indexer install", it)
	}
	plan.Svelte2TSX = Installed{Indexer: Svelte2TSX, Version: "0.7.63", Path: "/x"}
	if offer(plan) != nil {
		t.Error("offered although installed")
	}
	plan.Svelte2TSX = Installed{}
	plan.ProvisionPolicy = config.ProvisionNever
	if offer(plan) != nil {
		t.Error("offered although provisioning is never")
	}
	plan.ProvisionPolicy = config.ProvisionPrompt
	plan.SvelteProjects = nil
	if offer(plan) != nil {
		t.Error("offered with no Svelte project")
	}
}

func TestSvelteStandInMapsLib(t *testing.T) {
	proj := writeFiles(t, t.TempDir(), map[string]string{
		"package.json":     `{}`,
		"svelte.config.js": `export default {}`,
		"jsconfig.json":    `{"extends":"./.svelte-kit/tsconfig.json"}`,
		"src/lib/api.js":   `export const x = 1;`,
	})
	dir := filepath.Join(t.TempDir(), "typescript"+workspaceDirSuffix)
	got, ok := svelteStandIn(proj, proj, dir)
	if !ok || got != dir {
		t.Fatalf("svelteStandIn = %q, %v; want %q", got, ok, dir)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		CompilerOptions struct {
			Paths map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(proj, "src", "lib")
	if p := cfg.CompilerOptions.Paths["$lib"]; len(p) != 1 || p[0] != lib {
		t.Errorf("$lib = %v, want [%s]", p, lib)
	}
	if p := cfg.CompilerOptions.Paths["$lib/*"]; len(p) != 1 || p[0] != filepath.Join(lib, "*") {
		t.Errorf("$lib/* = %v", p)
	}
	other := writeFiles(t, t.TempDir(), map[string]string{"package.json": `{}`})
	if _, ok := svelteStandIn(other, other, filepath.Join(t.TempDir(), "o"+workspaceDirSuffix)); ok {
		t.Error("a project without a Svelte config got the Svelte stand-in")
	}
}

func TestCommandUsesTheSvelteStandInWithoutATsconfig(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{
		"package.json":     `{}`,
		"svelte.config.js": `export default {}`,
		"src/app.js":       `export const a = 1;`,
	})
	out := t.TempDir()
	e := &Executor{RunnerKind: RunnerNative}
	p := Project{Language: LangTypeScript, Dir: ".", Markers: []string{"package.json"}}
	inst := Installed{Indexer: SCIPTypeScript, Path: "/bin/scip-typescript"}
	cmd, err := e.command(inst, p, "", root, root, out, filepath.Join(out, "typescript.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if hasArg(cmd.Args, "--infer-tsconfig") || argAfter(cmd.Args, "--cwd") != root {
		t.Fatalf("args %v: want the stand-in run from the project", cmd.Args)
	}
	// A failure on it falls back to the inferred tsconfig, as a workspace
	// stand-in's does.
	if !isWorkspaceStandIn(cmd.Args) {
		t.Fatalf("args %v: a failure would not be retried with the inferred tsconfig", cmd.Args)
	}
	p.Markers = []string{"package.json", "tsconfig.json"}
	cmd, _ = e.command(inst, p, "", root, root, out, filepath.Join(out, "typescript.scip"))
	if hasArg(cmd.Args, "--cwd") {
		t.Fatalf("a project with its own tsconfig.json runs on it: %v", cmd.Args)
	}
}
