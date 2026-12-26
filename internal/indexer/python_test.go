package indexer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPythonIndexerNoPathPrefixAndEnvWiring(t *testing.T) {
	repo := t.TempDir()
	backendDir := filepath.Join(repo, "backend", "python")
	svcDir := filepath.Join(backendDir, "orders-service")
	sharedDir := filepath.Join(backendDir, "shared-service")
	venvDir := filepath.Join(svcDir, ".venv")
	binDir := filepath.Join(venvDir, "bin")

	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Create mock pip in venv
	pipFile := filepath.Join(binDir, "pip")
	if err := os.WriteFile(pipFile, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	exec := Executor{RunnerKind: "native", AllowRepoBuild: true}
	inst := Installed{Indexer: SCIPPython, Path: "scip-python"}
	p := Project{Language: LangPython, Dir: "backend/python/orders-service"}
	outDir := filepath.Join(repo, ".graphlume", "scip")
	indexPath := filepath.Join(outDir, "python-orders-service.scip")

	cmd, err := exec.command(inst, p, p.Dir, svcDir, repo, outDir, indexPath)
	if err != nil {
		t.Fatalf("exec.Command failed: %v", err)
	}

	// 1. Verify --path-prefix is NOT in arguments
	for _, arg := range cmd.Args {
		if arg == "--path-prefix" {
			t.Errorf("scip-python arguments must not include --path-prefix, got args: %v", cmd.Args)
		}
	}

	// 2. Verify VIRTUAL_ENV is set to venvDir
	var hasVenv, hasPath, hasPyPath bool
	for _, e := range cmd.Env {
		if e == "VIRTUAL_ENV="+venvDir {
			hasVenv = true
		}
		if strings.HasPrefix(e, "PATH=") && strings.Contains(e, binDir) {
			hasPath = true
		}
		if strings.HasPrefix(e, "PYTHONPATH=") && strings.Contains(e, sharedDir) {
			hasPyPath = true
		}
	}
	if !hasVenv {
		t.Errorf("missing or incorrect VIRTUAL_ENV in env: %v", cmd.Env)
	}
	if !hasPath {
		t.Errorf("missing venv bin in PATH in env: %v", cmd.Env)
	}
	if !hasPyPath {
		t.Errorf("missing shared-service in PYTHONPATH in env: %v", cmd.Env)
	}

	// 3. Since pip is present in venv, --environment [] should NOT be passed
	for _, arg := range cmd.Args {
		if arg == "--environment" {
			t.Errorf("scip-python with venv pip should not suppress environment, got args: %v", cmd.Args)
		}
	}
}

func TestPythonIndexerSiblingVenvFallback(t *testing.T) {
	repo := t.TempDir()
	backendDir := filepath.Join(repo, "backend", "python")
	svcDir := filepath.Join(backendDir, "accounts-service")
	siblingDir := filepath.Join(backendDir, "catalog-service")
	siblingVenv := filepath.Join(siblingDir, ".venv")
	siblingBin := filepath.Join(siblingVenv, "bin")

	if err := os.MkdirAll(svcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(siblingBin, 0o755); err != nil {
		t.Fatal(err)
	}

	found := findPythonVenv(svcDir, repo)
	if found != siblingVenv {
		t.Errorf("findPythonVenv = %q, want sibling venv %q", found, siblingVenv)
	}
}

// pythonRepoWithVenv lays out a service with a committed .venv holding a pip,
// and a shared-service directory beside it, and returns the repository root
// and the service directory.
func pythonRepoWithVenv(t *testing.T) (repo, svcDir string) {
	t.Helper()
	repo = t.TempDir()
	svcDir = filepath.Join(repo, "backend", "python", "orders-service")
	binDir := filepath.Join(svcDir, ".venv", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "backend", "python", "shared-service"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "pip"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	return repo, svcDir
}

// A virtualenv committed to the repository is the repository's code: its pip
// and python must not run, and nothing of the checkout may reach PATH or
// PYTHONPATH, unless repository builds were agreed to and not forbidden.
func TestPythonIndexerIgnoresRepoVenvWithoutConsent(t *testing.T) {
	for name, exec := range map[string]*Executor{
		"no consent": {RunnerKind: RunnerNative},
		"forbidden":  {RunnerKind: RunnerNative, AllowRepoBuild: true, Restrictions: forbidBuilds},
	} {
		t.Run(name, func(t *testing.T) {
			repo, svcDir := pythonRepoWithVenv(t)
			inst := Installed{Indexer: SCIPPython, Path: "scip-python"}
			p := Project{Language: LangPython, Dir: "backend/python/orders-service"}
			outDir := t.TempDir()
			cmd, err := exec.command(inst, p, p.Dir, svcDir, repo, outDir, filepath.Join(outDir, "x.scip"))
			if err != nil {
				t.Fatal(err)
			}
			for _, kv := range cmd.Env {
				k, v, _ := strings.Cut(kv, "=")
				switch {
				case k == "VIRTUAL_ENV" && strings.HasPrefix(v, repo):
					t.Errorf("VIRTUAL_ENV points into the repository: %s", kv)
				case (k == "PATH" || k == "PYTHONPATH") && strings.Contains(v, repo):
					t.Errorf("%s carries a repository directory: %s", k, v)
				}
			}
			if !hasArg(cmd.Args, "--environment") {
				t.Errorf("--environment missing, scip-python would run pip discovery: %v", cmd.Args)
			}
		})
	}
}

// A committed .venv that is a symbolic link out of the repository is not the
// repository's environment and is never chosen, nor is a venv whose bin is.
func TestFindPythonVenvRejectsLinkOutOfRepository(t *testing.T) {
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(repo, ".venv")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if got := findPythonVenv(repo, repo); got != "" {
		t.Errorf("findPythonVenv = %q, want none for a link out of the repository", got)
	}

	inner := filepath.Join(repo, "venv")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "bin"), filepath.Join(inner, "bin")); err != nil {
		t.Fatal(err)
	}
	if got := findPythonVenv(repo, repo); got != "" {
		t.Errorf("findPythonVenv = %q, want none for a bin linked out of the repository", got)
	}
}
