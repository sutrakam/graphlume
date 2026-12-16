package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// newRepo makes a directory that looks enough like a Git repository for the
// hook installer, without shelling out to git.
func newRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git", "hooks"), 0o755); err != nil {
		t.Fatalf("create .git/hooks: %v", err)
	}
	return root
}

func readHook(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".git", "hooks", "post-commit"))
	if err != nil {
		t.Fatalf("read hook: %v", err)
	}
	return string(data)
}

func TestInstallCommitHook(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		existing string // "" means no file
		want     func(t *testing.T, st HookState, body string)
	}{
		{
			name:     "creates the hook when none exists",
			existing: "",
			want: func(t *testing.T, st HookState, body string) {
				if !st.Installed || st.Appended || st.AlreadyCurrent {
					t.Errorf("state = %+v, want a fresh install", st)
				}
				if !strings.HasPrefix(body, "#!/bin/sh\n") {
					t.Errorf("hook lacks a shebang:\n%s", body)
				}
				if !strings.Contains(body, hookBegin) || !strings.Contains(body, hookEnd) {
					t.Error("managed markers missing")
				}
			},
		},
		{
			name:     "appends to an existing hook without destroying it",
			existing: "#!/bin/sh\necho \"someone else's hook\"\n",
			want: func(t *testing.T, st HookState, body string) {
				if !st.Appended {
					t.Errorf("state = %+v, want Appended", st)
				}
				if !strings.Contains(body, "someone else's hook") {
					t.Fatalf("the pre-existing hook was destroyed:\n%s", body)
				}
				if strings.Index(body, "someone else's hook") > strings.Index(body, hookBegin) {
					t.Error("GraphLume's block was inserted before the existing content")
				}
			},
		},
		{
			name:     "is idempotent — installing twice leaves one block",
			existing: "",
			want:     func(t *testing.T, _ HookState, _ string) { /* checked below */ },
		},
		{
			name:     "replaces a stale managed block rather than stacking a second",
			existing: "#!/bin/sh\nkeep-me\n" + hookBegin + "\nold-and-wrong\n" + hookEnd + "\n",
			want: func(t *testing.T, st HookState, body string) {
				if got := strings.Count(body, hookBegin); got != 1 {
					t.Errorf("hookBegin appears %d times, want 1:\n%s", got, body)
				}
				if strings.Contains(body, "old-and-wrong") {
					t.Error("the stale block survived")
				}
				if !strings.Contains(body, "keep-me") {
					t.Error("unmanaged content was lost")
				}
				_ = st
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := newRepo(t)
			path := filepath.Join(root, ".git", "hooks", "post-commit")
			if tc.existing != "" {
				if err := os.WriteFile(path, []byte(tc.existing), 0o755); err != nil {
					t.Fatalf("seed hook: %v", err)
				}
			}
			st, err := InstallCommitHook(root, "/usr/local/bin/graphlume")
			if err != nil {
				t.Fatalf("install: %v", err)
			}
			tc.want(t, st, readHook(t, root))

			// Every case must also be idempotent.
			before := readHook(t, root)
			st2, err := InstallCommitHook(root, "/usr/local/bin/graphlume")
			if err != nil {
				t.Fatalf("second install: %v", err)
			}
			if after := readHook(t, root); after != before {
				t.Errorf("second install changed the file:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			if !st2.AlreadyCurrent {
				t.Errorf("second install state = %+v, want AlreadyCurrent", st2)
			}
		})
	}
}

func TestInstallCommitHookIsExecutable(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no POSIX execute bit; Git runs hooks through its own shell")
	}
	root := newRepo(t)
	// A non-executable file already there: Git would silently never run it.
	path := filepath.Join(root, ".git", "hooks", "post-commit")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexisting\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := InstallCommitHook(root, "graphlume"); err != nil {
		t.Fatalf("install: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("hook mode = %v, want the execute bit set", info.Mode().Perm())
	}
}

