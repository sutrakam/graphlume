package mcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/estate"
)

type rootedEstate struct {
	*fakeEstate
	roots map[string]string
}

func (r rootedEstate) RepoRoot(name string) string { return r.roots[name] }

func estGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func estRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	estGit(t, dir, "init", "-q")
	for p, c := range files {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	estGit(t, dir, "add", ".")
	estGit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

// Sequential: its time bound does not hold beside the parallel tests.
func TestEstateRenamePlansPerRepo(t *testing.T) {
	app := estRepo(t, map[string]string{"main.go": "package app\n\nfunc run() {}\n\n// l\nfunc x() {\n}\n", "other.go": "package app\n"})
	web := estRepo(t, map[string]string{"web.go": "package web\n\nfunc a() {}\n\nfunc b() {}\n\nfunc c() {}\n\nfunc d() {}\n\nfunc Fetch() { lib.Do() }\n"})
	// app: line 12 of main.go and line 7 of other.go as the fake reports them.
	if err := os.WriteFile(filepath.Join(app, "main.go"), []byte(strings.Repeat("\n", 11)+"func f() { lib.Do() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "other.go"), []byte(strings.Repeat("\n", 6)+"func g() { l2.Do() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	estGit(t, app, "commit", "-q", "-am", "sites")

	est := rootedEstate{newFakeEstate(), map[string]string{"app": app, "web": web}}
	cfg := func(d *Deps) { d.Config.AllowEdits = true; d.Changesets = estate.Open(t.TempDir()) }
	fs := newFullServer(t, seedChain, withEstate(est), cfg)

	// Preview: one plan per consuming repo, nothing written.
	res := callTool(t, fs.sess, "rename", map[string]any{"name": "Do", "new_name": "Run", "estate": true, "member": "lib"})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	r := decode(t, res)
	if r.RenamePlan == nil || len(r.RenamePlan.Repos) != 2 {
		t.Fatalf("repos = %+v", r.RenamePlan)
	}
	byName := map[string]RepoRenamePlan{}
	for _, p := range r.RenamePlan.Repos {
		byName[p.Repo] = p
	}
	if got := len(byName["app"].Write); got != 2 {
		t.Errorf("app write sites = %d, want 2", got)
	}
	if got := len(byName["web"].Write) + len(byName["web"].Review); got != 1 || len(byName["web"].Review) != 1 {
		t.Errorf("web: a medium-confidence site must be review only: %+v", byName["web"])
	}
	if byName["app"].Branch != "" {
		t.Error("a preview wrote a branch")
	}

	// Apply: app gets a branch and patch; web has nothing safe to write.
	res = callTool(t, fs.sess, "rename", map[string]any{"name": "Do", "new_name": "Run", "estate": true, "member": "lib", "apply": true})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	r = decode(t, res)
	var appPlan RepoRenamePlan
	for _, p := range r.RenamePlan.Repos {
		if p.Repo == "app" {
			appPlan = p
		}
	}
	if appPlan.Branch == "" || appPlan.Patch == "" {
		t.Fatalf("app plan wrote no branch: %+v", appPlan)
	}
	out, err := exec.Command("git", "-C", app, "show", appPlan.Branch+":main.go").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "lib.Run()") {
		t.Fatalf("branch main.go: %v\n%s", err, out)
	}
	if st := estateEnvelopeText(t, fs, "changesets"); !strings.Contains(st, "pending") {
		t.Errorf("changesets action:\n%s", st)
	}
}

func estateEnvelopeText(t *testing.T, fs fullServer, action string) string {
	t.Helper()
	_, text := estateEnvelope(t, fs.sess, map[string]any{"action": action})
	return text
}

func TestCrossRepoTrace(t *testing.T) {
	parallelTest(t)
	est := newFakeEstate()
	fs := newFullServer(t, seedChain, withEstate(est))
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "useOrders", "member": "web"})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	r := decode(t, res)
	if len(r.Items) != 2 {
		t.Fatalf("items = %+v\n%s", r.Items, resultText(res))
	}
	it := r.Items[0]
	if !strings.Contains(it.Name, "web:useOrders") || !strings.Contains(it.Name, "api:ListOrders") {
		t.Errorf("crossing = %q", it.Name)
	}
	if it.Confidence == "exact" {
		t.Error("a repository crossing is exact")
	}
	// Narrowing to a handler that is not reached leaves nothing.
	res = callTool(t, fs.sess, "trace", map[string]any{"from": "useOrders", "member": "web", "to": "Nope"})
	if r = decode(t, res); len(r.Items) != 0 {
		t.Errorf("to=Nope left %+v", r.Items)
	}
}

func TestEstateFindFusesMemberRankings(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withEstate(newFakeEstate()))
	r, text := estateEnvelope(t, fs.sess, map[string]any{"action": "find", "symbol": "Do"})
	if len(r.Items) != 3 {
		t.Fatalf("items:\n%s", text)
	}
	if r.Items[0].Name != "app:Do" || r.Items[1].Name != "lib:Do" || r.Items[2].Path != "x.go" {
		t.Errorf("order: %+v", r.Items)
	}
	if !strings.Contains(text, "gone") {
		t.Errorf("an unreadable member is not named:\n%s", text)
	}
}
