package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic/builtin"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic/fetch"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// `graphlume semantic` and the `init` step that offers it: the one place a
// person opts in to, inspects and turns off local semantic search.
//
// Every download path ends in fetch.Enable, which records consent only after
// the asset is verified in the cache, and every runtime path (index, context,
// search, serve) reads that consent with fetch.Locate, which never dials. No
// MCP tool reaches this file or the fetch package.

// semanticUsage is the opening of every help text that names the model: what
// is fetched, what it is for, and what never happens.
const semanticUsage = `Semantic search finds code by meaning: "where do we charge the card" can find
capturePayment although the two share no word. It is a discovery aid only: it
helps choose where to start, and everything reached from there still comes from
the graph with its own confidence. It is off until you turn it on.

It runs entirely on this machine. Release builds carry the model (about 17 MB,
pinned by a SHA-256 compiled into GraphLume), so turning it on downloads
nothing: init --all turns it on, as do --semantic on init and this command. A
build without the model (go install, a source build) has no default download
location: --model-dir DIR installs a file you copied there, and
GRAPHLUME_MODEL_MIRROR=URL downloads it from your own mirror, only after you say
yes (a terminal answer, --yes, --semantic on init, or this command); the
checksum applies either way. Your repository's .graphlume.yml cannot turn it on,
and no agent tool can. GRAPHLUME_OFFLINE=1 forbids the download.`

func newSemanticCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "semantic",
		Short: "Turn local semantic (by-meaning) search on or off, and see its state",
		Long:  semanticUsage,
	}
	cmd.AddCommand(newSemanticEnableCmd(g), newSemanticDisableCmd(g), newSemanticStatusCmd(g), newSemanticEmbedCmd(g))
	return cmd
}

// ------------------------------------------------------------------ enable

