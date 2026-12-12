package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// gateCase is one real command run against a fixture: what the convention
// exits with and what --exit-codes=legacy exits with, both read from the error
// the real gate returned (not from a hand-built one).
type gateCase struct {
	name   string
	err    error
	want   int
	legacy int
}

func checkGates(t *testing.T, cases []gateCase) {
	t.Helper()
	for _, tc := range cases {
		if tc.err == nil {
			t.Errorf("%s: the gate returned no error, want exit %d", tc.name, tc.want)
			continue
		}
		if got := exitFor(tc.err, false); got != tc.want {
			t.Errorf("%s: exit %d, want %d (%v)", tc.name, got, tc.want, tc.err)
		}
		if got := exitFor(tc.err, true); got != tc.legacy {
			t.Errorf("%s: --exit-codes=legacy exit %d, want %d (%v)", tc.name, got, tc.legacy, tc.err)
		}
	}
}

// TestExitCodeGatesThroughRealCommands runs each gate's real command and checks
// the code it returns under the convention and under legacy.
func TestExitCodeGatesThroughRealCommands(t *testing.T) {
	skipUnlessSlow(t)
	var cases []gateCase
	add := func(name string, err error, want, legacy int) {
		cases = append(cases, gateCase{name, err, want, legacy})
	}

	// arch --fail-on: a verdict.
	arch := archFixture(t, true)
	_, err := run(t, arch, "arch", "--fail-on", "high")
	add("arch --fail-on", err, 1, 1)

	// docs --check: drift is a verdict.
	docsRoot := surfaceProject(t)
	_, err = run(t, docsRoot, "docs", "--check", "--out", t.TempDir())
	add("docs --check", err, 1, 1)

	// bench --fail-on-regression: a verdict.
	bench := finalFixture(t)
	casesFile := filepath.Join(t.TempDir(), "cases.yml")
	if werr := os.WriteFile(casesFile, []byte("- id: c\n  task: t\n  expect: [NopeNotHere]\n"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	_, err = run(t, bench, "bench", casesFile, "--fail-on-regression")
	add("bench --fail-on-regression", err, 1, 1)

	// policy check: a verdict, 2 under legacy.
	cyc := cycleRepo(t)
	cyc.setConfig(t, "policy:\n  no_new_cycles: {level: package}\n")
	_, err = run(t, cyc.root, "policy", "check", "--base", "HEAD~1")
	add("policy check", err, 1, 2)

	// ci check --fail-on-violations: a verdict, 2 under legacy.
	blast := blastRepo(t)
	blast.setConfig(t, "policy:\n  max_blast_radius: {symbols: 0}\n")
	_, err = run(t, blast.root, "ci", "check", "--base", "HEAD~1", "--fail-on-violations")
	add("ci check --fail-on-violations", err, 1, 2)

	// guard diff: a verdict, 2 under legacy.
	guard := t.TempDir()
	initGitRepoForGuard(t, guard, map[string]string{
		"go.mod":           "module example.com/app\n\ngo 1.24\n",
		"pay/pack_test.go": "package pay\n\nimport \"testing\"\n\nfunc TestPack(t *testing.T) {\n\tgot := 42\n\tif got != 42 {\n\t\tt.Fatalf(\"want 42, got %d\", got)\n\t}\n}\n",
	})
	if _, ierr := run(t, guard, "init"); ierr != nil {
		t.Fatal(ierr)
	}
	if werr := os.WriteFile(filepath.Join(guard, "pay", "pack_test.go"),
		[]byte("package pay\n\nimport \"testing\"\n\nfunc TestPack(t *testing.T) {\n\tt.Skip(\"skip\")\n}\n"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	_, err = run(t, guard, "guard", "diff", "--base", "HEAD")
	add("guard diff", err, 1, 2)

	// rename refusal: refused (4), 2 under legacy.
	_, err = run(t, seedVerifyRepo(t), "rename", "CreateOrder", "InsertOrder")
	add("rename refused", err, 4, 2)

	// move refusal: refused (4), 2 under legacy.
	mv := seedMoveRepo(t, nil)
	_, err = run(t, mv, "move", "Normalize", "config/load.go", "config/keys.go", "--no-build", "--apply")
	if exitFor(err, false) != exitCodeOperational {
		t.Fatalf("seeding the move: %v, want the unverified exit", err)
	}
	_, err = run(t, mv, "move", "Load", "config/load.go", "config/keys.go", "--no-build")
	add("move refused", err, 4, 2)

	// verify: a clean tree is unverified (3), 2 under legacy.
	vr := verifyGitRepo(t)
	_, err = run(t, vr, "verify", "--json")
	add("verify unverified", err, 3, 2)

	// vulns: a bad --fail-on is usage (2), 3 under legacy.
	_, err = run(t, t.TempDir(), "vulns", "--fail-on", "bogus")
	add("vulns bad --fail-on", err, 2, 3)

	// system: a member that cannot be read is operational (3), 2 under legacy.
	here := isolate(t)
	missing := filepath.Join(t.TempDir(), "billing", IndexDir, IndexFile)
	_, err = runSystemCLI(t, here, "--member", "web="+webIndex(t), "--member", "billing="+missing)
	add("system incomplete", err, 3, 2)

	// enrich wait --timeout: gave up waiting is operational (3), 2 under legacy.
	dir := t.TempDir()
	seedIndex(t, dir)
	pid, end := liveProcess(t)
	defer end()
	if serr := enrich.Save(filepath.Join(dir, IndexDir), enrich.State{PID: pid, Started: 1000, Phase: enrich.PhaseRunning}); serr != nil {
		t.Fatal(serr)
	}
	wait := &cobra.Command{}
	wait.SetOut(&bytes.Buffer{})
	wait.SetContext(context.Background())
	err = waitEnrichment(wait, filepath.Join(dir, IndexDir), 300*time.Millisecond)
	add("enrich wait timeout", err, 3, 2)

	checkGates(t, cases)
}

// TestExitCodeGatesDoctor drives doctor's rendering the way the command does:
// a failed check blocks (3, 2 under legacy), a warning fails only under --strict (1).
func TestExitCodeGatesDoctor(t *testing.T) {
	warn := []check{{Name: "size", Status: "warn", Detail: "x"}}
	fail := []check{{Name: "db", Status: "fail", Detail: "x"}}
	render := func(checks []check, strict bool) error {
		cmd := &cobra.Command{}
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetContext(context.Background())
		return renderDoctor(cmd, &Global{}, checks, nil, strict)
	}
	if err := render(warn, false); err != nil {
		t.Errorf("doctor with only warnings, no --strict: %v, want exit 0", err)
	}
	checkGates(t, []gateCase{
		{"doctor --strict", render(warn, true), 1, 1},
		{"doctor failed check", render(fail, false), 3, 2},
	})
}
