//go:build unix

package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// The kill -9 harness (audit 10).
//
// crash_test.go stops a child at each write-transaction boundary with
// os.Exit, deterministically. This one is the blunt version a user's machine
// sees: the real binary, built from this tree, killed with SIGKILL (its whole
// process group, indexer subprocesses included) after a random delay while it
// runs index, resolve, enrich, migrate or scip import. After every kill:
//
//   - the index file is readable: quick_check is ok, it has a committed
//     revision, and that revision has definitions;
//   - `graphlume doctor --verify-index` exits 0;
//   - the next `graphlume index` exits 0, and the index it leaves passes
//     doctor too and holds the edit the killed run was making.
//
// killIterations kills per command run in the default suite (5 commands);
// the `slow` build tag raises it to 20 (100 kills).
var killIterations = 2

// killScenario is one command killed at random points.
type killScenario struct {
	name string
	// template builds a project the command runs on; each kill runs on a copy.
	template func(t *testing.T, k *killKit) string
	// mutate edits a copy before the command runs, or nil.
	mutate func(t *testing.T, root string)
	args   []string
	// before are commands run after the kill and before doctor (migrate
	// finishes its own work before anything reads the index).
	before [][]string
	// adopt, when set, runs after before: it makes the index one this
	// machine built (the golden v7 file was built elsewhere, and GraphLume
	// reads no index another machine wrote).
	adopt func(t *testing.T, k *killKit, root string)
	// want is a definition the index holds once the next index has run.
	want string
}

// killKit is the built binary and the environment every child runs in.
type killKit struct {
	bin, home, bins, scip string
}

func (k *killKit) env() []string {
	env := []string{
		"HOME=" + k.home,
		"GRAPHLUME_CONFIG_HOME=" + filepath.Join(k.home, "config"),
		"GRAPHLUME_OFFLINE=1",
		// The stand-in indexers, and a shell; no real indexer is probed.
		"PATH=" + k.bins + ":/usr/bin:/bin",
		"TMPDIR=" + os.TempDir(),
	}
	return env
}

func (k *killKit) command(ctx context.Context, root string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, k.bin, append([]string{"--project", root}, args...)...) //nolint:gosec // G204: the binary this test built
	cmd.Env = k.env()
	cmd.Dir = root
	return cmd
}

// run runs a command to the end and returns its exit code and output.
func (k *killKit) run(t *testing.T, root string, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := k.command(ctx, root, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatalf("%v: %v", args, err)
	}
	return cmd.ProcessState.ExitCode(), out.String()
}

// mustRun runs a command and fails the test unless it exits 0.
func (k *killKit) mustRun(t *testing.T, root string, args ...string) {
	t.Helper()
	if code, out := k.run(t, root, args...); code != 0 {
		t.Fatalf("graphlume %s exited %d:\n%s", strings.Join(args, " "), code, out)
	}
}

// killAfter starts a command and SIGKILLs its process group after delay. It
// reports whether the command had already exited.
func (k *killKit) killAfter(t *testing.T, root string, delay time.Duration, args ...string) bool {
	t.Helper()
	cmd := k.command(context.Background(), root, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(delay):
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the killed process did not exit")
	}
	return false
}

// buildGraphlume builds ./cmd/graphlume from this module into dir.
func buildGraphlume(t *testing.T, dir string) string {
	t.Helper()
	gomod, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		t.Skipf("no go toolchain to build the binary: %v", err)
	}
	bin := filepath.Join(dir, "graphlume")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/graphlume") //nolint:gosec // G204: fixed arguments
	cmd.Dir = filepath.Dir(strings.TrimSpace(string(gomod)))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build graphlume: %v\n%s", err, out)
	}
	return bin
}

// killTree is a repository large enough that each command works for a while:
// Go packages calling across each other, and the Rust crate the stand-in
// indexer has a compiler index for.
func killTree() map[string]string {
	tree := map[string]string{"go.mod": "module example.com/kill\n\ngo 1.22\n"}
	for k, v := range restoreFiles {
		tree[k] = v
	}
	for p := 0; p < 8; p++ {
		for i := 0; i < 60; i++ {
			body := fmt.Sprintf("package p%d\n\nfunc F%d() int { return %d }\n\nfunc C%d() int { return F%d() + F%d() }\n",
				p, i, i, i, i, (i+1)%60)
			if p > 0 && i == 0 {
				body = fmt.Sprintf("package p%d\n\nimport \"example.com/kill/p%d\"\n\nfunc F0() int { return p%d.F1() }\n\nfunc C0() int { return F0() + F1() }\n", p, p-1, p-1)
			}
			tree[fmt.Sprintf("p%d/f%d.go", p, i)] = body
		}
	}
	return tree
}

