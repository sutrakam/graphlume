package cli

import (
	"bufio"
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// guideRepo has an offer of every kind that downloads (go mod download, a
// pinned indexer, rustup through Homebrew) and a repository build, which
// downloads nothing.
func guideRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.22\n\nrequire rsc.io/quote v1.5.2\n",
		"main.go":        "package main\nfunc main() {}\n",
		"pyproject.toml": "[project]\nname = \"x\"\n",
		"app.py":         "def f():\n    return 1\n",
		"Cargo.toml":     "[package]\nname = \"x\"\nversion = \"0.1.0\"\n",
		"src/main.rs":    "fn main() {}\n",
		"CMakeLists.txt": "project(x)\n",
		"main.cpp":       "int main() { return 0; }\n",
	})
	return dir
}

// runGuide runs the guided setup on cfg, as init does.
func (h *setupHarness) runGuide(cfg config.Config, input string, yes bool) string {
	h.t.Helper()
	var out bytes.Buffer
	runGuidedSetup(context.Background(), &Global{cfg: cfg}, strings.NewReader(input), &out, yes, false)
	return out.String()
}

// downloadCommands are the commands in ran that fetch something: everything
// but the repository's own cmake configure.
func downloadCommands(ran []string) []string {
	var dl []string
	for _, r := range ran {
		if !strings.HasPrefix(r, "cmake ") {
			dl = append(dl, r)
		}
	}
	return dl
}

