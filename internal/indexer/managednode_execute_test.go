package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// serveManagedNode points the host's managed Node pin at a local server
// holding a fake Node release, and gives every test its own toolchain
// directory.
func serveManagedNode(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script stands in for node")
	}
	key := runtime.GOOS + "/" + runtime.GOARCH
	if _, ok := managedNodePins[key]; !ok || muslHost() {
		t.Skip("no managed Node for this platform")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv(download.OfflineEnv, "")
	body := fakeNodeTarball(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256([]byte(body))
	saved := managedNodePins
	t.Cleanup(func() { managedNodePins = saved })
	managedNodePins = map[string]nodePin{key: {Version: "99.0.0",
		URL: srv.URL + "/node-v99.0.0.tar.gz", SHA256: hex.EncodeToString(sum[:])}}
}

func tsRepo(t *testing.T) string {
	t.Helper()
	return writeRepo(t, map[string]string{
		"package.json":  `{"name":"x"}`,
		"tsconfig.json": "{}",
		"a.ts":          "export const a = 1\n",
	})
}

func managedNodeConfig(root string, mode config.AccuracyMode) config.Config {
	cfg := testConfig(root, mode)
	cfg.IndexerManagedNode = true
	cfg.ProvisionPolicy = config.ProvisionAuto
	return cfg
}

// H1: with managed_node on and no Node on disk yet, one Execute installs the
// managed Node and runs the TypeScript indexer, in auto and exact alike.
func TestExecuteProvisionsManagedNodeAndRunsInOnePass(t *testing.T) {
	for _, mode := range []config.AccuracyMode{config.AccuracyAuto, config.AccuracyExact} {
		t.Run(string(mode), func(t *testing.T) {
			serveManagedNode(t)
			root := tsRepo(t)
			r := newFakeRunner()
			r.install("scip-typescript")
			plan, err := NewPlanWith(context.Background(), root, managedNodeConfig(root, mode), Options{Runner: r})
			if err != nil {
				t.Fatal(err)
			}
			if !plan.NeedsNode() {
				t.Fatal("NeedsNode() = false for a plan waiting on Node")
			}
			res, err := Execute(context.Background(), plan, Options{Runner: r})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if len(res.Indexes) != 1 || len(res.Skipped) != 0 {
				t.Fatalf("indexes %+v skipped %+v", res.Indexes, res.Skipped)
			}
			if ManagedNodeBin() == "" {
				t.Fatal("managed Node was not installed")
			}
			CleanupOutput(res.OutputDir)
		})
	}
}

// H1: when the managed Node cannot be installed, auto skips the steps that
// needed it, saying Node is missing, and exact fails naming Node.
func TestExecuteManagedNodeFailureSkipsOrFails(t *testing.T) {
	serveManagedNode(t)
	t.Setenv(download.OfflineEnv, "")
	managedNodePins[runtime.GOOS+"/"+runtime.GOARCH] = nodePin{Version: "99.0.0", URL: "https://example.invalid/node.tar.gz", SHA256: strings.Repeat("0", 64)}
	root := tsRepo(t)
	r := newFakeRunner()
	r.install("scip-typescript")

	plan, err := NewPlanWith(context.Background(), root, managedNodeConfig(root, config.AccuracyAuto), Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Execute(context.Background(), plan, Options{Runner: r})
	if err != nil {
		t.Fatalf("auto: %v", err)
	}
	if len(res.Indexes) != 0 || len(res.Skipped) != 1 || len(res.Skipped[0].MissingTools) != 1 || res.Skipped[0].MissingTools[0] != ToolNode {
		t.Fatalf("auto: indexes %+v skipped %+v", res.Indexes, res.Skipped)
	}

	plan, err = NewPlanWith(context.Background(), root, managedNodeConfig(root, config.AccuracyExact), Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Execute(context.Background(), plan, Options{Runner: r}); err == nil || !strings.Contains(err.Error(), "Node") {
		t.Fatalf("exact: err = %v, want one naming Node", err)
	}
}

// H2: a system Node older than MinNodeMajor counts as missing Node: the plan
// says it needs Node, and with managed_node on Execute installs one.
func TestOldSystemNodeIsReplacedByManagedNode(t *testing.T) {
	serveManagedNode(t)
	root := tsRepo(t)
	r := newFakeRunner("node")
	r.handle("node", func(Command) (Result, error) { return Result{Stdout: []byte("v16.20.2\n")}, nil })
	r.install("scip-typescript")

	off := testConfig(root, config.AccuracyAuto)
	plan, err := NewPlanWith(context.Background(), root, off, Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.NeedsNode() {
		t.Fatalf("NeedsNode() = false with Node 16: %+v", plan.Steps)
	}

	plan, err = NewPlanWith(context.Background(), root, managedNodeConfig(root, config.AccuracyExact), Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Execute(context.Background(), plan, Options{Runner: r})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(res.Indexes) != 1 || ManagedNodeBin() == "" {
		t.Fatalf("indexes %+v, managed Node %q", res.Indexes, ManagedNodeBin())
	}
	CleanupOutput(res.OutputDir)
}

// A plan that needs no Node does not download one.
func TestExecuteDoesNotInstallManagedNodeNobodyNeeds(t *testing.T) {
	serveManagedNode(t)
	root := writeRepo(t, map[string]string{"go.mod": "module x\n", "a.go": "package x\n"})
	r := newFakeRunner("go")
	r.install("scip-go")
	plan, err := NewPlanWith(context.Background(), root, managedNodeConfig(root, config.AccuracyAuto), Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Execute(context.Background(), plan, Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	CleanupOutput(res.OutputDir)
	if ManagedNodeBin() != "" {
		t.Fatal("managed Node installed for a Go-only repository")
	}
}
