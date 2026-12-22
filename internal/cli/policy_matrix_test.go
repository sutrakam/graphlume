package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/indexer"
)

// The provisioning policy matrix: every way a command can be asked to install
// a compiler indexer or the managed Node, under every provisioning policy and
// accuracy mode, with and without --json, --yes and a terminal, online,
// offline, under a restriction, with a read-only home and with no or an old
// Node. Nothing here can reach the network: the download guard refuses any
// address that is not loopback, and indexer.SetDownloadObserver counts every
// download the indexer package asks for, so "nothing was attempted" is
// measured, not inferred from the output.

type matrixEntry struct {
	name string
	// args are the command's arguments; yes is appended when the case sets it
	// and the command takes --yes.
	args     []string
	takesYes bool
	// install is a command whose purpose is to install something: when the
	// install fails or is refused it must exit non-zero and say why.
	install bool
	// setup runs before the command: index and resolve need an index.
	needsIndex bool
}

type matrixEnv string

const (
	envOnline     matrixEnv = "online"
	envOffline    matrixEnv = "offline"
	envRestricted matrixEnv = "restricted"
	envReadOnly   matrixEnv = "read-only-home"
	envNoNode     matrixEnv = "no-node"
	envOldNode    matrixEnv = "old-node"
)

type matrixCase struct {
	policy, mode string
	entry        matrixEntry
	env          matrixEnv
	json, yes    bool
	tty          bool
}

func (c matrixCase) String() string {
	return fmt.Sprintf("%s/%s/%s/%s/json=%t/yes=%t/tty=%t", c.policy, c.mode, c.entry.name, c.env, c.json, c.yes, c.tty)
}

// matrixEntries are the commands under test. The bundle is a file that is not
// a pack: building a real one needs the pins' bytes, which the indexer
// package's own tests fake. Here it shows the policy is applied before the
// file is read, and that a bad pack fails with its reason.
func matrixEntries(bundle string) []matrixEntry {
	return []matrixEntry{
		{name: "init-indexers", args: []string{"init", "--indexers"}, takesYes: true},
		{name: "init-all", args: []string{"init", "--all", "--no-semantic"}, takesYes: true},
		{name: "init-index", args: []string{"init", "--index"}, takesYes: true},
		{name: "install", args: []string{"indexers", "install"}, takesYes: true, install: true},
		{name: "install-managed-node", args: []string{"indexers", "install", "--managed-node"}, takesYes: true, install: true},
		{name: "install-from", args: []string{"indexers", "install", "--from", bundle}, takesYes: true, install: true},
		{name: "install-ask-again", args: []string{"indexers", "install", "--ask-again"}},
		{name: "index", args: []string{"index"}, needsIndex: true},
		{name: "resolve", args: []string{"resolve"}, needsIndex: true},
		{name: "doctor-offline", args: []string{"doctor", "--offline"}},
		{name: "indexers-list", args: []string{"indexers", "list"}},
	}
}

// recordingStdin is a stdin that is already closed and remembers whether
// anything read it.
type recordingStdin struct {
	r     io.Reader
	reads atomic.Int32
}

func (s *recordingStdin) Read(p []byte) (int, error) {
	s.reads.Add(1)
	return s.r.Read(p)
}

// countingSetupRunner stands in for the commands the guided setup runs (brew,
// go mod download): it finds only what PATH holds and runs nothing.
type countingSetupRunner struct {
	mu  sync.Mutex
	ran [][]string
}

func (r *countingSetupRunner) LookPath(name string) (string, error) {
	return execSetupRunner{}.LookPath(name)
}

func (r *countingSetupRunner) Run(_ context.Context, _ string, argv []string, _ io.Writer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ran = append(r.ran, argv)
	return errors.New("not run in tests")
}

type matrixResult struct {
	stdout, stderr string
	code           int
	downloads      []string
	commands       [][]string
	stdinReads     int32
	cfgBefore      []byte
	cfgAfter       []byte
	installed      []string
}

