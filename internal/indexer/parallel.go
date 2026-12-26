package indexer

import (
	"context"
	"log/slog"
	"path"
	"path/filepath"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/errs"
)

// executeParallel runs the plan's indexers with up to plan.MaxParallel of
// them at once (accuracy.indexers.max_parallel in user config, which was
// parsed and then ignored). It is opt-in on purpose: scip-typescript and
// scip-python each hold a Node heap of up to NodeHeapMB, so two at once on a
// small machine can exhaust memory, and the default of one keeps the
// sequential path in Execute exactly as it was.
//
// Installation stays sequential and comes first, because it can prompt. The
// results keep plan order whatever order the runs finish in, so a caller sees
// the same Indexes and Skipped either way. In exact mode the first failure in
// plan order is returned, and the runs still in flight are cancelled.
func executeParallel(ctx context.Context, plan Plan, runnable []Step, prov *Provisioner, exec *Executor, res Results, opts Options, log *slog.Logger) (Results, error) {

	type job struct {
		step Step
		inst Installed
	}
	var jobs []job
	for idx, s := range runnable {
		if err := ctx.Err(); err != nil {
			return res, errs.Wrap(errs.KindCancelled, "indexer.Execute", err)
		}
		inst, ran, err := installStep(ctx, plan, s, idx+1, len(runnable), prov, &res, opts)
		if err != nil {
			return res, err
		}
		if !ran {
			continue
		}
		jobs = append(jobs, job{step: s, inst: inst})
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type outcome struct {
		out Execution
		err error
		dur time.Duration
		// genuine is false for a run that failed because a failure elsewhere
		// cancelled it (exact mode): reporting that error would hide the
		// indexer that actually failed.
		genuine bool
	}
	outcomes := make([]outcome, len(jobs))
	sem := make(chan struct{}, plan.MaxParallel)
	// The runs of one Gradle build take turns; see gradleBuildRoot.
	turns := map[string]chan struct{}{}
	for _, j := range jobs {
		if b := gradleBuildRoot(plan.RepoRoot, j.step.Project); b != "" && turns[b] == nil {
			turns[b] = make(chan struct{}, 1)
		}
	}
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			// Its turn first, so that a run waiting for it holds no slot.
			if turn := turns[gradleBuildRoot(plan.RepoRoot, j.step.Project)]; turn != nil {
				select {
				case turn <- struct{}{}:
				case <-runCtx.Done():
					outcomes[i] = outcome{err: errs.Wrap(errs.KindCancelled, "indexer.Execute", runCtx.Err())}
					return
				}
				defer func() { <-turn }()
			}
			select {
			case sem <- struct{}{}:
			case <-runCtx.Done():
				outcomes[i] = outcome{err: errs.Wrap(errs.KindCancelled, "indexer.Execute", runCtx.Err())}
				return
			}
			defer func() { <-sem }()
			if opts.OnStepStart != nil {
				opts.OnStepStart(j.step, i+1, len(jobs))
			}
			log.Info("running indexer",
				"indexer", string(j.step.Indexer),
				"language", string(j.step.Project.Language),
				"project_dir", j.step.Project.Dir)
			stepStart := time.Now()
			out, err := exec.Run(runCtx, j.inst, j.step.Project, plan.RepoRoot, res.OutputDir)
			dur := time.Since(stepStart)
			if opts.OnStepDone != nil {
				opts.OnStepDone(j.step, i+1, len(jobs), dur, err)
			}
			genuine := err != nil && (runCtx.Err() == nil || ctx.Err() != nil)
			outcomes[i] = outcome{out: out, err: err, dur: dur, genuine: genuine}
			if opts.OnStepResult != nil {
				// What the loop after wg.Wait records for this step.
				switch {
				case err == nil:
					opts.OnStepResult(j.step, &out, nil)
				case plan.Accuracy != config.AccuracyExact:
					opts.OnStepResult(j.step, nil, &Skip{
						Project: j.step.Project, Indexer: j.step.Indexer,
						Reason: failureReason(err), Err: err,
						Diagnostic: out.Diagnostic,
					})
				}
			}
			if genuine && plan.Accuracy == config.AccuracyExact {
				cancel()
			}
		}(i, j)
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return res, errs.Wrap(errs.KindCancelled, "indexer.Execute", err)
	}
	if plan.Accuracy == config.AccuracyExact {
		// The first failure in plan order that was not caused by our own
		// cancellation; the sequential path would have reported it.
		for _, o := range outcomes {
			if o.err != nil && o.genuine {
				return res, errs.Wrap(errs.KindOf(o.err), "indexer.Execute", o.err)
			}
		}
	}
	for i, o := range outcomes {
		s := jobs[i].step
		if o.err != nil {
			if plan.Accuracy == config.AccuracyExact {
				return res, errs.Wrap(errs.KindOf(o.err), "indexer.Execute", o.err)
			}
			res.Skipped = append(res.Skipped, Skip{
				Project: s.Project, Indexer: s.Indexer,
				Reason: failureReason(o.err), Err: o.err,
				Diagnostic: o.out.Diagnostic,
			})
			continue
		}
		res.Indexes = append(res.Indexes, o.out)
	}
	return res, nil
}

// gradleBuildRoot is the directory of the Gradle build that p belongs to: the
// topmost one from p up to repoRoot with a settings file, or p's own. It is ""
// for a project Gradle does not build.
//
// Gradle compiles in the tree, into each project's build/, and a run on one
// project of a build compiles those it uses as well. Two runs on one build at a
// time delete the classes the other is reading, and one of them fails.
func gradleBuildRoot(repoRoot string, p Project) string {
	if p.Language != LangJava || javaBuildTool(p) != "gradle" {
		return ""
	}
	dir := path.Clean(p.Dir)
	root := dir
	for {
		for _, name := range []string{"settings.gradle", "settings.gradle.kts"} {
			if isRegularFile(filepath.Join(repoRoot, filepath.FromSlash(dir), name)) {
				root = dir
			}
		}
		if dir == "." || dir == "/" {
			return root
		}
		dir = path.Dir(dir)
	}
}
