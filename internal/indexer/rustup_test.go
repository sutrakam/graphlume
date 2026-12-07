package indexer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestRustupWhichFindsTheRealBinaryWithoutAutoInstall(t *testing.T) {
	real := filepath.Join(t.TempDir(), "rust-analyzer")
	_ = os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755)
	r := newFakeRunner("rustup", "rust-analyzer")
	var env []string
	r.handlers["rustup"] = func(c Command) (Result, error) {
		env = c.Env
		return Result{Stdout: []byte(real + "\n")}, nil
	}
	r.handlers["rust-analyzer"] = func(c Command) (Result, error) {
		if c.Path != real {
			return Result{ExitCode: 1, Stderr: []byte("error: Unknown binary 'rust-analyzer' in official toolchain")}, nil
		}
		return Result{Stdout: []byte("rust-analyzer 1.91.0\n")}, nil
	}
	pin := Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Binary: "rust-analyzer", Channel: ChannelUser, VersionArgs: []string{"--version"}}
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	inst, ok := p.Available(context.Background(), pin)
	if !ok || inst.Path != real {
		t.Fatalf("Available = %+v, %v", inst, ok)
	}
	if !slices.Contains(env, "RUSTUP_AUTO_INSTALL=0") {
		t.Fatalf("rustup which ran without RUSTUP_AUTO_INSTALL=0: %v", env)
	}
}

func TestRustupWhichMissingComponentIsUnavailable(t *testing.T) {
	r := newFakeRunner("rustup", "rust-analyzer")
	r.handlers["rustup"] = func(Command) (Result, error) {
		return Result{ExitCode: 1, Stderr: []byte("error: 'rust-analyzer' is not installed for the toolchain")}, nil
	}
	r.handlers["rust-analyzer"] = func(Command) (Result, error) { return Result{ExitCode: 1}, nil }
	pin := Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Binary: "rust-analyzer", Channel: ChannelUser, VersionArgs: []string{"--version"}}
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	if _, ok := p.Available(context.Background(), pin); ok {
		t.Fatal("a proxy with no component was reported available")
	}
}

func pinnedRA() Pin {
	return Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Version: "2026-11-16", Binary: "rust-analyzer",
		Channel: ChannelStandaloneRelease, ReleaseArchive: ArchiveGz, VersionArgs: []string{"--version"}}
}

func writePinnedRA(t *testing.T) string {
	t.Helper()
	t.Setenv(ToolchainDirEnv, t.TempDir())
	own := filepath.Join(ToolchainDir(SCIPRustAnalyzer, "2026-11-16"), "bin", "rust-analyzer")
	_ = os.MkdirAll(filepath.Dir(own), 0o750)
	_ = os.WriteFile(own, []byte("#!/bin/sh\n"), 0o755)
	return own
}

func TestRustAnalyzerFallsBackToThePinnedBinaryWhenTheProxyHasNoComponent(t *testing.T) {
	own := writePinnedRA(t)
	r := newFakeRunner("rustup", "rust-analyzer")
	r.handlers["rustup"] = func(Command) (Result, error) {
		return Result{ExitCode: 1, Stderr: []byte("error: 'rust-analyzer' is not installed for the toolchain")}, nil
	}
	r.handlers["rust-analyzer"] = func(c Command) (Result, error) {
		if c.Path != own {
			return Result{ExitCode: 1}, nil
		}
		return Result{Stdout: []byte("rust-analyzer 1.93.0\n")}, nil
	}
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	if inst, ok := p.Available(context.Background(), pinnedRA()); !ok || inst.Path != own {
		t.Fatalf("Available = %+v, %v; want the pinned binary", inst, ok)
	}
}

func TestRustAnalyzerPrefersRustupsOwnOverThePinnedOne(t *testing.T) {
	writePinnedRA(t)
	real := filepath.Join(t.TempDir(), "rust-analyzer")
	_ = os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755)
	r := newFakeRunner("rustup", "rust-analyzer")
	r.handlers["rustup"] = func(Command) (Result, error) { return Result{Stdout: []byte(real + "\n")}, nil }
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	if inst, ok := p.Available(context.Background(), pinnedRA()); !ok || inst.Path != real {
		t.Fatalf("Available = %+v, %v; want rustup's own", inst, ok)
	}
}

func TestRustAnalyzerOnPathWinsOverThePinnedOneWithoutRustup(t *testing.T) {
	own := writePinnedRA(t)
	r := newFakeRunner("rust-analyzer") // a Homebrew or source build; no rustup
	r.handlers["rust-analyzer"] = func(Command) (Result, error) {
		return Result{Stdout: []byte("rust-analyzer 1.95.0\n")}, nil
	}
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	inst, ok := p.Available(context.Background(), pinnedRA())
	if !ok || inst.Path != fakeBin("rust-analyzer") || inst.Version != "rust-analyzer 1.95.0" {
		t.Fatalf("Available = %+v, %v; want the user's own on PATH, not %s", inst, ok, own)
	}
}

func TestRustAnalyzerOnPathThatCannotRunFallsBackToThePinnedOneWithoutRustup(t *testing.T) {
	own := writePinnedRA(t)
	r := newFakeRunner("rust-analyzer")
	r.handlers["rust-analyzer"] = func(c Command) (Result, error) {
		if c.Path != own {
			return Result{ExitCode: 1}, nil
		}
		return Result{Stdout: []byte("rust-analyzer 1.93.0\n")}, nil
	}
	p := &Provisioner{Runner: r, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	if inst, ok := p.Available(context.Background(), pinnedRA()); !ok || inst.Path != own {
		t.Fatalf("Available = %+v, %v; want the pinned binary", inst, ok)
	}
}

// M6: rustup reads a rust-toolchain.toml in its working directory, so the
// question is asked from the temporary directory, as every probe is, and a
// repository's toolchain file cannot change the answer or install anything.
func TestRustupWhichRunsOutsideTheProject(t *testing.T) {
	r := newFakeRunner("rustup")
	var dir string
	r.handlers["rustup"] = func(c Command) (Result, error) {
		dir = c.Dir
		return Result{ExitCode: 1}, nil
	}
	_, _ = rustupWhich(context.Background(), r, &MemoryAudit{})
	if dir != os.TempDir() {
		t.Fatalf("rustup which ran in %q, want %q", dir, os.TempDir())
	}
}