func writeMatrixRepo(t *testing.T, root string) {
	t.Helper()
	for name, body := range map[string]string{
		"pyproject.toml": "[project]\nname = \"x\"\n",
		"app.py":         "def f():\n    return 1\n",
		"package.json":   `{"name":"x","version":"1.0.0"}`,
		"tsconfig.json":  `{"compilerOptions":{}}`,
		"index.ts":       "export const a = 1\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// listFiles returns every regular file under dir, relative to it.
func listFiles(dir string) []string {
	var out []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	return out
}

// runMatrixCase runs one case in-process, as the binary does (executeRoot:
// errors on stderr, and under --json as a JSON object on stdout).
func runMatrixCase(t *testing.T, c matrixCase, bundle string) matrixResult {
	t.Helper()
	root := t.TempDir()
	writeMatrixRepo(t, root)
	home := t.TempDir()
	cfgHome := t.TempDir()
	toolchains := t.TempDir()
	bin := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
	t.Setenv(indexer.ToolchainDirEnv, toolchains)
	t.Setenv("PATH", bin)
	t.Setenv(download.TestNetworkEnv, "")
	t.Setenv(download.OfflineEnv, "")
	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	switch c.env {
	case envNoNode, envOffline:
	case envOldNode:
		writeNodeStandIn(t, bin, "v14.21.3")
	default:
		writeNodeStandIn(t, bin, "v24.22.3")
	}
	if c.env == envOffline {
		t.Setenv(download.OfflineEnv, "1")
	}

	cfg := "accuracy:\n  mode: " + c.mode + "\n  indexers:\n    provision: " + c.policy + "\n"
	if c.env == envRestricted {
		cfg += "restrictions:\n  allow_network_downloads: false\n"
	}
	cfgPath := filepath.Join(cfgHome, "config.yml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	if c.entry.needsIndex {
		prev := setupInteractive
		setupInteractive = func() bool { return false }
		out, err := run(t, root, "init")
		setupInteractive = prev
		if err != nil {
			t.Fatalf("setup init: %v\n%s", err, out)
		}
	}

	if c.env == envReadOnly {
		for _, d := range []string{home, cfgHome} {
			if err := os.Chmod(d, 0o500); err != nil { //nolint:gosec // a test directory made read-only on purpose
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(d, 0o700) }) //nolint:gosec // restore so TempDir can remove it
		}
	}

	before, _ := os.ReadFile(cfgPath) //nolint:gosec // test temp path

	var res matrixResult
	var mu sync.Mutex
	restore := indexer.SetDownloadObserver(func(u string) {
		mu.Lock()
		defer mu.Unlock()
		res.downloads = append(res.downloads, u)
	})
	defer restore()

	runner := &countingSetupRunner{}
	oldI, oldR := setupInteractive, newSetupRunner
	setupInteractive = func() bool { return c.tty }
	newSetupRunner = func() setupRunner { return runner }
	defer func() { setupInteractive, newSetupRunner = oldI, oldR }()

	// At a terminal every question is answered yes, the answer most likely
	// to install something; without one stdin is closed, and any read of it
	// is a failure.
	input := ""
	if c.tty {
		input = strings.Repeat("y\n", 64)
	}
	stdin := &recordingStdin{r: strings.NewReader(input)}

	args := []string{"--project", root, "--quiet"}
	if c.json {
		args = append(args, "--json")
	}
	args = append(args, c.entry.args...)
	if c.yes && c.entry.takesYes {
		args = append(args, "--yes")
	}

	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetIn(stdin)
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- executeRoot(ctx, cmd, &stdout, &stderr) }()
	select {
	case res.code = <-done:
	case <-time.After(3 * time.Minute):
		t.Fatalf("%s: did not return; something is waiting", c)
	}

	after, _ := os.ReadFile(cfgPath) //nolint:gosec // test temp path
	mu.Lock()
	defer mu.Unlock()
	res.stdout, res.stderr = stdout.String(), stderr.String()
	res.commands = runner.ran
	res.stdinReads = stdin.reads.Load()
	res.cfgBefore, res.cfgAfter = before, after
	res.installed = listFiles(toolchains)
	return res
}

func writeNodeStandIn(t *testing.T, dir, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "node"), []byte("#!/bin/sh\necho "+version+"\n"), 0o700); err != nil { //nolint:gosec // test stand-in executable
		t.Fatal(err)
	}
}

