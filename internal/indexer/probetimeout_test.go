package indexer

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// timedOut answers a command the way ExecRunner does when the command's
// deadline kills it: the Result marked, the error wrapping DeadlineExceeded.
func timedOut(c Command) (Result, error) {
	return Result{ExitCode: -1, TimedOut: true},
		fmt.Errorf("indexer: %s timed out after %s: %w", filepath.Base(c.Path), probeTimeout, context.DeadlineExceeded)
}

// A version probe that runs out of time is not a missing tool. scip-clang on
// PATH is still found, with its version unknown; rust-analyzer cannot be told
// apart from a rustup proxy without the component, so it is not usable, but
// the reason is recorded as a timeout; a container image whose inspect timed
// out is likewise unknown, not absent.
func TestAvailableSaysATimedOutProbeTimedOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	clang, _ := PinFor(LangCPP)
	r := newFakeRunner("scip-clang")
	r.handle("scip-clang", timedOut)
	inst, ok := (&Provisioner{Runner: r, Policy: config.ProvisionNever}).Available(ctx, clang)
	if !ok || inst.Path == "" {
		t.Fatalf("scip-clang on PATH whose probe timed out: ok=%v inst=%+v, want it found", ok, inst)
	}
	if !inst.ProbeTimedOut || inst.Version != "" {
		t.Errorf("inst = %+v, want ProbeTimedOut and no version", inst)
	}

	ra, _ := PinFor(LangRust)
	r = newFakeRunner("rust-analyzer")
	r.handle("rust-analyzer", timedOut)
	inst, ok = (&Provisioner{Runner: r, Policy: config.ProvisionNever}).Available(ctx, ra)
	if ok || !inst.ProbeTimedOut {
		t.Errorf("rust-analyzer whose probe timed out: ok=%v inst=%+v, want not usable and ProbeTimedOut", ok, inst)
	}

	// The rustup proxy without the component exits non-zero at once: that is
	// absence, and stays absence.
	r = newFakeRunner("rust-analyzer")
	r.handle("rust-analyzer", func(Command) (Result, error) {
		return Result{ExitCode: 1, Stderr: []byte("error: Unknown binary 'rust-analyzer'")}, nil
	})
	inst, ok = (&Provisioner{Runner: r, Policy: config.ProvisionNever}).Available(ctx, ra)
	if ok || inst.ProbeTimedOut {
		t.Errorf("proxy without the component: ok=%v inst=%+v, want absent and not a timeout", ok, inst)
	}

	ts, _ := PinFor(LangTypeScript)
	r = newFakeRunner("docker")
	r.handle("docker", timedOut)
	inst, ok = (&Provisioner{Runner: r, Policy: config.ProvisionNever, RunnerKind: RunnerDocker}).Available(ctx, ts)
	if ok || !inst.ProbeTimedOut {
		t.Errorf("docker image inspect timed out: ok=%v inst=%+v, want not usable and ProbeTimedOut", ok, inst)
	}
}

// What a user reads. rust-analyzer whose probe timed out is blocked with a
// reason that says so, never "not installed", and nothing is offered for
// install; scip-clang that timed out still runs, with a note that its version
// is unknown.
func TestPlanSaysTimedOutWhereAProbeTimedOut(t *testing.T) {
	t.Parallel()
	rust := writeRepo(t, map[string]string{"Cargo.toml": "[package]\nname = \"a\"\n"})
	r := newFakeRunner("rust-analyzer", "cargo")
	r.handle("rust-analyzer", timedOut)
	plan, err := NewPlanWith(context.Background(), rust, nativeCfg(), Options{Runner: r, AllowRepoBuild: true})
	if err != nil {
		t.Fatal(err)
	}
	s := plan.Steps[0]
	if !s.Blocked || s.NeedsProvision || !strings.Contains(s.Reason, "timed out") || strings.Contains(s.Reason, "not installed") {
		t.Errorf("rust-analyzer probe timed out: blocked=%v needsProvision=%v reason %q; want blocked, said as a timeout, never as not installed",
			s.Blocked, s.NeedsProvision, s.Reason)
	}

	cpp := writeRepo(t, map[string]string{"compile_commands.json": "[]"})
	r = newFakeRunner("scip-clang")
	r.handle("scip-clang", timedOut)
	plan, err = NewPlanWith(context.Background(), cpp, nativeCfg(), Options{Runner: r, AllowRepoBuild: true})
	if err != nil {
		t.Fatal(err)
	}
	s = plan.Steps[0]
	if s.Blocked || s.Installed.Path == "" {
		t.Fatalf("scip-clang found but slow to answer: %+v, want it runnable", s)
	}
	if len(s.Notes) == 0 || !strings.Contains(s.Notes[len(s.Notes)-1], "timed out") {
		t.Errorf("notes %q: want the last one to say the version probe timed out", s.Notes)
	}
}

// The toolchain line `graphlume indexers list` prints: node on PATH stays
// present with the timeout said; docker, whose probe is the proof a daemon
// answers, is not usable, and is said to have timed out rather than be missing.
func TestProbeSaysATimedOutToolTimedOut(t *testing.T) {
	t.Parallel()
	r := newFakeRunner("node", "docker")
	r.handle("node", timedOut)
	r.handle("docker", timedOut)
	tc := Probe(context.Background(), r, nil, ToolNode, ToolDocker)
	if st := tc.Tools[ToolNode]; !st.Present || !st.TimedOut {
		t.Errorf("node = %+v, want present (it is on PATH) and TimedOut", st)
	}
	if st := tc.Tools[ToolDocker]; st.Present || !st.TimedOut {
		t.Errorf("docker = %+v, want not usable and TimedOut", st)
	}
	want := "docker: timed out (no answer within 10s), node: present, version probe timed out"
	if got := tc.Summary(); got != want {
		t.Errorf("Summary() = %q, want %q", got, want)
	}
}
