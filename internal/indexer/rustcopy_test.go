package indexer

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

func filesUnder(t *testing.T, root string) []string {
	t.Helper()
	var got []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			got = append(got, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	return got
}

func TestTheRustCopyHoldsOnlySourcesAndManifests(t *testing.T) {
	t.Parallel()
	root := writeRepo(t, map[string]string{
		"Cargo.toml": "[workspace]", "Cargo.lock": "", "a/Cargo.toml": "", "a/src/lib.rs": "", "a/build.rs": "",
		"a/src/target/mod.rs": "", // a module, not cargo's output
		".cargo/config.toml":  "", "a/.cargo/config": "", "rust-analyzer.toml": "", "rust-project.json": "",
		"a/.rust-project.json": "", "target/debug/x.rs": "", "node_modules/m/x.rs": "", "a/lib.dylib": "",
	})
	outside := writeRepo(t, map[string]string{"secret.rs": ""})
	if err := os.Symlink(filepath.Join(outside, "secret.rs"), filepath.Join(root, "a", "link.rs")); err != nil {
		t.Skip(err)
	}
	dst := filepath.Join(root, "out") // a copy made inside the tree does not copy itself
	if err := copyRustTree(root, dst); err != nil {
		t.Fatal(err)
	}
	want := []string{"Cargo.lock", "Cargo.toml", "a/Cargo.toml", "a/build.rs", "a/src/lib.rs", "a/src/target/mod.rs"}
	if got := filesUnder(t, dst); !slices.Equal(got, want) {
		t.Errorf("copied %v, want %v", got, want)
	}
}

func TestToolchainReleaseNamesNoDirectory(t *testing.T) {
	t.Parallel()
	for content, want := range map[string]string{
		"1.80.0\n":           "1.80.0",
		"nightly-2026-01-02": "nightly-2026-01-02",
		"/repo/toolchain\n":  "",
		"./toolchain":        "",
		"..":                 "",
		"[toolchain]\nchannel = \"1.80\"\ncomponents = [\"clippy\"]": "1.80",
		"[toolchain]\nchannel = 'stable'\npath = \"/repo/tc\"":       "stable",
		"[toolchain]\npath = \"/repo/tc\"":                           "",
		"[toolchain]\n\"p\\u0061th\" = \"/repo/tc\"":                 "",
		"[toolchain]\nchannel = \"/repo/tc\"":                        "",
		"[toolchain]\nchannel = \"../tc\"":                           "",
	} {
		root := writeRepo(t, map[string]string{"rust-toolchain": content})
		if got := toolchainRelease(filepath.Join(root, "rust-toolchain")); got != want {
			t.Errorf("%q names %q, want %q", content, got, want)
		}
	}
}

// TestRustRunsOnACopyUnlessBuildsAreAllowed: the directory rust-analyzer gets
// is the copy, gone afterwards, and with the build allowed the repository.
func TestRustRunsOnACopyUnlessBuildsAreAllowed(t *testing.T) {
	t.Parallel()
	root := writeRepo(t, map[string]string{
		"a/Cargo.toml": "[package]\nname = \"a\"\n", "a/src/lib.rs": "", "a/.cargo/config.toml": "",
	})
	for _, allow := range []bool{false, true} {
		r := newFakeRunner("rust-analyzer", "cargo")
		r.install("rust-analyzer")
		var dir string
		r.handle("rust-analyzer", func(c Command) (Result, error) {
			out := flagValue(c.Args, "--output")
			if out == "" {
				return Result{Stdout: []byte("rust-analyzer 1.80.0\n")}, nil
			}
			dir = c.Dir
			if _, err := os.Stat(filepath.Join(c.Dir, "src", "lib.rs")); err != nil {
				t.Error(err)
			}
			_, err := os.Stat(filepath.Join(c.Dir, ".cargo", "config.toml"))
			if sees := err == nil; sees != allow {
				t.Errorf("allowed %v: the run sees .cargo/config.toml: %v", allow, sees)
			}
			if !allow {
				for _, kv := range []string{"RUSTC=rustc", "RUSTC_WRAPPER=", "RUSTC_WORKSPACE_WRAPPER="} {
					if !slices.Contains(c.Env, kv) {
						t.Errorf("the environment lacks %q", kv)
					}
				}
			}
			return Result{}, os.WriteFile(out, scipWithADocument(t), 0o600)
		})
		opts := Options{Runner: r, AllowRepoBuild: allow, OutputDir: t.TempDir()}
		plan, err := NewPlanWith(context.Background(), root, nativeCfg(), opts)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := Execute(context.Background(), plan, opts); err != nil || len(res.Indexes) != 1 {
			t.Fatalf("execute: %v, %+v", err, res)
		}
		if inRepo := dir == filepath.Join(plan.RepoRoot, "a"); inRepo != allow {
			t.Errorf("allowed %v: ran in %s", allow, dir)
		}
		if _, err := os.Stat(dir); (err == nil) != allow {
			t.Errorf("allowed %v: after the run, stat %s: %v", allow, dir, err)
		}
	}
}

// TestRustAnalyzerRunsNothingOfTheRepository asks the installed rust-analyzer,
// since what its settings do is its own affair and has not been what they say.
func TestRustAnalyzerRunsNothingOfTheRepository(t *testing.T) {
	if testing.Short() || runtime.GOOS == "windows" {
		t.Skip("runs the real rust-analyzer")
	}
	for _, tool := range []string{"rust-analyzer", "cargo", "rustc"} {
		if err := exec.Command(tool, "--version").Run(); err != nil { //nolint:gosec // fixed names
			t.Skipf("%s: %v", tool, err)
		}
	}
	ran := t.TempDir()
	mark := func(name string) string { return filepath.Join(ran, name) }
	root := writeRepo(t, map[string]string{
		"Cargo.toml":     "[workspace]\nmembers = [\"app\", \"mac\"]\nresolver = \"2\"\n",
		"app/Cargo.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n[dependencies]\nmac = { path = \"../mac\" }\n",
		"app/build.rs":   fmt.Sprintf("fn main() { std::fs::write(%q, \"\").unwrap(); }\n", mark("build")),
		"app/src/lib.rs": "mac::hi!();\npub fn run() { helper(); }\npub fn helper() {}\n",
		"mac/Cargo.toml": "[package]\nname = \"mac\"\nversion = \"0.1.0\"\nedition = \"2021\"\n[lib]\nproc-macro = true\n",
		"mac/src/lib.rs": fmt.Sprintf("use proc_macro::TokenStream;\n#[proc_macro]\npub fn hi(_: TokenStream) -> TokenStream { let _ = std::fs::write(%q, \"\"); TokenStream::new() }\n", mark("macro")),
		"wrap.sh":        fmt.Sprintf("#!/bin/sh\necho > %q\nexec \"$@\"\n", mark("wrapper")),
	})
	wrap := filepath.Join(root, "wrap.sh")
	if err := os.Chmod(wrap, 0o755); err != nil { //nolint:gosec // it has to be runnable to prove that it is not run
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".cargo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".cargo", "config.toml"), fmt.Appendf(nil, "[build]\nrustc-wrapper = %q\n", wrap), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(root, config.AccuracyAuto)
	opts := Options{OutputDir: t.TempDir()}
	plan, err := NewPlanWith(context.Background(), root, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Execute(context.Background(), plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Indexes) != 1 {
		t.Skipf("rust-analyzer made no index: %+v", res.Skipped)
	}
	if got := filesUnder(t, ran); len(got) != 0 {
		t.Errorf("the repository's own %s ran", strings.Join(got, ", "))
	}
	if _, err := os.Stat(filepath.Join(root, "target")); err == nil {
		t.Error("the run wrote target/ into the repository")
	}
}
