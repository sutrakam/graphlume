package indexer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// useNetLedger records into a ledger of this test's own. The ledger is
// process-wide, so a test using it is never parallel.
func useNetLedger(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "home", download.LedgerFile)
	download.SetLedger(path)
	t.Cleanup(func() { download.SetLedger("") })
	return path
}

func readNetLedger(t *testing.T, path string) []download.LedgerEntry {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // G304: a path under t.TempDir
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read the ledger: %v", err)
	}
	var out []download.LedgerEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var e download.LedgerEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("ledger line is not an entry: %q", line)
		}
		out = append(out, e)
	}
	return out
}

// TestLedgerRecordsSubprocessFetch: a program provisioning starts that may
// reach the network itself (docker pull, go install, npm) leaves a ledger line
// naming the tool, the host and what it fetches, and the line is written
// before the program starts.
func TestLedgerRecordsSubprocessFetch(t *testing.T) {
	t.Run("docker pull", func(t *testing.T) {
		path := useNetLedger(t)
		t.Setenv("DOCKER_CONFIG", t.TempDir())
		r := newFakeRunner("docker")
		var before []download.LedgerEntry
		r.handle("docker", func(c Command) (Result, error) {
			if len(c.Args) > 0 && c.Args[0] == "image" {
				return Result{ExitCode: 1}, nil
			}
			before = readNetLedger(t, path)
			return Result{}, nil
		})
		p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, RunnerKind: RunnerDocker}
		pin := dockerPinFor(t)
		if _, err := p.Ensure(context.Background(), pin); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		if len(before) != 1 {
			t.Fatalf("ledger before docker pull ran = %+v, want one line", before)
		}
		e := before[0]
		if e.Tool != "docker" || e.Host != "docker.io" || !strings.Contains(e.What, pin.Image) {
			t.Errorf("ledger line = %+v, want tool docker, host docker.io, what naming %s", e, pin.Image)
		}
	})

	t.Run("go install", func(t *testing.T) {
		path := useNetLedger(t)
		t.Setenv("GOPROXY", "https://goproxy.example.test,direct")
		r := newFakeRunner("go")
		var before []download.LedgerEntry
		r.handle("go", func(c Command) (Result, error) {
			before = readNetLedger(t, path)
			r.mu.Lock()
			r.present["scip-go"] = true
			r.mu.Unlock()
			return Result{}, nil
		})
		p := &Provisioner{Runner: r, Policy: config.ProvisionAuto}
		pin, _ := PinFor(LangGo)
		if _, err := p.Ensure(context.Background(), pin); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		if len(before) != 1 || before[0].Tool != "go" || before[0].Host != "goproxy.example.test" {
			t.Fatalf("ledger before go install ran = %+v, want one go line to goproxy.example.test", before)
		}
	})

	t.Run("an unwritable ledger stops the pull", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		download.SetLedger(filepath.Join(blocker, download.LedgerFile))
		t.Cleanup(func() { download.SetLedger("") })
		t.Setenv("DOCKER_CONFIG", t.TempDir())
		r := newFakeRunner("docker")
		r.handle("docker", func(c Command) (Result, error) {
			if len(c.Args) > 0 && c.Args[0] == "pull" {
				t.Errorf("docker pull ran although the ledger could not record it")
			}
			return Result{ExitCode: 1}, nil
		})
		p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, RunnerKind: RunnerDocker}
		if _, err := p.Ensure(context.Background(), dockerPinFor(t)); err == nil || !strings.Contains(err.Error(), "network ledger") {
			t.Fatalf("Ensure error = %v, want a network ledger error", err)
		}
	})
}

// TestFetchHosts: the host each package manager is recorded as reaching.
func TestFetchHosts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ got, want string }{
		{imageHost("sourcegraph/scip-java"), "docker.io"},
		{imageHost("node"), "docker.io"},
		{imageHost("ghcr.io/o/img"), "ghcr.io"},
		{imageHost("registry.example.test:5000/img"), "registry.example.test"},
		{imageHost("localhost/img"), "localhost"},
		{goFetchHost(nil, "github.com/x/y"), "proxy.golang.org"},
		{goFetchHost([]string{"GOPROXY=direct"}, "github.com/x/y"), "github.com"},
		{goFetchHost([]string{"GOPROXY=off"}, "github.com/x/y"), ""},
		{goFetchHost([]string{"GOPROXY=,"}, "github.com/x/y"), "proxy.golang.org"},
		{npmFetchHost(nil), "registry.npmjs.org"},
		{npmFetchHost([]string{"NPM_CONFIG_REGISTRY=https://npm.example.test/"}), "npm.example.test"},
	} {
		if tc.got != tc.want {
			t.Errorf("host = %q, want %q", tc.got, tc.want)
		}
	}
}
