package indexer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

func forbidding(t *testing.T, l security.Layer) security.Restrictions {
	t.Helper()
	r, rejected := security.Merge(l)
	if len(rejected) != 0 {
		t.Fatalf("rejected: %+v", rejected)
	}
	return r
}

func falsep() *bool { f := false; return &f }

// TestPolicyForbidsIndexerProvisioning: under allow_network_downloads: false
// a missing indexer is refused on every channel before anyone is asked and
// before any request or command, whatever the provisioning setting and
// --yes say, and the error names the layer that forbids it.
func TestPolicyForbidsIndexerProvisioning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(download.OfflineEnv, "")
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte("binary"))
	}))
	defer ts.Close()

	r := forbidding(t, security.Layer{Name: "policy /etc/graphlume/policy.json", AllowNetworkDownloads: falsep()})
	var asked int
	prompt := func(context.Context, ProvisionRequest) (bool, error) { asked++; return true, nil }
	pins := []Pin{
		{Indexer: SCIPClang, Language: LangCPP, Version: "0.5.0", Binary: "scip-clang", Channel: ChannelStandaloneRelease,
			ReleaseURL: ts.URL, ReleaseSHA256: sha256Of("binary")},
		{Indexer: SCIPGo, Language: LangGo, Version: "v0.1.0", Binary: "scip-go", Channel: ChannelGoInstall, Module: "example.com/scip-go"},
	}
	for _, pin := range pins {
		for _, policy := range []config.ProvisionPolicy{config.ProvisionAuto, config.ProvisionPrompt} {
			run := newFakeRunner("go")
			p := &Provisioner{Runner: run, Policy: policy, Prompt: prompt, AssumeYes: true, Audit: &MemoryAudit{}, Restrictions: r}
			_, err := p.Ensure(context.Background(), pin)
			if !errors.Is(err, security.ErrRestricted) || !strings.Contains(err.Error(), "/etc/graphlume/policy.json") {
				t.Errorf("%s/%s: err = %v, want a restriction naming the policy", pin.Indexer, policy, err)
			}
			if len(run.calls()) != 0 {
				t.Errorf("%s/%s: ran %d commands under the policy", pin.Indexer, policy, len(run.calls()))
			}
		}
	}

	// The restriction reaches the provisioner from the configuration, on
	// the path `graphlume indexers install` and resolve take.
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.ProvisionPolicy = config.ProvisionAuto
	cfg.Restrictions = r
	plan := Plan{RepoRoot: cfg.RepoRoot, ProvisionPolicy: config.ProvisionAuto, Restrictions: cfg.Restrictions}
	_, failed := Provision(context.Background(), plan, []Install{{Indexer: SCIPClang, Language: LangCPP, Pin: pins[0]}},
		Options{Runner: newFakeRunner(), Prompt: prompt, AssumeYes: true})
	if len(failed) != 1 || !errors.Is(failed[0].Err, security.ErrRestricted) {
		t.Errorf("Provision under the policy: failures %+v, want the one install refused", failed)
	}

	if asked != 0 || atomic.LoadInt32(&calls) != 0 {
		t.Errorf("asked %d times and made %d requests under the policy", asked, calls)
	}

	// The shared download path refuses on its own too.
	err := download.Verified(context.Background(), download.Request{URL: ts.URL, SHA256: sha256Of("binary"),
		Dest: filepath.Join(t.TempDir(), "x"), What: "x", Restrictions: r})
	if !errors.Is(err, security.ErrRestricted) || atomic.LoadInt32(&calls) != 0 {
		t.Errorf("download.Verified under the policy: %v, %d requests", err, calls)
	}
}

// TestPlanClampsRepoBuildToTheRestrictions: --allow-repo-build cannot reach
// a plan when a layer forbids repository builds.
func TestPlanClampsRepoBuildToTheRestrictions(t *testing.T) {
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.Accuracy = config.AccuracyFast
	cfg.Restrictions = forbidding(t, security.Layer{Name: "policy P", AllowRepoBuild: falsep()})
	plan, err := NewPlanWith(context.Background(), cfg.RepoRoot, cfg, Options{AllowRepoBuild: true, Runner: newFakeRunner()})
	if err != nil {
		t.Fatal(err)
	}
	if plan.AllowRepoBuild {
		t.Error("the plan allows a repository build the policy forbids")
	}
	cfg.Restrictions = security.Restrictions{}
	if plan, _ := NewPlanWith(context.Background(), cfg.RepoRoot, cfg, Options{AllowRepoBuild: true, Runner: newFakeRunner()}); !plan.AllowRepoBuild {
		t.Error("--allow-repo-build was lost with nothing forbidding it")
	}
}