func newSemanticEnableCmd(g *Global) *cobra.Command {
	var (
		assumeYes bool
		modelDir  string
	)
	cmd := &cobra.Command{
		Use:   "enable",
		Short: "Opt in to semantic search: fetch the model and embed the existing index",
		Long: semanticUsage + `

Running this command is the consent: the model is fetched if it is not already
in the cache (~/.graphlume/models), verified, and recorded in your user config
(never in the repository). The index you already have is then embedded in place,
without re-indexing: its run is unchanged. Run it again at any time; it is
idempotent, and only symbols whose text changed are embedded again.

--yes accepts a changed pinned model without asking: when a new GraphLume pins a
different model than the one you agreed to, a terminal is asked again and
without one this command stops unless --yes is given.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			in := bufio.NewReader(cmd.InOrStdin())

			ask := fetch.Ask{Explicit: true}
			changed, err := g.pinnedModelChanged()
			if err != nil {
				return err
			}
			terminal := setupInteractive()
			if changed {
				// A different asset than the one agreed to is not covered by
				// the earlier yes: ask again, or take --yes.
				ask = fetch.Ask{AssumeYes: assumeYes, Interactive: terminal,
					Prompt: newSemanticPrompter(in, cmd.ErrOrStderr()).prompt}
			}
			// Under --json stdout is the report and nothing else.
			said := out
			if g.JSON {
				said = io.Discard
			}
			res, err := g.enableSemantic(ctx, ask, modelDir, true, said)
			if err != nil {
				return enableFailure(res, err)
			}
			if !res.Outcome.Enabled {
				if changed && terminal {
					return fmt.Errorf("semantic search stays off: you did not accept the model this GraphLume pins (%s, sha256 %.12s)",
						res.Pin.ModelID, res.Pin.SHA256)
				}
				if changed {
					return fmt.Errorf("semantic search stays off: the model this GraphLume pins (%s, sha256 %.12s) is not the one you agreed to, "+
						"and there is no terminal to ask; run `graphlume semantic enable --yes` to accept it", res.Pin.ModelID, res.Pin.SHA256)
				}
				return fmt.Errorf("semantic search was not enabled: %s", res.Outcome.Skipped)
			}
			if g.JSON {
				return emitJSON(out, res.report())
			}
			res.print(NewUI(out))
			return nil
		},
	}
	cmd.Flags().BoolVarP(&assumeYes, "yes", "y", false, "accept a changed pinned model without asking")
	cmd.Flags().StringVar(&modelDir, "model-dir", "", "install the model from DIR, which holds the pinned asset file, instead of downloading it (air-gapped machines)")
	return cmd
}

// enableFailure makes a failed enable say what happened to consent: nothing
// was recorded when the fetch failed, and everything was when only the
// embedding of the existing index did (the index lock was held, say).
func enableFailure(res semanticEnabled, err error) error {
	if res.Outcome.Enabled {
		return fmt.Errorf("semantic search is on (the model is verified and your consent is recorded), "+
			"but the index could not be embedded: %w; run `graphlume semantic enable` again", err)
	}
	return fmt.Errorf("semantic search was not enabled, and nothing was recorded: %w", err)
}

// pinnedModelChanged reports whether the user consented to some asset that is
// not the one this build pins: a newer GraphLume pins a different file.
func (g *Global) pinnedModelChanged() (bool, error) {
	pin, ok := lookupSemanticPin(semanticDefaultName)
	if !ok {
		return false, fmt.Errorf("this build does not know the semantic model %q", semanticDefaultName)
	}
	c := g.cfg.Semantic
	return c.Enabled && !c.Covers(pin.ModelID, pin.SHA256), nil
}

// semanticEnabled is what enabling did, for the text and JSON reports.
type semanticEnabled struct {
	Pin         semantic.Pin
	Outcome     fetch.Outcome
	WasEnabled  bool
	ConsentFile string
	// Embedding says what happened to the existing index: nil when there
	// is none, or when the caller indexes next.
	Embedding *pipeline.EmbedStats
	Run       int64
	NoIndex   bool
	Duration  time.Duration
	// Deferred means the caller embeds as part of the index pass it runs next.
	Deferred bool
}

// enableSemantic is the opt-in shared by `semantic enable` and `init`:
// fetch.Enable under ask, then the existing index embedded under the index
// lock when embed is set. A failed fetch records nothing.
func (g *Global) enableSemantic(ctx context.Context, ask fetch.Ask, modelDir string, embed bool, out io.Writer) (semanticEnabled, error) {
	var res semanticEnabled
	pin, ok := lookupSemanticPin(semanticDefaultName)
	if !ok {
		return res, fmt.Errorf("this build does not know the semantic model %q", semanticDefaultName)
	}
	res.Pin = pin
	opts := fetch.Options{Pin: pin, ModelDir: modelDir, Restrictions: g.cfg.Restrictions}
	uc, err := config.UserConfigPath()
	if err != nil {
		return res, err
	}
	res.ConsentFile = uc
	before, err := config.ReadSemanticConsent(uc)
	if err != nil {
		return res, err
	}
	if p := before.CapProblem(); p != "" && !ask.Decline {
		// Refused before anything is fetched: the vectors could not be
		// written with this cap, and the runtime would stay off.
		return res, errors.New(p)
	}
	res.WasEnabled = before.Covers(pin.ModelID, pin.SHA256)
	inBinary := builtin.Has(pin)
	if !inBinary && !res.WasEnabled && !ask.Decline && (ask.Explicit || ask.AssumeYes) {
		// Said before the work, because the work is a download.
		if offer := semanticOffer(pin, modelDir); offer != "" {
			_, _ = fmt.Fprintf(out, "Semantic search model: %s\n", offer)
		}
	}
	start := time.Now()
	// The download is one silent request otherwise. When a question comes
	// first, the line starts after a yes, not over the question.
	stopFetch := func() {}
	startFetch := func() {
		if !inBinary && !g.Quiet && !g.JSON {
			stopFetch = busyOn(out, "Getting the semantic search model")
		}
	}
	if inner := ask.Prompt; inner != nil && ask.Interactive && !ask.AssumeYes && !ask.Explicit {
		ask.Prompt = func(ctx context.Context, o fetch.Offer) (bool, error) {
			ok, err := inner(ctx, o)
			if ok && err == nil {
				startFetch()
			}
			return ok, err
		}
	} else {
		startFetch()
	}
	res.Outcome, err = fetch.Enable(ctx, ask, opts)
	stopFetch()
	if err != nil {
		return res, err
	}
	if !res.Outcome.Enabled {
		return res, nil
	}
	c, err := config.ReadSemanticConsent(uc)
	if err != nil {
		return res, err
	}
	g.useSemanticConsent(c)
	if !embed {
		res.Deferred = true
		res.Duration = time.Since(start)
		return res, nil
	}
	stopEmbed := func() {}
	if !g.Quiet && !g.JSON {
		stopEmbed = busyOn(out, "Embedding the index's symbols")
	}
	err = g.embedExistingIndex(ctx, &res)
	stopEmbed()
	if err != nil {
		return res, err
	}
	res.Duration = time.Since(start)
	return res, nil
}

// semanticOffer is the one line that says what is fetched, how big it is,
// where from and which bytes will be accepted.
func semanticOffer(pin semantic.Pin, modelDir string) string {
	from := ""
	if m := strings.TrimSpace(os.Getenv(fetch.MirrorEnv)); m != "" {
		// A mirror's URL may carry user:password; it is used, never shown.
		from = download.Redact(strings.TrimRight(m, "/")+"/"+pin.AssetName) + " (" + fetch.MirrorEnv + ")"
	}
	if modelDir != "" {
		from = "--model-dir " + modelDir
	}
	if from == "" {
		return ""
	}
	return fmt.Sprintf("%s, %.1f MB, %s license, converted from %s at %.7s\n  from:   %s\n  sha256: %s",
		pin.ModelID, float64(pin.Size)/1e6, pin.License, pin.UpstreamRepo, pin.UpstreamCommit, from, pin.SHA256)
}

// embedExistingIndex brings the committed run's vectors up to date with the
// model just enabled, in place: no re-index, and the run id is unchanged.
func (g *Global) embedExistingIndex(ctx context.Context, res *semanticEnabled) error {
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); err != nil {
		res.NoIndex = true
		return nil
	}
	m, pin := g.semanticRuntime().Model()
	if m == nil {
		// Consent is recorded and the asset verified, so this is a model
		// that does not load: the runtime has said why, once.
		return errors.New("the model was verified but could not be loaded; see the message above")
	}
	unlock, err := lockIndex(ctx, dbPath)
	if err != nil {
		return err
	}
	defer unlock()
	db, err := openWritable(ctx, g, dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) {
			res.NoIndex = true
			return nil
		}
		return fmt.Errorf("read the current index revision: %w", err)
	}
	st, err := pipeline.EmbedRun(ctx, reg, run.ID, pipeline.EmbedOptions{
		Model: m, ModelSHA256: pin.SHA256, MaxSymbols: g.cfg.Semantic.MaxSymbols,
	})
	if err != nil {
		return fmt.Errorf("embed the index: %w", err)
	}
	res.Embedding, res.Run = &st, run.ID
	markVectorsComplete(embedJobPath(dbPath), run.ID, st.Kept)
	return nil
}

func (r semanticEnabled) source() string {
	switch r.Outcome.Result.Source {
	case fetch.SourceDownload:
		return "downloaded and verified"
	case fetch.SourceMirror:
		return "downloaded from " + fetch.MirrorEnv + " and verified"
	case fetch.SourceModelDir:
		return "installed from --model-dir and verified"
	case fetch.SourceBuiltin:
		return "built into GraphLume, nothing downloaded"
	default:
		return "already in the cache, verified"
	}
}

// print is the text report of an enable.
func (r semanticEnabled) print(ui *UI) {
	ui.Success("Semantic search is on: %s (%s)", r.Pin.ModelID, r.source())
	if r.Outcome.Result.Path != "" {
		ui.Info("model file: %s", r.Outcome.Result.Path)
	}
	for _, n := range r.Outcome.Result.Notes {
		ui.Warn("%s", n)
	}
	if !r.WasEnabled {
		ui.Info("consent recorded in %s (your user config, never the repository)", r.ConsentFile)
	}
	switch {
	case r.Deferred:
		ui.Info("vectors are written as part of the index pass that follows")
	case r.NoIndex:
		ui.Info("there is no index here yet; vectors are written when you run `graphlume index`")
	case r.Embedding != nil:
		st := r.Embedding
		ui.Info("index run %d: %d of %d eligible symbols embedded in %s (%d new or changed, %d unchanged)",
			r.Run, st.Kept, st.Eligible, roundForPeople(r.Duration), st.Embedded, st.Unchanged)
		if st.Capped > 0 {
			ui.Warn("%d symbols were left out by semantic.max_symbols (%d); exported and top-level symbols are kept first", st.Capped, st.Cap)
		}
	}
	ui.Info("a running `graphlume watch` or `graphlume serve` picks this up the next time it starts")
}

// semanticReport is the JSON of `semantic enable`.
type semanticReport struct {
	Enabled        bool     `json:"enabled"`
	Model          string   `json:"model"`
	SHA256         string   `json:"sha256"`
	Source         string   `json:"source"`
	AlreadyOn      bool     `json:"already_enabled"`
	ModelFile      string   `json:"model_file,omitempty"`
	ConsentFile    string   `json:"consent_file"`
	IndexRun       int64    `json:"index_run,omitempty"`
	NoIndex        bool     `json:"no_index,omitempty"`
	Eligible       int      `json:"eligible_symbols"`
	Embedded       int      `json:"embedded_symbols"`
	Changed        int      `json:"embedded_this_pass"`
	Capped         int      `json:"capped_symbols"`
	MaxSymbols     int      `json:"max_symbols"`
	DurationMS     int64    `json:"duration_ms"`
	DownloadedFrom string   `json:"downloaded_from,omitempty"`
	Notes          []string `json:"notes,omitempty"`
}

func (r semanticEnabled) report() semanticReport {
	out := semanticReport{
		Enabled: true, Model: r.Pin.ModelID, SHA256: r.Pin.SHA256, Source: string(r.Outcome.Result.Source),
		AlreadyOn: r.WasEnabled, ModelFile: r.Outcome.Result.Path, ConsentFile: r.ConsentFile,
		IndexRun: r.Run, NoIndex: r.NoIndex, DurationMS: r.Duration.Milliseconds(), DownloadedFrom: r.Outcome.Result.URL,
		Notes: r.Outcome.Result.Notes,
	}
	if st := r.Embedding; st != nil {
		out.Eligible, out.Embedded, out.Changed, out.Capped, out.MaxSymbols = st.Eligible, st.Kept, st.Embedded, st.Capped, st.Cap
	}
	return out
}

// ----------------------------------------------------------------- prompts

// semanticPrompter asks the one question `init` and a changed pin ask.
type semanticPrompter struct {
	in  *bufio.Reader
	out io.Writer
	// declinedBefore asks again after an earlier no: the default turns to
	// no, so Enter keeps semantic search off.
	declinedBefore bool
}

func newSemanticPrompter(in *bufio.Reader, out io.Writer) *semanticPrompter {
	return &semanticPrompter{in: in, out: out}
}

// prompt names the model, its size, its source and its SHA-256, then asks.
// The default is yes: the file is small, pinned and verified, the same class
// of download as the compiler indexers --yes accepts. End of input is not an
// answer and is not remembered as one.
func (p *semanticPrompter) prompt(ctx context.Context, o fetch.Offer) (bool, error) {
	_, _ = fmt.Fprintf(p.out, "\nSemantic search (optional): find code by meaning, on this machine.\n")
	_, _ = fmt.Fprintf(p.out, "    Model:    %s (%.1f MB, %s license)\n", o.ModelID, float64(o.Size)/1e6, o.License)
	_, _ = fmt.Fprintf(p.out, "    From:     %s\n", o.URL)
	_, _ = fmt.Fprintf(p.out, "    Upstream: %s at %.7s\n", o.UpstreamRepo, o.UpstreamCommit)
	_, _ = fmt.Fprintf(p.out, "    SHA-256:  %s (the download is refused if it differs)\n", o.SHA256)
	_, _ = fmt.Fprintf(p.out, "    Nothing else is sent anywhere; the model runs locally. Turn it off with `graphlume semantic disable`.\n")
	def := !p.declinedBefore
	if p.declinedBefore {
		_, _ = fmt.Fprintf(p.out, "    You declined this before; Enter keeps it off.\n")
	}
	ui := NewUI(p.out)
	for {
		ui.Prompt("Download it and enable semantic search?", def)
		line, err := readLineContext(ctx, p.in)
		if ctx.Err() != nil {
			_, _ = fmt.Fprintf(p.out, "\n")
			return false, ctx.Err()
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if err != nil && ans == "" {
			_, _ = fmt.Fprintf(p.out, "\n")
			return false, nil
		}
		switch ans {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		_, _ = fmt.Fprintf(p.out, "  Please answer y or n.\n")
	}
}

// readLineContext reads one line, giving up when ctx is cancelled: a terminal
// read cannot be interrupted, so it runs on its own goroutine.
func readLineContext(ctx context.Context, r *bufio.Reader) (string, error) {
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := r.ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case a := <-got:
		return a.line, a.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// ------------------------------------------------------------------ disable

func newSemanticDisableCmd(g *Global) *cobra.Command {
	var purge bool
	cmd := &cobra.Command{
		Use:   "disable",
		Short: "Turn semantic search off: clear the consent and delete this index's vectors",
		Long: `Clears the consent in your user config and deletes the vectors from this
repository's index. Lexical search is unchanged. The index itself is not touched
otherwise, and nothing is re-indexed.

--purge-model also removes the cached model file and its licence from
~/.graphlume/models, so nothing is left on disk; enabling again downloads it
again.

Other repositories keep their own unused vectors until you run this command in
each of them. A running ` + "`graphlume watch` or `graphlume serve`" + ` stops using the model
the next time it starts.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			pin, ok := lookupSemanticPin(semanticDefaultName)
			if !ok {
				return fmt.Errorf("this build does not know the semantic model %q", semanticDefaultName)
			}
			uc, err := config.UserConfigPath()
			if err != nil {
				return err
			}
			before, err := config.ReadSemanticConsent(uc)
			if err != nil {
				return err
			}

			opts := fetch.Options{Pin: pin}
			var cached []string
			if purge {
				cached = cachedModelFiles(pin)
			}
			// The index first, under its lock: a lock that cannot be had
			// stops the command with nothing changed. The consent is
			// cleared before the lock is let go, so an embedding job that
			// loaded the model earlier finds it off at its next step.
			dropped, reclaimed, note, err := g.dropVectors(ctx, func() error { return fetch.Disable(opts, purge) })
			if err != nil {
				return err
			}
			c, err := config.ReadSemanticConsent(uc)
			if err != nil {
				return err
			}
			g.useSemanticConsent(c)

			if g.JSON {
				return emitJSON(out, map[string]any{
					"enabled": false, "was_enabled": before.Enabled, "vectors_removed": dropped,
					"reclaimed_bytes": reclaimed, "model_purged": purge, "files_removed": cached,
					"consent_file": uc, "note": note,
				})
			}
			ui := NewUI(out)
			switch {
			case before.Enabled:
				ui.Success("Semantic search is off. The consent in %s is cleared.", uc)
			default:
				ui.Success("Semantic search is off (it was not on).")
			}
			if note != "" {
				ui.Info("%s", note)
			} else if dropped > 0 {
				ui.Info("removed %d vectors from this index%s", dropped, reclaimedSuffix(reclaimed))
			}
			if purge {
				if len(cached) == 0 {
					ui.Info("no cached model to remove")
				} else {
					ui.Info("removed the cached model: %s", strings.Join(cached, ", "))
				}
			} else if before.Enabled {
				ui.Info("the cached model stays in %s; `graphlume semantic disable --purge-model` removes it", filepath.Dir(modelPath(pin)))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&purge, "purge-model", false, "also remove the cached model file and its licence")
	return cmd
}

func reclaimedSuffix(n int64) string {
	if n <= 0 {
		return ""
	}
	return " (" + humanBytes(n) + " given back to the file system)"
}

func modelPath(pin semantic.Pin) string {
	return filepath.Join(fetch.DefaultCacheDir(), pin.AssetName)
}

// cachedModelFiles names the pinned assets, licences and leftovers present in
// the model cache: what --purge-model will remove.
func cachedModelFiles(pin semantic.Pin) []string {
	dir := fetch.DefaultCacheDir()
	if dir == "" {
		return nil
	}
	pins := append(semantic.Pins(), pin)
	seen := map[string]bool{}
	var out []string
	for _, p := range pins {
		for _, name := range []string{p.AssetName, p.AssetName + ".LICENSE"} {
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				out = append(out, name)
			}
		}
	}
	return out
}