func TestUninstallCommitHook(t *testing.T) {
	t.Parallel()

	t.Run("removes the file when GraphLume wrote all of it", func(t *testing.T) {
		t.Parallel()
		root := newRepo(t)
		if _, err := InstallCommitHook(root, "graphlume"); err != nil {
			t.Fatalf("install: %v", err)
		}
		removed, err := UninstallCommitHook(root)
		if err != nil {
			t.Fatalf("uninstall: %v", err)
		}
		if !removed {
			t.Fatal("removed = false, want true")
		}
		if _, err := os.Stat(filepath.Join(root, ".git", "hooks", "post-commit")); !os.IsNotExist(err) {
			t.Error("a hook containing nothing but our block should be deleted")
		}
	})

	t.Run("keeps another author's hook intact", func(t *testing.T) {
		t.Parallel()
		root := newRepo(t)
		path := filepath.Join(root, ".git", "hooks", "post-commit")
		const theirs = "#!/bin/sh\nmake lint\n"
		if err := os.WriteFile(path, []byte(theirs), 0o755); err != nil {
			t.Fatalf("seed: %v", err)
		}
		if _, err := InstallCommitHook(root, "graphlume"); err != nil {
			t.Fatalf("install: %v", err)
		}
		if _, err := UninstallCommitHook(root); err != nil {
			t.Fatalf("uninstall: %v", err)
		}
		got := readHook(t, root)
		if strings.Contains(got, hookBegin) {
			t.Error("our block survived uninstall")
		}
		if !strings.Contains(got, "make lint") {
			t.Fatalf("their hook was damaged: %q", got)
		}
	})

	t.Run("is a no-op when nothing is installed", func(t *testing.T) {
		t.Parallel()
		root := newRepo(t)
		removed, err := UninstallCommitHook(root)
		if err != nil {
			t.Fatalf("uninstall: %v", err)
		}
		if removed {
			t.Error("removed = true, want false for an absent hook")
		}
	})
}

func TestCommitHookStatus(t *testing.T) {
	t.Parallel()
	root := newRepo(t)

	if st := CommitHookStatus(root); st.Installed {
		t.Error("reported installed before anything was written")
	}
	if _, err := InstallCommitHook(root, "graphlume"); err != nil {
		t.Fatalf("install: %v", err)
	}
	if st := CommitHookStatus(root); !st.Installed {
		t.Error("reported not installed after installing")
	}

	// Status must not fail on a directory that is not a repository: the portal
	// calls it on every request and "not installed" is the honest answer.
	if st := CommitHookStatus(t.TempDir()); st.Installed {
		t.Error("a non-repository reported an installed hook")
	}
}

func TestShellQuoteHandlesAwkwardPaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in, want string
	}{
		{"/usr/local/bin/graphlume", `'/usr/local/bin/graphlume'`},
		{"/Users/a b/graphlume", `'/Users/a b/graphlume'`},
		{"/tmp/it's/graphlume", `'/tmp/it'\''s/graphlume'`},
	}
	for _, tc := range tests {
		if got := shellQuote(tc.in); got != tc.want {
			t.Errorf("shellQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHookBodyCannotFailACommit(t *testing.T) {
	t.Parallel()
	body := hookBody("/usr/local/bin/graphlume")
	// The commit must survive a missing binary, a failed index and a slow run.
	if !strings.Contains(body, "command -v") {
		t.Error("hook does not check the binary exists before calling it")
	}
	if !strings.Contains(body, ") &") {
		t.Error("hook does not run detached; a slow index would block every commit")
	}
	if !strings.Contains(body, ">/dev/null 2>&1") {
		t.Error("hook does not swallow output; noise on every commit gets it deleted")
	}
	if strings.Contains(body, "exit 1") {
		t.Error("hook can exit non-zero, which would fail the commit")
	}
}

func TestInstallCommitHookInstallsPostMergeAndCheckout(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	if _, err := InstallCommitHook(root, "graphlume"); err != nil {
		t.Fatalf("install: %v", err)
	}
	for _, name := range []string{"post-commit", "post-merge", "post-checkout", "post-rewrite"} {
		path := filepath.Join(root, ".git", "hooks", name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("expected hook %s to exist: %v", name, err)
		}
		if !strings.Contains(string(data), hookBegin) {
			t.Errorf("hook %s missing managed marker", name)
		}
	}
	if _, err := UninstallCommitHook(root); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	for _, name := range []string{"post-commit", "post-merge", "post-checkout", "post-rewrite"} {
		path := filepath.Join(root, ".git", "hooks", name)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("hook %s should be deleted after uninstall", name)
		}
	}
}

func TestHookInstallationSafetyNonShell(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	postCheckout := filepath.Join(root, ".git", "hooks", "post-checkout")
	pyContent := "#!/usr/bin/env python3\nprint('running python checkout hook')\n"
	if err := os.WriteFile(postCheckout, []byte(pyContent), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := InstallCommitHook(root, "graphlume")
	if err != nil {
		t.Fatal(err)
	}

	// Python hook must remain untouched
	content, err := os.ReadFile(postCheckout)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != pyContent {
		t.Fatalf("Python hook was corrupted with shell syntax:\n%s", string(content))
	}

	// Auxiliary script must be installed
	auxPath := postCheckout + "-graphlume"
	auxContent, err := os.ReadFile(auxPath)
	if err != nil {
		t.Fatalf("auxiliary hook not created: %v", err)
	}
	if !strings.Contains(string(auxContent), "auto-index") {
		t.Fatalf("auxiliary hook missing auto-index: %s", string(auxContent))
	}
}

// Git never runs post-checkout-graphlume on its own: an auxiliary script is
// only active once the user's own hook calls it. Until then status must not
// claim branch switches are covered, and install must say what to add.
func TestAuxiliaryHookIsInactiveUntilTheUserHookCallsIt(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	postCheckout := filepath.Join(root, ".git", "hooks", "post-checkout")
	pyContent := "#!/usr/bin/env python3\nprint('running python checkout hook')\n"
	if err := os.WriteFile(postCheckout, []byte(pyContent), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCommitHook(root, "graphlume"); err != nil {
		t.Fatal(err)
	}

	rep := AllHooksStatus(root)
	if rep.PostCheckout.Installed {
		t.Fatal("post-checkout reported installed although the Python hook never calls the auxiliary script")
	}
	if !rep.PostCheckout.NeedsWiring || rep.PostCheckout.AuxiliaryPath == "" {
		t.Fatalf("post-checkout state = %+v, want NeedsWiring with the auxiliary path", rep.PostCheckout)
	}
	if got := formatHookState(rep.PostCheckout); !strings.Contains(got, "not active") {
		t.Errorf("status line = %q, want it to say the hook is not active", got)
	}

	// Once the user's hook calls the script, it counts.
	wired := pyContent + "import subprocess, sys, os\nsubprocess.run([os.path.join(os.path.dirname(__file__), 'post-checkout-graphlume')] + sys.argv[1:])\n"
	if err := os.WriteFile(postCheckout, []byte(wired), 0o755); err != nil {
		t.Fatal(err)
	}
	rep = AllHooksStatus(root)
	if !rep.PostCheckout.Installed || rep.PostCheckout.NeedsWiring {
		t.Fatalf("post-checkout state after wiring = %+v, want installed", rep.PostCheckout)
	}
}

func TestHookInstallationSafetyTerminalExit(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	postMerge := filepath.Join(root, ".git", "hooks", "post-merge")
	shContent := "#!/bin/sh\necho 'merging'\nexit 0\n"
	if err := os.WriteFile(postMerge, []byte(shContent), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := InstallCommitHook(root, "graphlume")
	if err != nil {
		t.Fatal(err)
	}

	content, err := os.ReadFile(postMerge)
	if err != nil {
		t.Fatal(err)
	}
	str := string(content)
	exitIdx := strings.Index(str, "exit 0")
	blockIdx := strings.Index(str, hookBegin)
	if blockIdx > exitIdx {
		t.Fatalf("managed block was placed after exit 0, making it unreachable:\n%s", str)
	}
}

func TestPostCheckoutBranchGuard(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	_, err := InstallCommitHook(root, "graphlume")
	if err != nil {
		t.Fatal(err)
	}
	postCheckout := filepath.Join(root, ".git", "hooks", "post-checkout")
	content, err := os.ReadFile(postCheckout)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `"$3" = "1"`) {
		t.Fatalf("post-checkout hook missing $3 = 1 branch guard:\n%s", string(content))
	}
}

func TestAllHooksStatus(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	rep := AllHooksStatus(root)
	if rep.PostCommit.Installed || rep.PostMerge.Installed || rep.PostCheckout.Installed {
		t.Fatalf("expected uninstalled hooks in new repo, got %+v", rep)
	}

	if _, err := InstallCommitHook(root, "graphlume"); err != nil {
		t.Fatal(err)
	}
	rep = AllHooksStatus(root)
	if !rep.PostCommit.Installed || !rep.PostMerge.Installed || !rep.PostCheckout.Installed {
		t.Fatalf("expected all hooks installed, got %+v", rep)
	}
}

// The managed block is POSIX sh. A shebang is judged by its interpreter's
// name: fish, pwsh, csh and tcsh contain "sh" and run none of it.
func TestShebangsAreJudgedByTheInterpreter(t *testing.T) {
	parallelTest(t)
	cases := map[string]bool{
		"":                          true, // git runs it through sh
		"#!/bin/sh":                 true,
		"#!/usr/bin/env bash":       true,
		"#!/usr/bin/env -S zsh -e":  true,
		"#!/bin/dash":               true,
		"#!/usr/bin/env fish":       false,
		"#!/usr/bin/env pwsh":       false,
		"#!/bin/csh":                false,
		"#!/bin/tcsh -f":            false,
		"#!/usr/bin/env python3":    false,
		"#!/usr/bin/env node":       false,
		"#!/usr/bin/env FOO=1 bash": true,
	}
	for line, want := range cases {
		if got := isShellShebang(line); got != want {
			t.Errorf("isShellShebang(%q) = %v, want %v", line, got, want)
		}
	}
}

// A hook in .git/hooks is this machine's own and names the binary by its
// absolute path, so a git client with a minimal PATH still finds it; a hook
// directory in the work tree is committed and shared, and gets the bare name.
func TestHookBinaryIsAbsoluteUnlessTheHooksAreCommitted(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	if b := resolveOwnBinary(root); !filepath.IsAbs(b) {
		t.Errorf(".git/hooks: binary %q, want an absolute path", b)
	}
	if out, err := exec.Command("git", "-C", root, "config", "core.hooksPath", ".husky").CombinedOutput(); err != nil {
		t.Fatalf("set hooksPath: %v %s", err, out)
	}
	if b := resolveOwnBinary(root); b != "graphlume" {
		t.Errorf(".husky: binary %q, want the bare name", b)
	}
}

func TestResolveOwnBinaryPrefersShim(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	tmp := t.TempDir()
	cellar := filepath.Join(tmp, "Cellar", "graphlume", "1.0.0", "bin")
	shimDir := filepath.Join(tmp, "opt", "homebrew", "bin")
	if err := os.MkdirAll(cellar, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(cellar, "graphlume")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(shimDir, "graphlume")
	if err := os.Symlink(target, shim); err != nil {
		t.Fatal(err)
	}
	got := resolveOwnBinaryFrom(root, shim, tmp, func(string) (string, error) {
		return "", os.ErrNotExist
	})
	if got != shim {
		t.Errorf("resolveOwnBinaryFrom = %q, want shim %q", got, shim)
	}
}

func TestHooksStatusFlagsMissingBinary(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	missing := filepath.Join(t.TempDir(), "gone", "graphlume")
	if _, err := InstallCommitHook(root, missing); err != nil {
		t.Fatal(err)
	}
	rep := AllHooksStatus(root)
	if !rep.PostCommit.BinaryMissing {
		t.Fatalf("PostCommit.BinaryMissing = false, want true")
	}
	if rep.PostCommit.Healthy() {
		t.Fatalf("PostCommit.Healthy() = true, want false")
	}

	g := &Global{cfg: config.Config{RepoRoot: root}}
	var out bytes.Buffer
	cmd := newHooksStatusCmd(g)
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "hook binary missing: "+missing) {
		t.Errorf("hooks status output = %q, want 'hook binary missing: %s'", out.String(), missing)
	}
}

func TestDoctorHookHealth(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	missing := filepath.Join(t.TempDir(), "gone", "graphlume")
	if _, err := InstallCommitHook(root, missing); err != nil {
		t.Fatal(err)
	}
	checks := gitHooksDoctorChecks(root)
	if len(checks) == 0 || checks[0].Status != "warn" || !strings.Contains(checks[0].Detail, "hook binary missing: "+missing) {
		t.Fatalf("missing binary checks = %+v, want warn with 'hook binary missing'", checks)
	}

	if runtime.GOOS == "windows" {
		return
	}
	fakeBin := filepath.Join(t.TempDir(), "graphlume")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\necho 'graphlume v0.0.1'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCommitHook(root, fakeBin); err != nil {
		t.Fatal(err)
	}
	checks = gitHooksDoctorChecks(root)
	if len(checks) == 0 || checks[0].Status != "warn" || !strings.Contains(checks[0].Detail, "hook runs a different binary: "+fakeBin) {
		t.Fatalf("different binary checks = %+v, want warn with 'hook runs a different binary: %s'", checks, fakeBin)
	}
}

// A hook runner the team owns (husky, lefthook) gets a line to paste: the
// absolute path when known, with a `command -v graphlume` fallback so a
// machine whose binary lives elsewhere, or has none, still works.
func TestWorkTreeHookSnippetHasFallback(t *testing.T) {
	t.Parallel()
	got := workTreeHookSnippet("/opt/tools/it's/graphlume")
	for _, want := range []string{`'/opt/tools/it'\''s/graphlume'`, "command -v graphlume", "auto-index", `git rev-parse --show-toplevel`} {
		if !strings.Contains(got, want) {
			t.Errorf("snippet lacks %q:\n%s", want, got)
		}
	}
	bare := workTreeHookSnippet("graphlume")
	if !strings.Contains(bare, "command -v graphlume") || strings.Contains(bare, "[ -x") {
		t.Errorf("without a known absolute path the snippet should only look the binary up:\n%s", bare)
	}
}

// Run through its gl link, GraphLume writes hooks naming graphlume, so the
// hooks survive the link being removed and a later run recognises them.
func TestResolveOwnBinaryCanonicalisesGL(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	tmp := t.TempDir()
	shimDir := filepath.Join(tmp, "opt", "homebrew", "bin")
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(shimDir, "graphlume")
	if err := os.WriteFile(canonical, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gl := filepath.Join(shimDir, "gl")
	if err := os.Symlink("graphlume", gl); err != nil {
		t.Fatal(err)
	}
	noPath := func(string) (string, error) { return "", os.ErrNotExist }
	if got := resolveOwnBinaryFrom(root, gl, tmp, noPath); got != canonical {
		t.Errorf("shim gl: resolveOwnBinaryFrom = %q, want %q", got, canonical)
	}

	// Outside a package-manager directory, the link resolves to its target.
	other := filepath.Join(tmp, "tools")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(other, "graphlume")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(other, "gl")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	got := resolveOwnBinaryFrom(root, link, tmp, noPath)
	if filepath.Base(got) != "graphlume" {
		t.Errorf("plain gl: resolveOwnBinaryFrom = %q, want a graphlume path", got)
	}
}