// TestIndexerSetupGuideHonoursOfflineAndPolicy: `graphlume init`'s setup
// guide makes no offer that would download anything when GRAPHLUME_OFFLINE
// is set or a restriction forbids downloads, and no offer to run the
// repository's build when a restriction forbids that. Offers that need
// neither are still made.
func TestIndexerSetupGuideHonoursOfflineAndPolicy(t *testing.T) {
	t.Setenv(download.OfflineEnv, "")
	root := writeTree(t, "CMakeLists.txt", "go.mod")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n\nrequire rsc.io/quote v1.5.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := Plan{
		RepoRoot: root,
		Accuracy: config.AccuracyAuto, ProvisionPolicy: config.ProvisionPrompt,
		Steps: []Step{
			{Project: Project{Language: LangGo, Dir: ".", Markers: []string{"go.mod"}}},
			{Project: Project{Language: LangPython, Dir: "."}, Pin: mustPin(t, LangPython), Indexer: SCIPPython, NeedsProvision: true},
			{Project: Project{Language: LangCSharp, Dir: "."}, Pin: mustPin(t, LangCSharp), Indexer: SCIPDotnet,
				MissingTools: []Tool{ToolDotnet}, Blocked: true},
			{Project: Project{Language: LangCPP, Dir: ".", Markers: []string{"CMakeLists.txt"}}, Pin: mustPin(t, LangCPP), Blocked: true},
		},
	}
	env := SetupEnv{GOOS: "darwin", Home: "/h", LookPath: func(n string) (string, error) {
		if n == "brew" || n == "cmake" || n == "go" {
			return "/x/" + n, nil
		}
		return "", errors.New("no")
	}}
	kinds := func(items []SetupItem) map[SetupKind]int {
		out := map[SetupKind]int{}
		for _, it := range items {
			out[it.Kind]++
		}
		return out
	}

	open := kinds(SetupItems(plan, env))
	for _, k := range []SetupKind{SetupFetch, SetupIndexer, SetupToolchain, SetupRepoBuild} {
		if open[k] == 0 {
			t.Fatalf("without restrictions there is no %s offer to withhold: %v", k, open)
		}
	}
	if plan.DownloadsForbiddenBy() != "" {
		t.Fatalf("downloads forbidden with nothing set: %q", plan.DownloadsForbiddenBy())
	}

	checkNoDownloads := func(name string, items []SetupItem) {
		t.Helper()
		for _, it := range items {
			if it.downloads() {
				t.Errorf("%s: offered %s (%s), which downloads", name, it.Key, it.Kind)
			}
		}
		if k := kinds(items); k[SetupRepoBuild] != 1 {
			t.Errorf("%s: the repository build, which downloads nothing, was withheld too: %v", name, k)
		}
	}

	t.Setenv(download.OfflineEnv, "1")
	checkNoDownloads("GRAPHLUME_OFFLINE=1", SetupItems(plan, env))
	if !strings.Contains(plan.DownloadsForbiddenBy(), download.OfflineEnv) {
		t.Errorf("DownloadsForbiddenBy = %q, want it to name %s", plan.DownloadsForbiddenBy(), download.OfflineEnv)
	}
	t.Setenv(download.OfflineEnv, "")

	locked := plan
	locked.Restrictions = forbidding(t, security.Layer{Name: "policy P", AllowNetworkDownloads: falsep()})
	checkNoDownloads("policy", SetupItems(locked, env))
	if locked.DownloadsForbiddenBy() != "policy P" {
		t.Errorf("DownloadsForbiddenBy = %q, want the policy", locked.DownloadsForbiddenBy())
	}

	noBuild := plan
	noBuild.Restrictions = forbidding(t, security.Layer{Name: "policy P", AllowRepoBuild: falsep()})
	k := kinds(SetupItems(noBuild, env))
	if k[SetupRepoBuild] != 0 || k[SetupBuildConsent] != 0 {
		t.Errorf("repository build offered under allow_repo_build: false: %v", k)
	}
	if k[SetupIndexer] == 0 || k[SetupFetch] == 0 {
		t.Errorf("offers that run no repository build were withheld: %v", k)
	}
}
