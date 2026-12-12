package indexer

import (
	"context"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
)

// installStep is the one install path both the sequential and the parallel
// executor take, so a failed install is recorded the same way by both.
func TestInstallStep(t *testing.T) {
	t.Parallel()
	pin, ok := PinFor(LangGo)
	if !ok {
		t.Fatal("no pin for Go")
	}
	step := Step{Project: Project{Dir: "a"}, Indexer: pin.Indexer, Pin: pin}
	// scip-go is not on the fake PATH and the policy forbids installing it.
	prov := &Provisioner{Runner: newFakeRunner("go"), Policy: config.ProvisionNever}

	t.Run("a failed install is a skip, reported to every hook", func(t *testing.T) {
		t.Parallel()
		var res Results
		var installs, dones, results int
		opts := Options{
			OnInstall: func(Step) func() { installs++; return func() {} },
			OnStepDone: func(_ Step, cur, total int, _ time.Duration, err error) {
				dones++
				if cur != 2 || total != 3 || err == nil {
					t.Errorf("OnStepDone(%d, %d, %v), want (2, 3, the install error)", cur, total, err)
				}
			},
			OnStepResult: func(_ Step, out *Execution, skip *Skip) {
				results++
				if out != nil || skip == nil || !skip.NotInstalled {
					t.Errorf("OnStepResult(%v, %+v), want a NotInstalled skip", out, skip)
				}
			},
		}
		_, ran, err := installStep(context.Background(), Plan{Accuracy: config.AccuracyAuto}, step, 2, 3, prov, &res, opts)
		if err != nil || ran {
			t.Fatalf("installStep = (%v, %v), want (false, nil)", ran, err)
		}
		if len(res.Skipped) != 1 || !res.Skipped[0].NotInstalled || res.Skipped[0].Reason != "could not install "+pin.Ref() {
			t.Fatalf("skipped = %+v", res.Skipped)
		}
		if installs != 1 || dones != 1 || results != 1 {
			t.Fatalf("hooks called install=%d done=%d result=%d, want 1 each", installs, dones, results)
		}
	})

	t.Run("exact mode returns the failure", func(t *testing.T) {
		t.Parallel()
		var res Results
		_, ran, err := installStep(context.Background(), Plan{Accuracy: config.AccuracyExact}, step, 1, 1, prov, &res, Options{})
		if err == nil || ran {
			t.Fatalf("installStep = (%v, %v), want an error", ran, err)
		}
		if len(res.Skipped) != 0 {
			t.Fatalf("exact mode recorded a skip: %+v", res.Skipped)
		}
	})

	t.Run("an installed step runs without installing", func(t *testing.T) {
		t.Parallel()
		var res Results
		done := step
		done.Installed = Installed{Indexer: pin.Indexer, Path: "/bin/scip-go", Preexisting: true}
		opts := Options{OnInstall: func(Step) func() { t.Error("OnInstall called for an installed step"); return func() {} }}
		inst, ran, err := installStep(context.Background(), Plan{}, done, 1, 1, prov, &res, opts)
		if err != nil || !ran || inst.Path != "/bin/scip-go" {
			t.Fatalf("installStep = (%+v, %v, %v)", inst, ran, err)
		}
		if len(res.Provisioned) != 0 || len(res.Skipped) != 0 {
			t.Fatalf("res = %+v, want nothing recorded", res)
		}
	})
}