// editTree rewrites a third of the Go files with a new definition, removes a
// few and adds a few: an incremental pass with work in every step.
func editTree(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{}
	for p := 0; p < 8; p++ {
		for i := 1; i < 60; i += 3 {
			files[fmt.Sprintf("p%d/f%d.go", p, i)] = fmt.Sprintf(
				"package p%d\n\nfunc F%d() int { return %d }\n\nfunc C%d() int { return F%d() }\n\nfunc Edited%d() int { return F%d() }\n",
				p, i, i, i, i, i, i)
		}
		files[fmt.Sprintf("p%d/added.go", p)] = fmt.Sprintf("package p%d\n\nfunc KillAdded() int { return F2() }\n", p)
		if err := os.Remove(filepath.Join(root, fmt.Sprintf("p%d/f59.go", p))); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	writeTree(t, root, files)
}

// killReadable checks the index file after a kill: intact, with a committed
// revision that has definitions.
func killReadable(t *testing.T, key, dbPath string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		t.Errorf("%s: the index does not open after the kill: %v", key, err)
		return
	}
	defer func() { _ = db.Close() }()
	var verdict string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&verdict); err != nil || verdict != "ok" {
		t.Errorf("%s: quick_check after the kill: %q, %v", key, verdict, err)
	}
	var runs, symbols int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM index_runs WHERE committed = 1`).Scan(&runs); err != nil || runs == 0 {
		t.Errorf("%s: no committed revision after the kill (%d, %v)", key, runs, err)
		return
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM symbols s JOIN index_runs r ON r.id = s.index_run_id WHERE r.committed = 1`).Scan(&symbols); err != nil || symbols == 0 {
		t.Errorf("%s: the committed revision has no definitions after the kill (%d, %v)", key, symbols, err)
	}
}