func loopbackURL(u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	return download.AllowedLoopback(u) || p.Hostname() == "localhost"
}

// checkMatrixCase asserts the invariants that hold for every case.
func checkMatrixCase(t *testing.T, c matrixCase, r matrixResult) {
	t.Helper()
	all := r.stdout + r.stderr
	fail := func(format string, a ...any) {
		t.Errorf("%s: %s\nexit %d\nstdout:\n%s\nstderr:\n%s", c, fmt.Sprintf(format, a...), r.code, r.stdout, r.stderr)
	}

	// Nothing is ever installed here: every download is refused.
	if len(r.installed) > 0 {
		fail("installed files: %v", r.installed)
	}

	// 1. never: no download attempted, no command run, and the output says
	// why whenever an install was asked for.
	if c.policy == "never" {
		if len(r.downloads) > 0 {
			fail("provision never, yet downloads were attempted: %v", r.downloads)
		}
		if len(r.commands) > 0 {
			fail("provision never, yet commands ran: %v", r.commands)
		}
		// Either the refusal names the policy, or the command failed first
		// for a reason it states (exact mode with no usable Node), or there
		// was nothing to install.
		if c.entry.install && !strings.Contains(all, "never") && !nothingToInstall(all) &&
			(r.code == 0 || strings.TrimSpace(r.stderr) == "") {
			fail("provision never refused an install without saying so")
		}
		// The guided setup leaves out what it may not install; it says so.
		guided := c.entry.name == "init-indexers" || c.entry.name == "init-all" || (c.entry.name == "init-index" && c.tty)
		if guided && !c.json && c.mode != "fast" && c.env != envOffline && c.env != envRestricted && !strings.Contains(all, "provision is never") {
			fail("the guided setup under provision never did not say why nothing is offered")
		}
	}

	// 2. prompt without a terminal and without --yes: nothing downloaded,
	// and stdin is never read.
	if c.policy == "prompt" && !c.tty && !c.yes && !strings.Contains(c.entry.name, "managed-node") {
		if len(r.downloads) > 0 {
			fail("provision prompt with no terminal and no --yes, yet downloads were attempted: %v", r.downloads)
		}
	}
	if !c.tty && r.stdinReads > 0 {
		fail("stdin was read with no terminal")
	}

	// 3. --json: exactly one JSON document on stdout, and no question.
	if c.json {
		dec := json.NewDecoder(strings.NewReader(r.stdout))
		var v any
		if err := dec.Decode(&v); err != nil {
			fail("--json stdout is not JSON: %v", err)
		} else if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			fail("--json stdout holds more than one JSON document")
		}
		if r.stdinReads > 0 {
			fail("--json read stdin")
		}
	}
	for _, q := range []string{"[Y/n]", "[y/N]", "[y/N/c]"} {
		if (c.json || !c.tty) && strings.Contains(all, q) {
			fail("a question %q was printed with no one to answer it", q)
		}
	}

	// 4. An install command whose install failed or was refused exits
	// non-zero with the reason. Nothing can be installed here, so every
	// install command that had something to install fails.
	if c.entry.install && r.code == 0 && !nothingToInstall(all) {
		fail("an install command exited 0 although nothing was installed")
	}
	if r.code != 0 && strings.TrimSpace(r.stderr) == "" && !c.json {
		fail("a failure with no reason on stderr")
	}

	// 5. The user config changes only after a success, and nothing succeeds
	// here.
	if !bytes.Equal(r.cfgBefore, r.cfgAfter) {
		fail("user config changed:\nbefore:\n%s\nafter:\n%s", r.cfgBefore, r.cfgAfter)
	}

	// 6. Offline or restricted: no request to anything but loopback.
	if c.env == envOffline || c.env == envRestricted {
		for _, u := range r.downloads {
			if !loopbackURL(u) {
				fail("%s, yet a download of %s was attempted", c.env, u)
			}
		}
	}
	if strings.Contains(all, "tried to reach the network") && (c.env == envOffline || c.env == envRestricted) {
		fail("a request reached the network guard while downloads are forbidden")
	}
}

