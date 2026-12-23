package indexer

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/errs"
)

// installStep makes sure step s, number n of total, has its indexer before it
// runs, installing it when the plan found it absent. Execute and
// executeParallel both call it, so a failed install is handled one way.
//
// ran is false when the install failed and the step was skipped: the skip is
// in res.Skipped and OnStepDone and OnStepResult have been told. In exact mode
// a failed install is not a skip but the returned error, because the plan said
// this step was required and it did not happen. An indexer this call
// installed is added to res.Provisioned.
func installStep(ctx context.Context, plan Plan, s Step, n, total int, prov *Provisioner, res *Results, opts Options) (inst Installed, ran bool, err error) {
	inst = s.Installed
	if inst.Path != "" || inst.Image != "" {
		return inst, true, nil
	}
	endInstall := func() {}
	if opts.OnInstall != nil {
		endInstall = opts.OnInstall(s)
	}
	inst, err = prov.Ensure(ctx, s.Pin)
	endInstall()
	if err != nil {
		if plan.Accuracy == config.AccuracyExact {
			return inst, false, errs.Wrap(errs.KindOf(err), "indexer.Execute",
				fmt.Errorf("accuracy.mode=exact needs %s for %s: %w", s.Pin.Indexer, s.Project, err))
		}
		skip := Skip{
			Project: s.Project, Indexer: s.Indexer,
			Reason: "could not install " + s.Pin.Ref(), Err: err, NotInstalled: true,
		}
		res.Skipped = append(res.Skipped, skip)
		if opts.OnStepDone != nil {
			opts.OnStepDone(s, n, total, 0, err)
		}
		if opts.OnStepResult != nil {
			opts.OnStepResult(s, nil, &skip)
		}
		return inst, false, nil
	}
	if !inst.Preexisting {
		res.Provisioned = append(res.Provisioned, inst)
	}
	return inst, true, nil
}