// TestIndexerSetupGuideHonoursOfflineAndPolicy: under GRAPHLUME_OFFLINE=1,
// or an OS policy with allow_network_downloads: false, `graphlume init`'s
// setup guide says so before it offers or runs anything, and then runs no
// brew, rustup or go mod download and installs no indexer, whatever the
// person answers and whether or not --yes is given. The guide's own
// executor refuses a download offer and a forbidden repository build before
// asking or running anything, and the installs it does start carry the
// restrictions to the provisioner.
func TestIndexerSetupGuideHonoursOfflineAndPolicy(t *testing.T) {
	t.Setenv(download.OfflineEnv, "")
	yesToAll := strings.Repeat("y\n", 16)
	repo := guideRepo(t)
	tools := []string{"brew", "go", "cmake"}
	pf := testPolicy(security.Layer{AllowNetworkDownloads: falsePtr()})

	// Unrestricted, the same answers run downloads: the cases below are not
	// vacuous.
	h := newSetupHarness(t, true, tools...)
	open, err := config.LoadWith(repo, config.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := h.runGuide(open, yesToAll, false)
	if len(downloadCommands(h.runner.ran)) == 0 || len(h.provision) == 0 {
		t.Fatalf("unrestricted: ran %v and provisioned %v, want downloads to refuse below\n%s", h.runner.ran, h.provision, out)
	}

	cases := []struct {
		name, reason string
		offline      bool
		policy       security.PolicyFile
	}{
		{name: download.OfflineEnv, reason: download.OfflineEnv, offline: true},
		{name: "policy", reason: pf.Path, policy: pf},
	}
	for _, c := range cases {
		for _, interactive := range []bool{true, false} {
			if c.offline {
				t.Setenv(download.OfflineEnv, "1")
			} else {
				t.Setenv(download.OfflineEnv, "")
			}
			// A fresh tree each time: a cmake configure that ran leaves a
			// compilation database that takes the C++ offer away.
			h := newSetupHarness(t, interactive, tools...)
			cfg, err := config.LoadWith(guideRepo(t), config.LoadOptions{OSPolicy: c.policy})
			if err != nil {
				t.Fatal(err)
			}
			out := h.runGuide(cfg, yesToAll, true)
			if dl := downloadCommands(h.runner.ran); len(dl) != 0 || len(h.provision) != 0 {
				t.Errorf("%s (interactive %v): ran %v and provisioned %v", c.name, interactive, dl, h.provision)
			}
			said := strings.Index(out, "Downloads are forbidden")
			if said < 0 || !strings.Contains(out[said:], c.reason) {
				t.Errorf("%s (interactive %v): the guide does not say downloads are forbidden by %s:\n%s", c.name, interactive, c.reason, out)
				continue
			}
			for _, first := range []string{"[Y/n]", "[y/N]", "$ "} {
				if i := strings.Index(out, first); i >= 0 && i < said {
					t.Errorf("%s (interactive %v): %q comes before the refusal:\n%s", c.name, interactive, first, out)
				}
			}
			if strings.Contains(out, "--yes installs") {
				t.Errorf("%s (interactive %v): the plan says --yes installs something it cannot:\n%s", c.name, interactive, out)
			}
		}
	}
	t.Setenv(download.OfflineEnv, "")

	// The executor itself refuses: an offer that downloads, or that runs a
	// forbidden repository build, is neither asked nor run, even when it
	// reaches the guide (and --yes and --allow-repo-build are given).
	locked, err := config.LoadWith(repo, config.LoadOptions{OSPolicy: testPolicy(security.Layer{
		AllowNetworkDownloads: falsePtr(), AllowRepoBuild: falsePtr(),
	})})
	if err != nil {
		t.Fatal(err)
	}
	h = newSetupHarness(t, true, tools...)
	pin, ok := indexer.PinFor(indexer.LangPython)
	if !ok {
		t.Fatal("no pinned Python indexer")
	}
	offers := []indexer.SetupItem{
		{Key: "fetch:go", Kind: indexer.SetupFetch, Language: "Go", Question: "Run go mod download?", DefaultYes: true,
			Commands: [][]string{{"go", "mod", "download"}}, Dir: repo},
		{Key: "toolchain:rust", Kind: indexer.SetupToolchain, Language: "Rust", Question: "Install rustup?",
			Commands: [][]string{{"brew", "install", "rustup"}, {"rustup", "default", "stable"}}},
		{Key: "indexer:python", Kind: indexer.SetupIndexer, Language: "Python", Question: "Install scip-python?", DefaultYes: true,
			Install: &indexer.Install{Indexer: pin.Indexer, Language: indexer.LangPython, Pin: pin, Ref: pin.Ref()}},
		{Key: "build:cpp", Kind: indexer.SetupRepoBuild, Language: "C++", Question: "Run cmake?",
			Commands: [][]string{{"cmake", "-B", t.TempDir()}}, Dir: repo},
	}
	var said bytes.Buffer
	s := &guidedSetup{
		ctx: context.Background(), g: &Global{cfg: locked}, cfg: locked, out: &said,
		in: bufio.NewReader(strings.NewReader(yesToAll)), interactive: true, yes: true, allowBuild: true,
		run: h.runner, declined: map[string]bool{}, present: map[string]bool{},
	}
	for _, it := range offers {
		s.offer(it)
	}
	if len(h.runner.ran) != 0 || len(h.provision) != 0 || s.installed != 0 {
		t.Errorf("the executor ran %v and provisioned %v under the policy", h.runner.ran, h.provision)
	}
	if strings.Contains(said.String(), "[Y/n]") || strings.Contains(said.String(), "[y/N]") {
		t.Errorf("the executor asked about an offer it may not carry out:\n%s", said.String())
	}
	for _, want := range []string{
		"Not run: downloads are forbidden (" + locked.Restrictions.DownloadsForbiddenBy + ")",
		"Not run: repository builds are forbidden (" + locked.Restrictions.RepoBuildForbiddenBy + ")",
	} {
		if !strings.Contains(said.String(), want) {
			t.Errorf("the executor does not say %q:\n%s", want, said.String())
		}
	}

	// An install the guide starts hands the restrictions to the provisioner,
	// which checks them again before it fetches anything.
	var got security.Restrictions
	setupProvision = func(_ context.Context, plan indexer.Plan, _ []indexer.Install, _ indexer.Options) ([]indexer.Installed, []indexer.ProvisionFailure) {
		got = plan.Restrictions
		return nil, nil
	}
	s.cfg = open
	s.cfg.Restrictions = security.Restrictions{RepoBuildForbiddenBy: "policy P"}
	if err := s.provision(offers[2]); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, s.cfg.Restrictions) {
		t.Errorf("the provisioner was given restrictions %+v, want %+v", got, s.cfg.Restrictions)
	}
}
