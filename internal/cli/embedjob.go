package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/semantic"
)

// The embedding job. `init` publishes the graph first and embeds after: a
// first index answers as soon as its graph is committed, and semantic search
// says it is degraded, with how far the job is, until the vectors are
// written. The job commits in steps and records its progress in
// .graphlume/embed-job.json, so a job that is killed is resumed by
// `graphlume semantic embed` (or finished by the next index pass, which
// embeds what is missing).

// embedJobPending, when set, runs after the graph is published and the
// progress file says pending, just before the job starts in the
// foreground; a test seam.
var embedJobPending func(dbPath string)

// embedJobPath is the progress file of the index at dbPath.
func embedJobPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), semantic.JobFile)
}

// setEmbedDeferred makes this command's index passes publish without
// embedding (deferred) or embed again. init defers, then runs the job.
func (g *Global) setEmbedDeferred(deferred bool) {
	g.embedDeferred = deferred
	if g.sem != nil {
		g.sem.deferred = deferred
	}
}

// markEmbeddingPending records, after the graph is published, that its
// vectors are still to come: search by meaning reports itself degraded from
// here until the job finishes. Nothing is written when semantic search is
// off.
func (g *Global) markEmbeddingPending(ctx stdctx.Context) {
	rt := g.semanticRuntime()
	if m, _ := rt.Model(); m == nil {
		return
	}
	o, _ := rt.embedOptions()
	dbPath := g.DBPath()
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return
	}
	p, err := pipeline.EmbedJobProgress(ctx, reg, run.ID, o)
	if err != nil {
		return
	}
	p.State = semantic.JobPending
	if err := semantic.WriteJob(embedJobPath(dbPath), p); err != nil {
		g.Log().Warn("record the pending embedding job", "error", err)
	}
}

// runEmbeddingJob runs (or resumes) the embedding job over the committed
// index: each step computes its vectors without the index lock and takes
// it only to write them.
func (g *Global) runEmbeddingJob(ctx stdctx.Context) (semantic.JobProgress, error) {
	o, ok := g.semanticRuntime().embedOptions()
	if !ok {
		return semantic.JobProgress{}, errors.New("semantic search is off or its model could not be loaded; `graphlume semantic enable` turns it on")
	}
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); err != nil {
		return semantic.JobProgress{}, errors.New("there is no index here yet; run `graphlume index`")
	}
	unlock, err := lockIndex(ctx, dbPath)
	if err != nil {
		return semantic.JobProgress{}, err
	}
	db, err := openWritable(ctx, g, dbPath)
	unlock()
	if err != nil {
		return semantic.JobProgress{}, err
	}
	defer func() { _ = db.Close() }()
	path := embedJobPath(dbPath)
	p, err := pipeline.RunEmbedJob(ctx, registry.New(db), o, path, pipeline.EmbedJobConfig{
		Lock:     func(ctx stdctx.Context) (func(), error) { return lockIndex(ctx, dbPath) },
		Continue: newEmbedJobGuard(path, semanticConsentOn),
	})
	if errors.Is(err, pipeline.ErrEmbedJobStopped) {
		if on, cerr := semanticConsentOn(); cerr == nil && !on {
			// Turned off while the job ran: a progress file it wrote after
			// the disable removed the last one must not say vectors are
			// coming.
			removeEmbedJob(path)
		}
	}
	return p, err
}

// semanticConsentOn reports whether the user's consent to semantic search
// is on now, read from the user config each time.
func semanticConsentOn() (bool, error) {
	uc, err := config.UserConfigPath()
	if err != nil {
		return false, err
	}
	c, err := config.ReadSemanticConsent(uc)
	if err != nil {
		return false, err
	}
	return c.Enabled, nil
}

// newEmbedJobGuard is the embedding job's Continue check, asked under the
// index lock before each step writes. The job goes on only while semantic
// search is on and, once it has written, while the progress file at path is
// still there and still its own: `semantic disable` removes the file, and a
// newer job or a full index pass that took the job over rewrites it. The
// first step may start without a file or from one a killed job left.
func newEmbedJobGuard(path string, enabled func() (bool, error)) func(stdctx.Context) error {
	first := true
	return func(stdctx.Context) error {
		on, err := enabled()
		if err != nil {
			return fmt.Errorf("the semantic consent could not be read: %w", err)
		}
		if !on {
			return errors.New("semantic search was turned off")
		}
		if first {
			first = false
			return nil
		}
		p, ok := semantic.ReadJob(path)
		if !ok {
			return errors.New("its progress file was removed")
		}
		if p.PID != os.Getpid() {
			return fmt.Errorf("process %d took the job over", p.PID)
		}
		return nil
	}
}