// dropVectors deletes every vector from this project's index, under the
// index lock. An absent index, one from before semantic search, one from a
// newer GraphLume, or one that cannot be written has no vectors this build
// can remove: the note says so and the caller still clears the consent, which
// matters more. Only a lock that cannot be had is an error, with nothing
// changed.
//
// whileLocked (the consent's clearing) runs once the vectors are gone and
// before the lock is let go; its error is the command's. The embedding
// job's progress file is removed under the lock too, so nothing says
// vectors are coming.
func (g *Global) dropVectors(ctx context.Context, whileLocked func() error) (dropped, reclaimed int64, note string, err error) {
	dbPath := g.DBPath()
	if _, statErr := os.Stat(dbPath); statErr != nil {
		removeEmbedJob(embedJobPath(dbPath))
		return 0, 0, "there is no index in this repository, so there are no vectors to remove", whileLocked()
	}
	unlock, err := lockIndex(ctx, dbPath)
	if err != nil {
		return 0, 0, "", err
	}
	defer unlock()
	defer func() {
		if werr := whileLocked(); werr != nil && err == nil {
			err = werr
		}
	}()
	// The embedding job ends here: no progress file says vectors are
	// coming, and a detached job still running finds the consent off (and
	// the file gone) at its next step, under this lock, and stops before
	// it writes.
	removeEmbedJob(embedJobPath(dbPath))
	db, err := openWritableCurrent(ctx, dbPath)
	if err != nil {
		var outdated *store.ErrSchemaOutdated
		var newer *store.ErrSchemaNewer
		switch {
		case errors.As(err, &outdated):
			return 0, 0, "this index predates semantic search, so it holds no vectors", nil
		case errors.As(err, &newer):
			return 0, 0, "this index was written by a newer GraphLume; its vectors are left as they are and are unused while semantic search is off", nil
		}
		return 0, 0, fmt.Sprintf("the vectors in this index could not be removed (%v); they are unused while semantic search is off, and `graphlume semantic disable` tries again", err), nil
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	dropped, err = reg.DropEmbeddings(ctx)
	if err != nil {
		return 0, 0, fmt.Sprintf("the vectors in this index could not be removed (%v); they are unused while semantic search is off, and `graphlume semantic disable` tries again", err), nil
	}
	if dropped > 0 {
		reclaimed = g.compactPolicy().after(ctx, reg)
	}
	return dropped, reclaimed, "", nil
}

// ------------------------------------------------------------------- status

// semanticStatus is `graphlume semantic status`, and the figures the
// `graphlume status` line summarises.
type semanticStatus struct {
	Enabled bool   `json:"enabled"`
	Model   string `json:"model,omitempty"`
	// Upstream, License and DownloadURL say where the model comes from.
	Upstream    string `json:"upstream,omitempty"`
	License     string `json:"license,omitempty"`
	DownloadURL string `json:"download_url,omitempty"`
	ModelFile   string `json:"model_file,omitempty"`
	// ModelPresent is whether the consented model is in the cache and, for
	// `semantic status`, verified against its pin. Search is active only then.
	ModelPresent bool `json:"model_present"`
	// BuiltIn means the model is compiled into this binary, not cached.
	BuiltIn bool `json:"model_built_in"`
	// Active means semantic search is answering queries in a new process.
	Active bool `json:"active"`

	Indexed     bool   `json:"indexed"`
	IndexRun    int64  `json:"index_run,omitempty"`
	VectorsRun  int64  `json:"vectors_run,omitempty"`
	Eligible    int64  `json:"eligible_symbols"`
	Embedded    int64  `json:"embedded_symbols"`
	Capped      int64  `json:"capped_symbols"`
	MaxSymbols  int    `json:"max_symbols"`
	VectorBytes int64  `json:"vector_bytes"`
	BytesEach   int64  `json:"bytes_per_vector,omitempty"`
	Current     bool   `json:"vectors_current"`
	Note        string `json:"note,omitempty"`
	// Job is the embedding job while it has not finished.
	Job *semantic.JobProgress `json:"embedding_job,omitempty"`
}

// semanticStatusFor reads the state. deep verifies the cached model's
// SHA-256 (reading it whole); the one-line `status` only checks it exists.
func (g *Global) semanticStatusFor(ctx context.Context, deep bool) semanticStatus {
	c := g.cfg.Semantic
	st := semanticStatus{Enabled: c.Enabled, Model: c.Model, MaxSymbols: c.MaxSymbols}
	if st.MaxSymbols <= 0 {
		st.MaxSymbols = config.DefaultSemanticMaxSymbols
	}
	var pin semantic.Pin
	var pinned bool
	if c.Enabled {
		id := c.Model
		if id == "" {
			id = semanticDefaultName
		}
		st.Model = id
		pin, pinned = lookupSemanticPin(id)
		switch {
		case !pinned:
			st.Note = fmt.Sprintf("your user config names the model %q, which this build does not know; run `graphlume semantic enable`", id)
		case !c.Covers(pin.ModelID, pin.SHA256):
			st.Note = "this GraphLume pins a different model file than the one you agreed to; run `graphlume semantic enable` to review and accept it"
		default:
			st.Upstream = pin.UpstreamRepo + "@" + pin.UpstreamCommit
			st.License = pin.License
			if builtin.Has(pin) {
				st.BuiltIn, st.ModelPresent = true, true
			} else {
				if m := strings.TrimSpace(os.Getenv(fetch.MirrorEnv)); m != "" {
					st.DownloadURL = download.Redact(strings.TrimRight(m, "/") + "/" + pin.AssetName)
				}
				st.ModelFile = modelPath(pin)
				st.ModelPresent, st.Note = modelInCache(pin, st.ModelFile, deep)
			}
			st.Active = st.ModelPresent
			if p := c.CapProblem(); p != "" {
				st.Active, st.Note = false, "semantic search is off: "+p
			}
		}
	}

	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); err != nil {
		if st.Enabled && st.Note == "" {
			st.Note = "there is no index here yet; vectors are written when you run `graphlume index`"
		}
		return st
	}
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		if st.Enabled && st.Note == "" {
			st.Note = "the index cannot be read for vector counts (" + err.Error() + ")"
		}
		return st
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		if st.Enabled && st.Note == "" {
			st.Note = "nothing is indexed yet; vectors are written when you run `graphlume index`"
		}
		return st
	}
	st.Indexed, st.IndexRun = true, run.ID
	kinds := make([]string, len(pipeline.EmbeddableKinds))
	for i, k := range pipeline.EmbeddableKinds {
		kinds[i] = string(k)
	}
	if st.Eligible, err = reg.CountEmbeddable(ctx, run.ID, kinds); err != nil {
		return st
	}
	if st.Embedded, st.VectorBytes, err = reg.EmbeddingStats(ctx, run.ID); err != nil {
		return st
	}
	if st.Embedded > 0 {
		st.BytesEach = st.VectorBytes / st.Embedded
	}
	meta, err := reg.SemanticMeta(ctx)
	if err != nil {
		return st
	}
	if n, err := strconv.ParseInt(meta["run_id"], 10, 64); err == nil {
		st.VectorsRun = n
	}
	if !st.Enabled {
		if st.Embedded > 0 {
			st.Note = "semantic search is off but this index still holds vectors; `graphlume semantic disable` removes them"
		}
		return st
	}
	if st.Eligible > int64(st.MaxSymbols) {
		st.Capped = st.Eligible - int64(st.MaxSymbols)
	}
	want := st.Eligible - st.Capped
	repair := "run `graphlume semantic enable` to bring them up to date"
	if p, ok := semantic.ReadJob(embedJobPath(dbPath)); ok && !p.Finished() {
		st.Job = &p
		st.Note = firstNonEmpty(st.Note, fmt.Sprintf("the embedding job is %d%% done; search by meaning is degraded "+
			"until it finishes (`graphlume semantic embed` resumes a job that stopped)", p.Percent()))
	}
	switch {
	case !pinned || !c.Covers(pin.ModelID, pin.SHA256):
		// the note above already says why
	case st.Embedded == 0 && st.Eligible == 0:
		st.Current = true
	case st.Embedded == 0:
		st.Note = firstNonEmpty(st.Note, "no symbol has a vector yet; "+repair)
	case meta["model_id"] != pin.ModelID || meta["model_sha256"] != pin.SHA256:
		st.Note = firstNonEmpty(st.Note, "the vectors were made by a different model than the pinned one; "+repair)
	case st.VectorsRun != run.ID:
		st.Note = firstNonEmpty(st.Note, fmt.Sprintf("the vectors are for index run %d and the index is at run %d; %s", st.VectorsRun, run.ID, repair))
	case st.Embedded != want:
		st.Note = firstNonEmpty(st.Note, fmt.Sprintf("%d of %d symbols have vectors; %s", st.Embedded, want, repair))
	default:
		st.Current = true
	}
	return st
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// modelInCache reports whether the pinned asset is at path: verified against
// its SHA-256 when deep, otherwise present at the pinned size.
func modelInCache(pin semantic.Pin, path string, deep bool) (bool, string) {
	if deep {
		if err := fetch.Verify(path, pin); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, "the model is not in the cache (" + path + "); results are lexical only until you run `graphlume semantic enable`"
			}
			return false, "the cached model does not match its pin (" + err.Error() + "); run `graphlume semantic enable` to fetch it again"
		}
		return true, ""
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != pin.Size {
		return false, "the model is not in the cache; results are lexical only until you run `graphlume semantic enable`"
	}
	return true, ""
}

func newSemanticStatusCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether semantic search is on, which model, and how current its vectors are",
		Long: `Reports whether semantic search is on, the model and where it comes from, how
many symbols have vectors out of how many are eligible, the bytes the vectors
take, and whether they are current with the index (the run they were written for
against the run the index is at). The cap, semantic.max_symbols, is named when it
leaves symbols out.

Reads the index and your user config; changes nothing and never uses the network.
With --json the same figures are printed as JSON.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st := g.semanticStatusFor(cmd.Context(), true)
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), st)
			}
			w := cmd.OutOrStdout()
			if !st.Enabled {
				_, _ = fmt.Fprintf(w, "Semantic search: off\n")
				if st.Note != "" {
					_, _ = fmt.Fprintf(w, "  %s\n", st.Note)
				}
				if colorSupported(w) {
					nextStepLine(w, "Turn it on:", "graphlume semantic enable")
				} else {
					_, _ = fmt.Fprintf(w, "  Turn it on with `graphlume semantic enable`.\n")
				}
				return nil
			}
			_, _ = fmt.Fprintf(w, "Semantic search: on\n")
			_, _ = fmt.Fprintf(w, "  Model:    %s\n", st.Model)
			switch {
			case st.Upstream != "" && st.BuiltIn:
				_, _ = fmt.Fprintf(w, "  Source:   %s (%s license), built into this binary\n", st.Upstream, st.License)
			case st.Upstream != "" && st.DownloadURL != "":
				_, _ = fmt.Fprintf(w, "  Source:   %s (%s license), %s\n", st.Upstream, st.License, st.DownloadURL)
			case st.Upstream != "":
				_, _ = fmt.Fprintf(w, "  Source:   %s (%s license), not built into this binary\n", st.Upstream, st.License)
			}
			switch {
			case st.BuiltIn:
			case st.ModelPresent:
				_, _ = fmt.Fprintf(w, "  Cached:   %s (verified)\n", st.ModelFile)
			case st.ModelFile != "":
				_, _ = fmt.Fprintf(w, "  Cached:   no (%s)\n", st.ModelFile)
			}
			if st.Indexed {
				_, _ = fmt.Fprintf(w, "  Vectors:  %d of %d eligible symbols, %s", st.Embedded, st.Eligible, humanBytes(st.VectorBytes))
				if st.BytesEach > 0 {
					_, _ = fmt.Fprintf(w, " (%d bytes each)", st.BytesEach)
				}
				_, _ = fmt.Fprintln(w)
				if st.Capped > 0 {
					_, _ = fmt.Fprintf(w, "  Cap:      semantic.max_symbols is %d, so %d symbols are left out\n", st.MaxSymbols, st.Capped)
				}
				if st.Current {
					_, _ = fmt.Fprintf(w, "  Current:  yes, written for index run %d\n", st.IndexRun)
				} else {
					_, _ = fmt.Fprintf(w, "  Current:  NO (index run %d, vectors from run %d)\n", st.IndexRun, st.VectorsRun)
				}
			}
			if st.Job != nil {
				_, _ = fmt.Fprintf(w, "  Job:      embedding, %d%% done (%d of %d symbols)\n", st.Job.Percent(), st.Job.Done, st.Job.Total)
			}
			if st.Note != "" {
				_, _ = fmt.Fprintf(w, "  Note:     %s\n", st.Note)
			}
			return nil
		},
	}
}

// semanticLine is the one-line summary `graphlume status` carries.
func (s semanticStatus) line() string {
	switch {
	case !s.Enabled && s.Embedded > 0:
		return "off, but this index still holds vectors (graphlume semantic disable removes them)"
	case !s.Enabled:
		return "off (opt-in: graphlume semantic enable)"
	case s.Note != "" && !s.Active:
		return "on, but not working: " + s.Note
	case !s.Indexed:
		return "on (" + s.Model + "); vectors are written when you run graphlume index"
	case s.Current:
		return fmt.Sprintf("on (%s): %d of %d eligible symbols embedded, %s, current with the index",
			s.Model, s.Embedded, s.Eligible, humanBytes(s.VectorBytes))
	default:
		return fmt.Sprintf("on (%s): STALE, %d of %d eligible symbols embedded; %s", s.Model, s.Embedded, s.Eligible, s.Note)
	}
}