// killHolds counts the definitions named name in the current revision.
func killHolds(t *testing.T, dbPath, name string) int {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM symbols s JOIN index_runs r ON r.id = s.index_run_id
		 WHERE r.committed = 1 AND s.name = ?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func killScenarios() []killScenario {
	indexedTemplate := func(t *testing.T, k *killKit) string {
		root := t.TempDir()
		writeTree(t, root, killTree())
		k.mustRun(t, root, "index")
		return root
	}
	return []killScenario{
		{name: "index", template: indexedTemplate, mutate: editTree, args: []string{"index"}, want: "KillAdded"},
		{name: "resolve", template: indexedTemplate, mutate: editTree, args: []string{"resolve", "--re-resolve"}, want: "KillAdded"},
		{name: "enrich", template: func(t *testing.T, k *killKit) string {
			root := indexedTemplate(t, k)
			k.mustRun(t, root, "resolve")
			return root
		}, args: []string{"enrich"}, want: "caller"},
		{name: "migrate", template: func(t *testing.T, _ *killKit) string {
			root := t.TempDir()
			writeTree(t, root, goldenV7Tree)
			if err := os.MkdirAll(filepath.Join(root, ".graphlume"), 0o750); err != nil {
				t.Fatal(err)
			}
			copyGoldenFile(t, filepath.Join(goldenV7Dir, "mixed.db"), filepath.Join(root, ".graphlume", "index.db"))
			return root
		}, args: []string{"migrate"}, before: [][]string{{"migrate"}}, adopt: adoptStamp},
		{name: "scip-import", template: indexedTemplate, args: []string{"scip", "import", "SCIP"}, want: "caller"},
	}
}

// adoptStamp copies this machine's stamp, from an index the binary builds
// under the same home, into root's index.
func adoptStamp(t *testing.T, k *killKit, root string) {
	t.Helper()
	ctx := context.Background()
	own := t.TempDir()
	writeTree(t, own, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	k.mustRun(t, own, "index")
	var nonce, mac string
	src, err := store.Open(ctx, store.Options{Path: filepath.Join(own, ".graphlume", "index.db"), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	err = src.QueryRowContext(ctx, `SELECT nonce, mac FROM index_stamp WHERE id = 1`).Scan(&nonce, &mac)
	_ = src.Close()
	if err != nil {
		t.Fatalf("read this machine's stamp: %v", err)
	}
	dst, err := store.Open(ctx, store.Options{Path: filepath.Join(root, ".graphlume", "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dst.Close() }()
	if _, err := dst.ExecWrite(ctx, `INSERT OR REPLACE INTO index_stamp (id, nonce, mac) VALUES (1, ?, ?)`, nonce, mac); err != nil {
		t.Fatalf("stamp the migrated index: %v", err)
	}
}

// copyProject copies a project, its index included, to a new directory.
func copyProject(t *testing.T, from string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "p")
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return to
}

func TestKillNineSafety(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary and kills it")
	}
	skipWithoutShell(t)
	scratch := t.TempDir()
	k := &killKit{bin: buildGraphlume(t, scratch), home: filepath.Join(scratch, "home"), bins: filepath.Join(scratch, "bin")}
	for _, d := range []string{k.home, k.bins} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	// The stand-in rust-analyzer enrich runs: slow enough to be killed in.
	k.scip = filepath.Join(scratch, "rust.scip")
	writeScip(t, k.scip, "rust-analyzer", restoreIndex()...)
	standIn(t, k.bins, "rust-analyzer", rustAnalyzerBanner, " --output", k.scip, filepath.Join(scratch, "runs.log"))
	slow := filepath.Join(k.bins, "rust-analyzer")
	script, err := os.ReadFile(slow) //nolint:gosec // G304: written just above
	if err != nil {
		t.Fatal(err)
	}
	script = bytes.Replace(script, []byte("out=\"\"\n"), []byte("out=\"\"\n/bin/sleep 0.3\n"), 1)
	if err := os.WriteFile(slow, script, 0o755); err != nil { //nolint:gosec // G306: a test executable
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(k.bins, "cargo"), []byte("#!/bin/sh\necho "+cargoBanner+"\n"), 0o755); err != nil { //nolint:gosec // G306: a test executable
		t.Fatal(err)
	}

	seed := uint64(time.Now().UnixNano())
	t.Logf("kill timing seed %d", seed)
	for n, sc := range killScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(seed, uint64(n))) //nolint:gosec // G404: kill timing, not security
			template := sc.template(t, k)
			args := make([]string, len(sc.args))
			for i, a := range sc.args {
				if a == "SCIP" {
					a = k.scip
				}
				args[i] = a
			}
			// How long the command takes uncrashed: the kills land within it.
			probe := copyProject(t, template)
			if sc.mutate != nil {
				sc.mutate(t, probe)
			}
			began := time.Now()
			k.mustRun(t, probe, args...)
			took := time.Since(began)
			t.Logf("%s takes %v uncrashed", sc.name, took)

			for i := 0; i < killIterations; i++ {
				delay := time.Duration(rng.Int64N(int64(took + took/10 + time.Millisecond)))
				key := fmt.Sprintf("kill/%s/%d@%v", sc.name, i, delay.Round(time.Millisecond))
				root := copyProject(t, template)
				if sc.mutate != nil {
					sc.mutate(t, root)
				}
				dbPath := filepath.Join(root, ".graphlume", "index.db")
				finished := k.killAfter(t, root, delay, args...)
				t.Logf("%s: finished before the kill: %v", key, finished)
				killReadable(t, key, dbPath)
				for _, b := range sc.before {
					if code, out := k.run(t, root, b...); code != 0 {
						t.Errorf("%s: graphlume %s after the kill exited %d:\n%s", key, strings.Join(b, " "), code, out)
					}
				}
				if sc.adopt != nil {
					sc.adopt(t, k, root)
				}
				if code, out := k.run(t, root, "doctor", "--verify-index"); code != 0 {
					t.Errorf("%s: doctor --verify-index after the kill exited %d:\n%s", key, code, out)
				}
				if code, out := k.run(t, root, "index"); code != 0 {
					t.Errorf("%s: the next index exited %d:\n%s", key, code, out)
					continue
				}
				if code, out := k.run(t, root, "doctor", "--verify-index"); code != 0 {
					t.Errorf("%s: doctor --verify-index after the next index exited %d:\n%s", key, code, out)
				}
				if sc.want != "" && killHolds(t, dbPath, sc.want) == 0 {
					t.Errorf("%s: the next index does not hold %s", key, sc.want)
				}
			}
		})
	}
}
