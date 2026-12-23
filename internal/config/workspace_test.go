package config

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestWorkspacesFromUserAndRepo: a repository may define workspaces; the
// user's own definition of a name wins; a user definition bound to another
// repository does not apply here.
func TestWorkspacesFromUserAndRepo(t *testing.T) {
	repo := t.TempDir()
	other := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
	userPath, err := UserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, userPath, `
workspaces:
  - name: orders
    roots: [services/orders, libs/money]
  - name: billing
    repo: `+other+`
    roots: [services/billing]
  - name: here
    repo: `+repo+`
    roots: [apps/web]
`)
	writeFile(t, filepath.Join(repo, RepoConfigName), `
workspaces:
  - name: orders
    roots: [services]
  - name: billing
    roots: [services/billing]
`)
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	want := []WorkspaceDef{
		{Name: "orders", Roots: []string{"services/orders", "libs/money"}},
		{Name: "here", Roots: []string{"apps/web"}},
		{Name: "billing", Roots: []string{"services/billing"}},
	}
	if !reflect.DeepEqual(cfg.Workspaces, want) {
		t.Fatalf("Workspaces = %+v\nwant %+v", cfg.Workspaces, want)
	}
	if w, ok := cfg.Workspace("orders"); !ok || w.Roots[0] != "services/orders" {
		t.Errorf("Workspace(orders) = %+v, %v; the user's definition wins", w, ok)
	}
	if _, ok := cfg.Workspace("nope"); ok {
		t.Error("an undefined workspace was found")
	}
}

// TestRepoWorkspaceRootsStayInside: a repository cannot point a workspace
// root outside itself, name one twice, or leave its roots empty.
func TestRepoWorkspaceRootsStayInside(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	for name, body := range map[string]string{
		"climbs out":  "workspaces:\n  - name: w\n    roots: [../elsewhere]\n",
		"absolute":    "workspaces:\n  - name: w\n    roots: [/etc]\n",
		"drive":       "workspaces:\n  - name: w\n    roots: ['C:\\x']\n",
		"no roots":    "workspaces:\n  - name: w\n",
		"no name":     "workspaces:\n  - roots: [a]\n",
		"twice":       "workspaces:\n  - name: w\n    roots: [a]\n  - name: w\n    roots: [b]\n",
		"unknown key": "workspaces:\n  - name: w\n    roots: [a]\n    run: make\n",
	} {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			writeFile(t, filepath.Join(repo, RepoConfigName), body)
			if _, err := Load(repo); err == nil || !strings.Contains(err.Error(), "repo config") {
				t.Fatalf("Load = %v, want a repo config error", err)
			}
		})
	}
}
