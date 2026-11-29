package indexer

import (
	"context"
	"fmt"
	"path/filepath"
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