// nothingToInstall reports whether the command said there was nothing to
// install (accuracy.mode fast plans no compiler indexer), as text or JSON.
func nothingToInstall(out string) bool {
	return strings.Contains(out, "Nothing to install") || strings.Contains(out, `"nothing_to_install"`)
}

// matrixFlags are the eight combinations of --json, --yes and a terminal.
var matrixFlags = func() (out [][3]bool) {
	for _, js := range []bool{false, true} {
		for _, yes := range []bool{false, true} {
			for _, tty := range []bool{false, true} {
				out = append(out, [3]bool{js, yes, tty})
			}
		}
	}
	return out
}()

// matrixPolicies are the provisioning policies; each has its own test below.
var matrixPolicies = []string{"never", "prompt", "auto"}

// matrixCases is every policy, command and environment. With full, each
// meets all eight combinations of --json, --yes and a terminal; otherwise
// each meets two, chosen so that every policy and command still meets all
// eight across the environments. The accuracy mode turns with the case, so
// every mode meets every policy and command. --yes is left off a command
// that does not take it.
func matrixCases(bundle string, full bool) []matrixCase {
	var out []matrixCase
	policies := matrixPolicies
	modes := []string{"fast", "auto", "exact"}
	envs := []matrixEnv{envOnline, envOffline, envRestricted, envReadOnly, envNoNode, envOldNode}
	i := 0
	for _, policy := range policies {
		for _, entry := range matrixEntries(bundle) {
			for e, env := range envs {
				flags := matrixFlags
				if !full {
					flags = [][3]bool{matrixFlags[(2*e)%8], matrixFlags[(2*e+1)%8]}
				}
				for _, f := range flags {
					js, yes, tty := f[0], f[1], f[2]
					if yes && !entry.takesYes {
						if full {
							continue
						}
						yes = false
					}
					out = append(out, matrixCase{policy: policy, mode: modes[i%len(modes)], entry: entry, env: env, json: js, yes: yes, tty: tty})
					i++
				}
			}
		}
	}
	return out
}

// The matrix is one test per policy, so CI's shards can share it: as a single
// test its 396 cases took 11 minutes alone under the race detector, and over
// 17 beside other shards, most of a shard's 25-minute bound. The names are
// adjacent, so the round-robin split puts them in different shards.

func TestProvisionPolicyMatrixAuto(t *testing.T) {
	skipUnlessSlow(t)
	runPolicyMatrix(t, "auto")
}

func TestProvisionPolicyMatrixNever(t *testing.T) {
	skipUnlessSlow(t)
	runPolicyMatrix(t, "never")
}

func TestProvisionPolicyMatrixPrompt(t *testing.T) {
	skipUnlessSlow(t)
	runPolicyMatrix(t, "prompt")
}

// runPolicyMatrix runs the matrix cases of one policy.
func runPolicyMatrix(t *testing.T, policy string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins and directory modes")
	}
	if testing.Short() {
		t.Skip("the full matrix runs without -short")
	}
	bundle := filepath.Join(t.TempDir(), "not-a-pack.tar.gz")
	if err := os.WriteFile(bundle, []byte("not a pack"), 0o600); err != nil {
		t.Fatal(err)
	}
	// GRAPHLUME_MATRIX_FULL=1 runs the whole cross product (about 1200
	// cases, a quarter of an hour); GRAPHLUME_MATRIX_FILTER keeps the cases
	// whose name contains it.
	cases := matrixCases(bundle, os.Getenv("GRAPHLUME_MATRIX_FULL") == "1")
	filter := os.Getenv("GRAPHLUME_MATRIX_FILTER")
	ran, total := 0, 0
	for _, c := range cases {
		if c.policy != policy {
			continue
		}
		total++
		if filter != "" && !strings.Contains(c.String(), filter) {
			continue
		}
		ran++
		t.Run(c.String(), func(t *testing.T) {
			r := runMatrixCase(t, c, bundle)
			checkMatrixCase(t, c, r)
		})
	}
	if total == 0 {
		t.Fatalf("no matrix case has the policy %q", policy)
	}
	t.Logf("%d of %d cases run", ran, total)
}