// removeEmbedJob removes the embedding job's progress file, if any.
func removeEmbedJob(path string) { _ = os.Remove(path) } //nolint:gosec // G703: built from the project's own .graphlume directory or index path

// backgroundEmbedding decides whether init leaves the embedding job to a
// detached process: at a person's terminal, as the compiler enrichment.
func backgroundEmbedding(g *Global) bool {
	return !g.JSON && !g.ephemeral && setupInteractive() && !inCIOrContainer() && !onNetworkFS(g)
}

// startEmbeddingJob runs the job after init published the graph: detached
// at a terminal, otherwise here. It never fails init: the graph is already
// committed, and an unfinished job is resumed later. It returns the job's
// progress, or nil when semantic search is off.
func startEmbeddingJob(ctx stdctx.Context, g *Global, ui *UI, out io.Writer) *semantic.JobProgress {
	if m, _ := g.semanticRuntime().Model(); m == nil {
		return nil
	}
	dbPath := g.DBPath()
	if backgroundEmbedding(g) {
		err := spawnEmbedder(g.Config().RepoRoot, filepath.Dir(dbPath))
		if err == nil {
			p, _ := semantic.ReadJob(embedJobPath(dbPath))
			_, _ = fmt.Fprintln(out)
			ui.Success("The graph is answering. Semantic vectors are being written in the background; " +
				"search by meaning says how far they are (graphlume semantic status).")
			return &p
		}
		ui.Warn("Could not start the embedding job in the background (%v); embedding here.", err)
	}
	if embedJobPending != nil {
		embedJobPending(dbPath)
	}
	spin := newProgressBar(out, "embed", g.Quiet || g.JSON)
	spin.StartSpinTTYOnly("Writing semantic vectors (the graph already answers)...")
	p, err := g.runEmbeddingJob(ctx)
	spin.Stop()
	if err != nil && ctx.Err() == nil {
		ui.Warn("Semantic vectors are %d%% done (%v); the graph is unaffected, and `graphlume semantic embed` finishes them.", p.Percent(), err)
	}
	return &p
}

// spawnEmbedder starts `graphlume semantic embed` detached for the project at
// root, its output in indexDir/logs/embed.log.
func spawnEmbedder(root, indexDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logPath, err := enrichLogPath(indexDir)
	if err != nil {
		return err
	}
	logf, err := openLogFile(filepath.Join(filepath.Dir(logPath), "embed.log"))
	if err != nil {
		return err
	}
	defer func() { _ = logf.Close() }()
	c := exec.Command(exe, "semantic", "embed", "--detached", "--project", root) //nolint:gosec // G204: this binary; root is only ever the value of --project, which pflag takes whole even when it starts with '-'
	c.Dir = root
	c.Stdin = nil
	c.Stdout, c.Stderr = logf, logf
	return startDetached(c)
}

// markVectorsComplete closes an unfinished embedding job once a full pass
// (an index pass or `semantic enable`) has written runID's vectors.
func markVectorsComplete(path string, runID int64, kept int) {
	if path == "" {
		return
	}
	p, ok := semantic.ReadJob(path)
	if !ok || p.Finished() {
		return
	}
	_ = semantic.WriteJob(path, semantic.JobProgress{RunID: runID, Total: kept, Done: kept, State: semantic.JobDone})
}

func newSemanticEmbedCmd(g *Global) *cobra.Command {
	var detached bool
	cmd := &cobra.Command{
		Use:   "embed",
		Short: "Write the semantic vectors the index is missing, resuming an unfinished embedding job",
		Long: `Runs the embedding job over the committed index: the vectors of every symbol
that has none are written in steps, each committed as it finishes, and
.graphlume/embed-job.json records how far the job is. init starts this job
after it publishes the graph; run it yourself to finish a job that stopped
(a closed laptop, a killed process). It resumes from the vectors already
written, and does nothing when they are complete.

The graph answers while it runs: search by meaning says it is degraded, with
the share done, until it finishes.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if detached {
				lowerPriority()
			}
			p, err := g.runEmbeddingJob(cmd.Context())
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), p)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Semantic vectors: %d of %d symbols, done (index run %d).\n", p.Done, p.Total, p.RunID)
			return nil
		},
	}
	cmd.Flags().BoolVar(&detached, "detached", false, "")
	_ = cmd.Flags().MarkHidden("detached")
	return cmd
}
