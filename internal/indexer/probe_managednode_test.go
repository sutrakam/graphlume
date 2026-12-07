package indexer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// M3: a version probe finds the managed Node: scip-typescript and
// scip-python are scripts that run `exec node`.
func TestProbeCommandPutsManagedNodeOnPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stands in for node")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	bin := filepath.Join(ToolchainDir(Indexer("node"), ManagedNodeVersion), "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // test stand-in executable
		t.Fatal(err)
	}
	if ManagedNodeBin() != bin {
		t.Skip("no managed Node for this platform")
	}
	cmd := probeCommand(fakeBin("scip-typescript"), []string{"--version"})
	for _, kv := range cmd.Env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			if !strings.HasPrefix(v, bin+string(os.PathListSeparator)) && v != bin {
				t.Fatalf("PATH = %q, want it to start with %q", v, bin)
			}
			return
		}
	}
	t.Fatal("no PATH in the probe environment")
}

// M3: an indexer that cannot answer its version probe is broken, not ready.
func TestAvailableRejectsAnIndexerWhoseProbeFails(t *testing.T) {
	r := newFakeRunner("scip-typescript")
	r.handle("scip-typescript", func(Command) (Result, error) {
		return Result{ExitCode: 127, Stderr: []byte("env: node: No such file or directory\n")}, nil
	})
	prov := &Provisioner{Runner: r, Policy: config.ProvisionAuto}
	pin, _ := PinFor(LangTypeScript)
	if inst, ok := prov.Available(context.Background(), pin); ok {
		t.Fatalf("a binary that cannot run reported ready: %+v", inst)
	}
}

// M3: npm run by GraphLume trusts the CA file GraphLume was given.
func TestLegacyNPMGetsTheCAFile(t *testing.T) {
	// ChildEnv keeps a NODE_EXTRA_CA_CERTS the user set, which would replace
	// the value this test looks for. Set empty, it would still count as set
	// (ChildEnv matches the name), so it is removed; t.Setenv restores it.
	t.Setenv("NODE_EXTRA_CA_CERTS", "")
	if err := os.Unsetenv("NODE_EXTRA_CA_CERTS"); err != nil {
		t.Fatal(err)
	}
	t.Setenv(download.CAFileEnv, "/etc/ssl/corp.pem")
	r := newFakeRunner("npm")
	r.handle("npm", func(Command) (Result, error) { return Result{ExitCode: 1}, nil })
	prov := &Provisioner{Runner: r, Policy: config.ProvisionAuto}
	pin, _ := PinFor(LangTypeScript)
	_, _ = prov.packVerified(context.Background(), fakeBin("npm"), t.TempDir(), pin, "x", "1.0.0", strings.Repeat("0", 64))
	calls := r.calls()
	if len(calls) == 0 {
		t.Fatal("npm was not run")
	}
	for _, kv := range calls[0].Env {
		if kv == "NODE_EXTRA_CA_CERTS=/etc/ssl/corp.pem" {
			return
		}
	}
	t.Fatal("npm pack ran without NODE_EXTRA_CA_CERTS")
}
