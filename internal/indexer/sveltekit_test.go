package indexer

import (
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
