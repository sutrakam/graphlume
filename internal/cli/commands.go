package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/auditfile"
	"github.com/sutrakam/graphlume/internal/autorun"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/enrich"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/indexhealth"
	"github.com/sutrakam/graphlume/internal/lease"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/observe"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"
	"github.com/sutrakam/graphlume/internal/store"

	"github.com/spf13/cobra"
)

func osName() string   { return runtime.GOOS }
func archName() string { return runtime.GOARCH }

// JSONSchemaVersion is the version every --json object document carries as
// "schema_version". Fields are only ever added (see docs/CLI.md); the version
// changes when a field is removed or its meaning changes.
const JSONSchemaVersion = 1

// emitJSON writes v as one indented JSON document. An empty list is written
// as [] and an empty map as {}, never null (see emptyCollections). A document
// that is an object starts with "schema_version" (see JSONSchemaVersion).
func emitJSON(w io.Writer, v any) error {
	b, err := json.Marshal(emptyCollections(v))
	if err != nil {
		return err
	}
	if len(b) > 1 && b[0] == '{' {
		stamp := []byte(`{"schema_version":` + strconv.Itoa(JSONSchemaVersion))
		if b[1] != '}' {
			stamp = append(stamp, ',')
		}
		b = append(stamp, b[1:]...)
	}
	return indentTo(w, b)
}

// emitStandardJSON writes a document whose shape a standard fixes (SARIF,
// CycloneDX), without a schema_version key.
func emitStandardJSON(w io.Writer, v any) error {
	b, err := json.Marshal(emptyCollections(v))
	if err != nil {
		return err
	}
	return indentTo(w, b)
}

func indentTo(w io.Writer, b []byte) error {
	var buf bytes.Buffer
	if err := json.Indent(&buf, b, "", "  "); err != nil {
		return err
	}
	buf.WriteByte('\n')
	_, err := w.Write(buf.Bytes())
	return err
}

// writeIfAbsent creates path, mode 0600, with content when nothing is there.
// It never writes through a link: a repository can commit the file, or its
// directory, as one (a dangling link included, which os.Stat reports as
// absent and os.WriteFile would follow), so either is refused.
func writeIfAbsent(path, content string) error {
	if err := refuseLinkedIndexDir(filepath.Dir(path)); err != nil {
		return err
	}
	if err := refuseTrackedIndexDirAt(filepath.Dir(path)); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	switch {
	case err == nil && fi.Mode()&os.ModeSymlink != 0:
		return &store.ErrLinkedIndexPath{Path: path}
	case err == nil:
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	// O_EXCL: created here or not at all. Whatever appeared in its place
	// since the Lstat, a link included, is not followed and not replaced.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a fixed name in the index directory
	if errors.Is(err, os.ErrExist) {
		if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return &store.ErrLinkedIndexPath{Path: path}
		}
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	return errors.Join(err, f.Close())
}

// ---------------------------------------------------------------- status

func newStatusCmd(g *Global) *cobra.Command {
	var failIfStale string
	var showMetrics bool
	var last statusReport
	render := func(cmd *cobra.Command, g *Global, st statusReport, hint string) error {
		last = st
		return renderStatus(cmd, g, st, hint)
	}
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Report index state and counts",
		Long: `Reports the index revision, entity counts, compiler proof per language, the background compiler
enrichment (every indexer that ran, was skipped or failed, with its own diagnostics), semantic
search, and how current the index is. This is also what 'graphlume enrich status' shows.

All figures are read from the registry. Nothing is estimated.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if showMetrics {
				return statusMetrics(cmd, g)
			}
			if err := statusRun(cmd, g, render); err != nil {
				return err
			}
			if cmd.Flags().Changed("fail-if-stale") {
				return checkStatusStale(cmd.Context(), g, last, failIfStale)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&failIfStale, "fail-if-stale", "", "exit 1 when the index is behind HEAD, or older than DURATION when one is given")
	cmd.Flags().Lookup("fail-if-stale").NoOptDefVal = "head"
	cmd.Flags().BoolVar(&showMetrics, "metrics", false, "print the call, latency, error and watch metrics that local graphlume processes recorded (the text a shared server serves on /metrics)")
	return cmd
}

// statusMetrics prints the snapshot a local MCP server or watcher keeps next to
// the index. It reads no index, so it works while one is being rebuilt.
func statusMetrics(cmd *cobra.Command, g *Global) error {
	b, ok, err := observe.ReadSnapshot(filepath.Dir(g.DBPath()))
	if err != nil {
		return err
	}
	if !ok {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "No metrics recorded yet. They appear once 'graphlume serve' has answered a call or 'graphlume watch' has applied an update.")
		return err
	}
	_, err = cmd.OutOrStdout().Write(b)
	return err
}

func statusRun(cmd *cobra.Command, g *Global, render func(*cobra.Command, *Global, statusReport, string) error) error {
	{
		ctx := cmd.Context()
		cfg := g.Config()
		dbPath := g.DBPath()

		st := statusReport{
			Project:      cfg.ProjectName,
			IndexPath:    dbPath,
			AccuracyMode: string(cfg.Accuracy),
			MCPProfile:   string(cfg.MCPProfile),
			Capabilities: cfg.Capabilities,
			SetAside:     listSetAside(dbPath),
			Rebuilding:   store.ReadRebuilding(filepath.Dir(dbPath)),
		}

		fi, err := os.Stat(dbPath)
		if os.IsNotExist(err) {
			st.IndexStatus = "absent"
			next := "Run 'graphlume init --index' to create the index."
			if broad := refuseBroadRoot(cfg.RepoRoot); broad != nil {
				next = "Not a project: " + broad.Error()
			}
			return render(cmd, g, st, next)
		} else if err != nil {
			return err
		}
		st.IndexSizeBytes = fi.Size()

		spin := newProgressBar(cmd.ErrOrStderr(), "status", g.Quiet || g.JSON)
		spin.StartSpinCycleTTYOnly([]string{
			"Opening read-only index snapshot...",
			"Aggregating symbol & edge confidence tiers...",
			"Inspecting compiler SCIP coverage...",
			"Scanning working-tree git delta...",
		})
		defer spin.Stop()

		// status is the command someone runs *because* something is wrong,
		// so an out-of-date schema is a thing to report, not a reason to
		// refuse. Open without the version assertion and diagnose below.
		db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()

		if st.SchemaVersion, err = store.SchemaVersion(ctx, db.DB); err != nil {
			return err
		}
		if err := store.CheckVersion(ctx, db.DB); err != nil {
			var newer *store.ErrSchemaNewer
			if errors.As(err, &newer) {
				st.IndexStatus = "newer"
				st.ExpectedSchema = newer.Latest
				st.CountsUnavailable = fmt.Sprintf("schema v%d", newer.Found)
				return render(cmd, g, st, newer.Error()+".")
			}
			var outdated *store.ErrSchemaOutdated
			if errors.As(err, &outdated) {
				st.IndexStatus = "outdated"
				st.ExpectedSchema = outdated.Wanted
				st.CountsUnavailable = fmt.Sprintf("schema v%d", outdated.Found)
				return render(cmd, g, st, fmt.Sprintf(
					"Index schema is v%d but this build expects v%d. Run 'graphlume migrate' to upgrade it in place "+
						"(about a second; 'graphlume index' upgrades it too).",
					outdated.Found, outdated.Wanted))
			}
			return err
		}

		// Every reader refuses an index this machine did not build (no
		// stamp, another machine's key, or one git tracks); status said
		// READY for it, with counts no other command would show.
		if trustGated(ctx, dbPath) {
			if v, why, terr := assessIndex(ctx, db, dbPath); terr == nil && v == trustForeign {
				st.IndexStatus = "untrusted"
				st.CountsUnavailable = "not read: not built on this machine"
				return render(cmd, g, st, (&untrustedIndexError{Path: dbPath, Why: why}).Error()+".")
			}
		}

		if free, err := store.ReadFreeSpace(ctx, db); err == nil {
			st.Storage = &storageStatus{
				AutoVacuum:  free.AutoVacuum,
				FreeBytes:   free.FreeBytes(),
				AutoCompact: cfg.AutoCompact && free.Reclaimable(),
			}
		}

		// An interrupted index can leave schema objects set aside. Say so
		// before anything else: every figure below was read without
		// them. Objects set aside while an index holds the lock are its
		// load in progress, not one that died.
		if !indexLoading(dbPath) {
			deferred, err := registry.New(db).DeferredObjects(ctx)
			if err != nil {
				return err
			}
			for _, o := range deferred {
				st.DeferredSchema = append(st.DeferredSchema, o.Name)
			}
		}

		// Counts come from the committed run only. An in-flight indexing
		// run must never leak partial numbers into status.
		var runID int64
		err = db.QueryRowContext(ctx,
			`SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID)
		switch {
		case err != nil && strings.Contains(err.Error(), "no rows"):
			st.IndexStatus = "empty"
			h := indexhealth.Read(filepath.Dir(dbPath), dbPath, false, indexhealth.Queue{}, time.Now())
			st.Health = &h
			return render(cmd, g, st, "Schema is ready but nothing is indexed yet. Run 'graphlume index'."+deferredHint(st))
		case err != nil:
			return err
		}

		// Started before the counts: these reads are the slowest (the walk
		// 1.3 s on the private corpus; the others each count every symbol or
		// every file of the run) and depend on nothing below. The pool
		// allows 8 read-only connections.
		collectChanged := startChangedSinceIndex(ctx, g, db, runID)
		type coverage struct {
			langs []registry.CheckedLanguage
			err   error
		}
		covCh := make(chan coverage, 1)
		go func() {
			l, err := registry.New(db).CompilerCoverage(ctx, runID, gotypes.Detail)
			covCh <- coverage{l, err}
		}()
		type symbolCounts struct {
			byLang          map[string]int64
			total, headings int64
			err             error
		}
		symCh := make(chan symbolCounts, 1)
		go func() {
			var c symbolCounts
			c.byLang, c.total, c.headings, c.err = countSymbols(ctx, db, runID)
			symCh <- c
		}()
		semCh := make(chan semanticStatus, 1)
		go func() { semCh <- g.semanticStatusFor(ctx, false) }()

		// Count live rows rather than reading index_runs' snapshot columns.
		//
		// Those columns are written once, by CommitRun. Anything that
		// changes the graph afterwards — `graphlume resolve` building the
		// call graph, an incremental update adding or removing symbols —
		// leaves them stale, and status reported "Relationships: 0" while
		// 16 edges sat in the table. A status command that contradicts the
		// database is worse than no status command.
		row := db.QueryRowContext(ctx, `
				SELECT r.status, COALESCE(r.git_revision,''),
				       (SELECT count(*) FROM files   WHERE index_run_id = r.id),
				       (SELECT count(*) FROM edges_v   WHERE index_run_id = r.id),
				       (SELECT count(*) FROM files   WHERE index_run_id = r.id
				                                       AND detected_by = 'extension_ambiguous'),
				       COALESCE(r.finished_unix, 0), r.accuracy_mode,
				       COALESCE(r.recovered_panics, 0)
				FROM index_runs r WHERE r.id = ?`, runID)
		var finished int64
		var persistedPanics int64
		if err := row.Scan(&st.IndexStatus, &st.GitRevision, &st.Files,
			&st.Edges, &st.AmbiguousLanguages, &finished, &st.AccuracyMode, &persistedPanics); err != nil {
			return err
		}
		syms := <-symCh
		if syms.err != nil {
			return syms.err
		}
		st.Symbols, st.Headings = syms.total-syms.headings, syms.headings
		st.RecoveredParserPanics = persistedPanics
		// The per-file breakdown, read live for the same reason the counts
		// above are: an incremental update changes it and nothing rewrites
		// the run row's snapshot.
		summary, err := parseSummaryFor(ctx, db, runID)
		if err != nil {
			return err
		}
		st.Parse = &summary
		// Whether the Go graph is backed by the compiler's front end,
		// read from the edges themselves so that it cannot disagree with
		// them: an incremental update that drops edges changes this.
		goFiles, checked, edges, err := registry.New(db).GoTypesCoverage(ctx, runID, gotypes.Detail)
		if err != nil {
			return err
		}
		if goFiles > 0 {
			st.GoTypes = &goTypesStatus{GoFiles: goFiles, FilesWithProof: checked, ExactEdges: edges}
			graded, err := registry.New(db).GoFilesWithOnlyGradedCode(ctx, runID, gotypes.Detail)
			if err != nil {
				return err
			}
			st.GoTypes.GradedOnlyFiles = graded
			cacheDir, _ := pipeline.CompilerCacheDir(cfg.RepoRoot)
			gtPath := filepath.Join(cacheDir, "gotypes.json")
			if data, err := os.ReadFile(gtPath); err == nil { //nolint:gosec // G304: the index's own sidecar file
				var raw struct {
					StubbedImports    int64    `json:"stubbed_imports"`
					PackagesWithStubs int64    `json:"packages_with_stubs"`
					UncheckedTotal    int64    `json:"unchecked_total"`
					UncheckedFiles    []string `json:"unchecked_files"`
				}
				if err := json.Unmarshal(data, &raw); err == nil {
					st.GoTypes.StubbedImports = raw.StubbedImports
					st.GoTypes.PackagesWithStubs = raw.PackagesWithStubs
					st.GoTypes.UncheckedFiles = raw.UncheckedTotal
					st.GoTypes.FirstUncheckedFiles = firstStrings(raw.UncheckedFiles, 8)
				}
			}
		}
		cov := <-covCh
		langs, err := cov.langs, cov.err
		if err != nil {
			return err
		}
		for _, l := range langs {
			if l.Language != "go" && !documentLanguage[l.Language] {
				st.Compiler = append(st.Compiler, l)
			}
		}
		if st.EdgesAwaitingReproof, err = registry.New(db).ProofPending(ctx, runID); err != nil {
			return err
		}
		langsWithFiles := make([]indexer.LanguageFiles, 0, len(langs))
		for _, l := range langs {
			langsWithFiles = append(langsWithFiles, indexer.LanguageFiles{Language: l.Language, Files: l.Files})
		}
		st.SuggestedIndexers = indexer.Suggest(ctx, nil, cfg, langsWithFiles)

		// The same number the run row and the portal carry: files whose
		// indexing was abandoned. A gate that reads this field and wants
		// zero is asking the right question.
		st.ParseFailures = summary.Abandoned()
		st.PartialParses = summary.SyntaxErrors + summary.Incomplete + summary.LegacyPartial
		st.IndexRun = runID
		st.SkippedSubmodules = skippedSubmodules(cfg)
		st.ScopeBreakdown = buildScopeBreakdown(ctx, db, runID, &st, syms.byLang)
		if finished > 0 {
			st.LastIndexed = time.Unix(finished, 0).Format(time.RFC3339)
		}
		st.LastAutoIndex = autorun.Read(filepath.Dir(g.DBPath()))
		st.SelfHealed = autorun.ReadSelfHeal(filepath.Dir(g.DBPath()))
		st.Backlog = readBacklog(ctx, registry.New(db), runID, filepath.Dir(g.DBPath()),
			filepath.Join(filepath.Dir(g.DBPath()), "audit.jsonl"))
		var queue indexhealth.Queue
		if sel, _, owed, err := registry.New(db).ResolveQueueStats(ctx, runID); err == nil {
			queue = indexhealth.Queue{Files: int64(sel), TypesOwed: owed.GoTypes}
		}
		if n, err := registry.New(db).PendingChangeCount(ctx, runID); err == nil {
			queue.Pending = int64(n)
		}
		h := indexhealth.Read(filepath.Dir(dbPath), dbPath, true, queue, time.Now())
		st.Health = &h
		sem := <-semCh
		st.Semantic = &sem
		if c := collectChanged(); c.ok {
			st.ChangedSinceIndex = len(c.files)
			st.ChangedFiles = c.files[:min(len(c.files), maxStatusChangedListed)]
		} else {
			st.ChangedSinceIndex = -1
		}
		st.Freshness = statusFreshness(st)
		hooks := AllHooksStatus(cfg.RepoRoot)
		st.KeptCurrentByHooks = hooks.PostCommit.Healthy() && hooks.PostMerge.Healthy() && hooks.PostCheckout.Healthy()
		spin.Stop()
		return render(cmd, g, st, strings.TrimPrefix(deferredHint(st), "\n"))
	}
}

// backlogStatus is the update work still owed: what an interrupted or sliced
// pass left, read from the index and the metadata directory. Zero values are
// omitted; a nil backlog owes nothing.
type backlogStatus struct {
	QueuedFiles       int    `json:"queued_files,omitempty"`        // selected, not yet re-resolved
	ChangedUnplanned  int    `json:"changed_unplanned,omitempty"`   // replaced, re-resolution never ran
	OwesGoTypes       bool   `json:"owes_go_types,omitempty"`       // the Go type check is owed
	OwesBinders       bool   `json:"owes_binders,omitempty"`        // run-wide binders are owed
	HintPending       bool   `json:"hint_pending,omitempty"`        // reindex.pending exists
	WriterLeaseHolder int    `json:"writer_lease_holder,omitempty"` // pid of the serve that writes
	AuditDropped      uint64 `json:"audit_dropped,omitempty"`       // audit lines dropped on lock timeout
}

func (b *backlogStatus) empty() bool { return b == nil || *b == (backlogStatus{}) }

// readBacklog fills backlogStatus; any part that cannot be read is left zero.
func readBacklog(ctx context.Context, reg *registry.Registry, runID int64, metaDir, auditPath string) *backlogStatus {
	b := &backlogStatus{}
	if sel, ch, owed, err := reg.ResolveQueueStats(ctx, runID); err == nil {
		b.QueuedFiles, b.ChangedUnplanned = sel, ch
		b.OwesGoTypes, b.OwesBinders = owed.GoTypes, owed.Binders || owed.GoMounts || owed.RouteMounts != 0
	}
	if _, err := os.Stat(filepath.Join(metaDir, "reindex.pending")); err == nil {
		b.HintPending = true
	}
	if pid, ok := lease.Holder(metaDir); ok {
		b.WriterLeaseHolder = pid
	}
	if auditPath != "" {
		if n, err := auditfile.ReadDropped(auditPath); err == nil {
			b.AuditDropped = n
		}
	}
	if b.empty() {
		return nil
	}
	return b
}

// indexLoading reports whether a writer holds the index lock, in which case
// schema objects set aside are its load in progress rather than the remains of
// one that died (see registry.DeferBulkObjects and DeferTriggers).
func indexLoading(dbPath string) bool {
	return probeLock(filepath.Join(filepath.Dir(dbPath), "reindex.lock")).Held
}

// deferredHint explains a status report's DeferredSchema, or returns "".
func deferredHint(st statusReport) string {
	if len(st.DeferredSchema) == 0 {
		return ""
	}
	return fmt.Sprintf("\nA previous index was interrupted while loading and %d schema objects (%s) were not put back. "+
		"Answers can be slow until they are. Run 'graphlume index' to restore them.",
		len(st.DeferredSchema), strings.Join(st.DeferredSchema, ", "))
}

type statusReport struct {
	// Enrichment is the background compiler enrichment's state, when one
	// has run.
	Enrichment *enrich.State `json:"enrichment,omitempty"`
	// ChangedSinceIndex counts files that differ from the last index; -1 when
	// it could not be measured.
	ChangedSinceIndex int `json:"changed_since_index"`
	// ChangedFiles names the first maxStatusChangedListed of them, sorted.
	ChangedFiles []string `json:"changed_files,omitempty"`
	// Freshness is what an MCP answer from this index would say: current
	// (the files on disk match it, uncommitted edits included), stale (files
	// on disk differ: ChangedSinceIndex, ChangedFiles) or unknown (the
	// comparison did not finish). Absent when there is no committed index.
	Freshness string `json:"freshness,omitempty"`
	// KeptCurrentByHooks reports whether the managed git hooks re-index on
	// commit, merge and checkout.
	KeptCurrentByHooks bool `json:"kept_current_by_hooks"`

	// SetAside lists the copies of the index init or the trust check moved
	// aside that the janitor has not deleted yet, newest first.
	SetAside []setAsideCopy `json:"set_aside,omitempty"`

	Project       string `json:"project"`
	IndexPath     string `json:"index_path"`
	IndexStatus   string `json:"index_status"`
	SchemaVersion int    `json:"index_schema_version"`
	// ExpectedSchema is set only when the index is behind this build, so that
	// a JSON consumer can tell "v4, current" from "v4, needs upgrade to v5".
	ExpectedSchema int `json:"expected_schema,omitempty"`
	// CountsUnavailable is set when the index's schema is not this build's,
	// so its rows were not counted ("schema v5"). Files and Symbols are then
	// 0 because they were not read, not because the index is empty.
	CountsUnavailable string `json:"counts_unavailable,omitempty"`
	IndexRun          int64  `json:"index_run,omitempty"`
	GitRevision       string `json:"git_revision,omitempty"`
	Files             int64  `json:"files"`
	Symbols           int64  `json:"symbols"`
	Headings          int64  `json:"headings,omitempty"`
	Edges             int64  `json:"relationships"`
	ParseFailures     int64  `json:"parse_failures"`
	// ParseFailures (above) is files whose indexing was abandoned: the parse
	// failed, or was stopped before the end of the file. It is what makes an
	// index DEGRADED.
	//
	// PartialParses is files with parse_status partial: read with syntax
	// errors, or stopped before the end. The second kind is in both counts;
	// Parse breaks the figures down.
	PartialParses int64 `json:"partial_parses"`
	// Parse is what happened to every file in the index: clean, syntax
	// errors, incomplete, failed, text only, too large (with the largest
	// named), and skipped for other reasons. Nil when nothing is indexed.
	Parse *registry.ParseSummary `json:"parse,omitempty"`
	// AmbiguousLanguages is files whose language is a guess: the extension is
	// shared by several languages and nothing in the content settled which.
	// Such a file is parsed with the extension's default grammar, so when it
	// yields no symbols the likeliest cause is the wrong grammar, and the fix
	// is an index.language_overrides entry rather than a bug report.
	AmbiguousLanguages int64 `json:"ambiguous_languages"`
	// RecoveredParserPanics counts parser extractor panics that were recovered safely.
	RecoveredParserPanics int64 `json:"recovered_parser_panics,omitempty"`
	// DeferredSchema names indexes and triggers a first index set aside for
	// its bulk load and never put back, because the run was interrupted. While
	// any are listed, queries may run slowly or report stale coverage figures;
	// 'graphlume index' restores them.
	DeferredSchema []string `json:"deferred_schema,omitempty"`
	LastIndexed    string   `json:"last_indexed,omitempty"`
	// LastAutoIndex is the last background pass a git hook started, and how
	// it ended. A hook's run has no terminal, so a failure is reported here or
	// nowhere. Absent when no automatic pass has run.
	LastAutoIndex *autorun.Run `json:"last_auto_index,omitempty"`
	// Rebuilding is set while a damaged index that was set aside is being
	// built again; answers open with UNRELIABLE until it is done.
	Rebuilding *store.Rebuilding `json:"rebuilding,omitempty"`
	// SelfHealed is the last time a background writer found the index
	// damaged, set it aside and built a new one. Absent when that never
	// happened.
	SelfHealed *autorun.SelfHeal `json:"self_healed,omitempty"`
	// Backlog is the update work an interrupted or sliced pass left. Absent
	// when nothing is owed.
	Backlog *backlogStatus `json:"backlog,omitempty"`
	// Health is whether the index is ready, catching up, being built or
	// stuck, and how much work is left.
	Health         *indexhealth.Health `json:"health,omitempty"`
	IndexSizeBytes int64               `json:"index_size_bytes"`
	// Storage is the index file's free space and how it is reclaimed.
	Storage      *storageStatus `json:"storage,omitempty"`
	AccuracyMode string         `json:"accuracy_mode"`
	// GoTypes says whether the Go graph has been type-checked. Nil when the
	// index holds no Go.
	GoTypes *goTypesStatus `json:"go_types,omitempty"`
	// Compiler says, per language that has definitions, how many files a
	// compiler read: Go through the built-in type check, the others through
	// the compiler indexer `resolve` ran. Absent languages are heuristic only.
	Compiler []registry.CheckedLanguage `json:"compiler_checked,omitempty"`
	// EdgesAwaitingReproof counts compiler-proven edges lowered to high
	// because code they join changed after the compiler ran (an edit no
	// compiler has checked yet, or a Go package that does not parse). Each
	// says why in its detail; `graphlume resolve` proves them again.
	EdgesAwaitingReproof int64 `json:"edges_awaiting_reproof"`
	// SuggestedIndexers are compiler indexers that are not installed for a
	// language with many files here, each with the command to get it. Status
	// installs nothing.
	SuggestedIndexers []indexer.Suggestion `json:"suggested_indexers,omitempty"`
	MCPProfile        string               `json:"mcp_profile"`
	Capabilities      []string             `json:"capabilities"`
	// Semantic is the opt-in by-meaning search: whether it is on and how
	// current its vectors are. `graphlume semantic status` has the detail.
	Semantic *semanticStatus `json:"semantic,omitempty"`
	// ScopeBreakdown categorizes files, symbols, and resolution scope by architectural role (code, UI, DB, config, docs).
	ScopeBreakdown []ScopeTypeAnalysis `json:"scope_breakdown,omitempty"`
	// SkippedSubmodules are the submodules checked out here whose code is not
	// in the index, because index.submodules is off.
	SkippedSubmodules []string `json:"skipped_submodules,omitempty"`
}

// ScopeTypeAnalysis breaks down files, symbols, and resolution provenance by architectural role.
type ScopeTypeAnalysis struct {
	Type            string  `json:"type"`
	Files           int64   `json:"files"`
	FilesPercentage float64 `json:"files_percentage"`
	Symbols         int64   `json:"symbols"`
	ResolutionScope string  `json:"resolution_scope"`
}

// storageStatus is the free space inside the index file.
type storageStatus struct {
	// AutoVacuum is the database's mode: incremental for an index this build
	// created, none for one made without it.
	AutoVacuum string `json:"auto_vacuum"`
	FreeBytes  int64  `json:"free_bytes"`
	// AutoCompact is whether writes give free space back by themselves:
	// auto_vacuum is incremental and index.auto_compact is not false.
	AutoCompact bool `json:"auto_compact"`
}

// freeSpaceLine is the status row for s: the free space and who reclaims it.
func freeSpaceLine(s storageStatus) string {
	switch {
	case s.AutoCompact:
		return humanBytes(s.FreeBytes) + " (reclaimed automatically)"
	case s.AutoVacuum == "incremental":
		return humanBytes(s.FreeBytes) + " (index.auto_compact is false; 'graphlume index compact' reclaims it)"
	default:
		return humanBytes(s.FreeBytes) + " (this index was made without auto_vacuum; 'graphlume index compact' reclaims it)"
	}
}

// goTypesStatus is the built-in Go type check's footprint in an index.
type goTypesStatus struct {
	GoFiles           int64 `json:"go_files"`
	FilesWithProof    int64 `json:"files_with_proven_edges"`
	GradedOnlyFiles   int64 `json:"files_with_only_graded_code_edges"`
	ExactEdges        int64 `json:"exact_edges"`
	StubbedImports    int64 `json:"stubbed_imports,omitempty"`
	PackagesWithStubs int64 `json:"packages_with_stubbed_imports,omitempty"`
	// UncheckedFiles counts Go files no checked build configuration (the
	// host's and index.go_goos / index.go_build_tags) accepts: their edges
	// are heuristic. FirstUncheckedFiles names some of them.
	UncheckedFiles      int64    `json:"unchecked_files,omitempty"`
	FirstUncheckedFiles []string `json:"first_unchecked_files,omitempty"`
}

func renderStatus(cmd *cobra.Command, g *Global, st statusReport, hint string) error {
	if es, ok := enrich.Load(filepath.Dir(g.DBPath())); ok {
		st.Enrichment = &es
	}
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), st)
	}
	announceEnrichment(g, cmd.OutOrStdout())
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(w, "Project:\t%s\n", st.Project)
	indexState := stateValue(cmd.OutOrStdout(), strings.ToUpper(st.IndexStatus))
	if strings.EqualFold(st.IndexStatus, "degraded") && st.Parse != nil && onlyDataAbandoned(*st.Parse) {
		indexState += fmt.Sprintf(" (codebase is intact; %d data/migration %s not fully read)",
			st.Parse.Abandoned(), plural(int(st.Parse.Abandoned()), "file was", "files were"))
	}
	_, _ = fmt.Fprintf(w, "Index:\t%s\n", indexState)
	if r := st.Rebuilding; r != nil {
		_, _ = fmt.Fprintf(w, "Rebuilding:\tUNRELIABLE: %s; the damaged index was set aside as %s at %s (%s)\n",
			store.RebuildingLead, r.Backup, r.At, r.Detail)
	}
	if st.SchemaVersion > 0 {
		_, _ = fmt.Fprintf(w, "Schema:\tv%d\n", st.SchemaVersion)
	}
	if st.GitRevision != "" {
		_, _ = fmt.Fprintf(w, "Revision:\t%s\n", st.GitRevision)
	}
	if st.CountsUnavailable != "" {
		_, _ = fmt.Fprintf(w, "Counts:\tunavailable (%s)\n", st.CountsUnavailable)
	}
	if st.CountsUnavailable == "" && st.IndexStatus != "absent" && st.IndexStatus != "empty" {
		_, _ = fmt.Fprintf(w, "Files:\t%d\n", st.Files)
		_, _ = fmt.Fprintf(w, "Symbols:\t%d\n", st.Symbols)
		if st.Headings > 0 {
			_, _ = fmt.Fprintf(w, "Headings:\t%d (Markdown section titles, not counted as symbols)\n", st.Headings)
		}
		var totalExactEdges int64
		if gt := st.GoTypes; gt != nil {
			totalExactEdges += gt.ExactEdges
		}
		for _, l := range st.Compiler {
			totalExactEdges += l.ExactEdges
		}
		if st.Edges > 0 && totalExactEdges > 0 {
			exactPct := float64(totalExactEdges) / float64(st.Edges) * 100.0
			_, _ = fmt.Fprintf(w, "Relationships:\t%d (exact compiler-proven: %d [bit-exact %.1f%%], heuristic: %d [%.1f%%])\n",
				st.Edges, totalExactEdges, exactPct, st.Edges-totalExactEdges, 100.0-exactPct)
		} else {
			_, _ = fmt.Fprintf(w, "Relationships:\t%d\n", st.Edges)
		}
		if len(st.ScopeBreakdown) > 0 {
			_, _ = fmt.Fprintln(w, "Scope Analysis:\t")
			_, _ = fmt.Fprintf(w, "  TYPE\tFILES\t%% REPO\tSYMBOLS\tRESOLUTION SCOPE & PROVENANCE\n")
			for _, sb := range st.ScopeBreakdown {
				_, _ = fmt.Fprintf(w, "  %s\t%d\t%.1f%%\t%d\t%s\n",
					sb.Type, sb.Files, sb.FilesPercentage, sb.Symbols, sb.ResolutionScope)
			}
		}
		if st.Parse != nil {
			for _, l := range parseSummaryLines(*st.Parse) {
				_, _ = fmt.Fprintf(w, "%s:\t%s\n", l.Label, l.Value)
				for _, d := range l.Detail {
					_, _ = fmt.Fprintf(w, "\t  %s\n", d)
				}
			}
		}
		if g := st.GoTypes; g != nil {
			stubWarning := ""
			if g.StubbedImports > 0 {
				stubWarning = fmt.Sprintf(" (%d stubbed import(s) in %d package(s))", g.StubbedImports, g.PackagesWithStubs)
			}
			if g.ExactEdges > 0 {
				_, _ = fmt.Fprintf(w, "Go graph:\ttype-checked (go/types): %d exact edge(s) across %d of %d Go file(s)%s\n",
					g.ExactEdges, g.FilesWithProof, g.GoFiles, stubWarning)
			} else {
				_, _ = fmt.Fprintf(w, "Go graph:\theuristic only (%d Go file(s), no type check on record)%s: run 'graphlume resolve'\n", g.GoFiles, stubWarning)
			}
		}
		enrichState, _ := enrich.Load(filepath.Dir(g.DBPath()))
		for _, l := range st.Compiler {
			if l.Checked > 0 {
				_, _ = fmt.Fprintf(w, "%s graph:\tcompiler-checked (%s): %d exact edge(s) across %d of %d file(s)\n",
					verdictLanguage(l.Language), l.Tool, l.ExactEdges, l.Checked, l.Files)
			} else if f, ok := failedIndexerFor(enrichState, l.Language); ok {
				// The indexer is installed and ran, and failed: "install it"
				// would send the reader after the wrong problem.
				line := fmt.Sprintf("heuristic only (%d file(s)): %s failed on %s", l.Files, f.Indexer, f.Project)
				if f.Code != "" {
					line += " [" + f.Code + "]"
				}
				_, _ = fmt.Fprintf(w, "%s graph:\t%s; the enrichment section below says why\n",
					verdictLanguage(l.Language), warnValue(cmd.OutOrStdout(), line))
			} else {
				_, _ = fmt.Fprintf(w, "%s graph:\theuristic only (%d file(s), no compiler index on record)%s\n",
					verdictLanguage(l.Language), l.Files, compilerHint(l.Language))
			}
		}
		if n := st.EdgesAwaitingReproof; n > 0 {
			_, _ = fmt.Fprintf(w, "Awaiting re-proof:\t%s\n", warnValue(cmd.OutOrStdout(), fmt.Sprintf(
				"%d compiler-proven edge(s) lowered to high: code they join changed after the compiler ran; run 'graphlume resolve'", n)))
		}
		if !g.Quiet {
			for _, s := range st.SuggestedIndexers {
				_, _ = fmt.Fprintf(w, "Suggested:\t%s: %d files with definitions, no %s installed. It would add %s. To get it: %s\n",
					s.Language, s.Files, s.Indexer, s.Adds, s.Command)
			}
		}
		if st.AmbiguousLanguages > 0 {
			_, _ = fmt.Fprintf(w, "Ambiguous languages:\t%d  (language guessed from the extension; see index.language_overrides)\n",
				st.AmbiguousLanguages)
		}
		if st.LastIndexed != "" {
			_, _ = fmt.Fprintf(w, "Last indexed:\t%s\n", st.LastIndexed)
		}
		if es, ok := enrich.Load(filepath.Dir(g.DBPath())); ok {
			if line := enrichSummary(es, ok); line != "" {
				if strings.Contains(line, "failed") || strings.HasPrefix(line, "interrupted") || strings.HasPrefix(line, "stopped") {
					line = warnValue(cmd.OutOrStdout(), line)
				}
				_, _ = fmt.Fprintf(w, "Compiler enrichment:\t%s\n", line)
				// One row per indexer under the value column, each with the
				// indexer's own words when it failed or was skipped: this is
				// the whole of what `graphlume enrich status` used to show.
				writeEnrichSteps(w, es, "\t  ", -1, colorSupported(cmd.OutOrStdout()))
				if es.Changed > 0 {
					_, _ = fmt.Fprintf(w, "\t  %d file(s) changed while the indexers ran; their projects ran again.\n", es.Changed)
				}
				if enrichNeedsSetup(es) {
					_, _ = fmt.Fprintf(w, "\t  Fix:\tgraphlume indexers install   (asks before it downloads anything, Node.js included)\n")
				}
			}
		}
		if st.Semantic != nil {
			_, _ = fmt.Fprintf(w, "Semantic search:\t%s\n", st.Semantic.line())
		}
		if h := st.Health; h != nil {
			line := h.State
			if h.State != indexhealth.StateReady && h.Why != "" {
				line += " (" + h.Why + ")"
			}
			if h.State == indexhealth.StateReady && strings.EqualFold(st.IndexStatus, "degraded") {
				// Nothing is owed, and files are still missing from it: "ready"
				// under "Index: DEGRADED" said both.
				line = fmt.Sprintf("degraded (up to date, but %d %s not fully read; see the parse rows)",
					st.ParseFailures, plural(int(st.ParseFailures), "file was", "files were"))
			}
			// "Health", not a second "Index" line: the run's status is
			// already printed under Index, and two lines of one label read
			// as a contradiction when they differ.
			_, _ = fmt.Fprintf(w, "Health:\t%s\n", line)
		}
		if b := st.Backlog; b != nil && (b.QueuedFiles > 0 || b.ChangedUnplanned > 0) {
			n := b.QueuedFiles + b.ChangedUnplanned
			_, _ = fmt.Fprintf(w, "Update:\t%d %s still to re-resolve; the next update continues\n", n, plural(n, "file", "files"))
		}
		if a := st.LastAutoIndex; a != nil {
			took := (time.Duration(a.DurationMS) * time.Millisecond).Round(100 * time.Millisecond)
			if a.OK {
				_, _ = fmt.Fprintf(w, "Last auto-index:\t%s, ok in %s\n", a.At, took)
			} else if a.Partial {
				_, _ = fmt.Fprintf(w, "Last auto-index:\t%s, partial in %s (%d file(s) left; the next pass continues)\n", a.At, took, a.Remaining)
			} else {
				_, _ = fmt.Fprintf(w, "Last auto-index:\t%s, FAILED: %s (the index may be behind; see .graphlume/logs/auto-index.log, then run 'graphlume index')\n", a.At, a.Error)
			}
		}
		if h := st.SelfHealed; h != nil {
			_, _ = fmt.Fprintf(w, "Self-heal:\t%s, %s\n", h.At, h.Detail)
		}
	}
	if st.IndexStatus == "ready" || st.IndexStatus == "degraded" {
		if st.Freshness != "" {
			_, _ = fmt.Fprintf(w, "Freshness:\t%s\n", st.Freshness)
		}
		switch {
		case st.ChangedSinceIndex > 0:
			_, _ = fmt.Fprintf(w, "Changed since:\t%d %s changed since the last index (%s); run 'graphlume index' to update it\n",
				st.ChangedSinceIndex, plural(st.ChangedSinceIndex, "file has", "files have"), statusChangedList(st))
		case st.ChangedSinceIndex == 0:
			_, _ = fmt.Fprintf(w, "Changed since:\tnothing; the index matches the files on disk\n")
		case st.ChangedSinceIndex < 0:
			_, _ = fmt.Fprintf(w, "Changed since:\tnot measured (the comparison with the files on disk did not finish in time); 'graphlume diff' lists the changes\n")
		}
		if st.KeptCurrentByHooks {
			_, _ = fmt.Fprintf(w, "Kept current:\tby git hooks after every commit, merge and checkout\n")
		} else {
			_, _ = fmt.Fprintf(w, "Kept current:\tby agents, which re-index edited files before answering; for the CLI and portal run 'graphlume hooks install' or 'graphlume watch'\n")
		}
	}
	if len(st.SkippedSubmodules) > 0 {
		_, _ = fmt.Fprintf(w, "Submodules:\t%s\n", termSafe(submodulesLine(st.SkippedSubmodules)))
	}
	if st.IndexSizeBytes > 0 {
		_, _ = fmt.Fprintf(w, "Index size:\t%s\n", humanBytes(st.IndexSizeBytes))
	}
	if len(st.SetAside) > 0 {
		_, _ = fmt.Fprintf(w, "Set aside:\t%s; deleted %d days after it was set aside\n", setAsideLine(st.SetAside), int(setAsideKeep.Hours()/24))
	}
	if s := st.Storage; s != nil {
		_, _ = fmt.Fprintf(w, "Free space:\t%s\n", freeSpaceLine(*s))
		_, _ = fmt.Fprintf(w, "Auto-vacuum:\t%s\n", s.AutoVacuum)
	}
	_, _ = fmt.Fprintf(w, "Accuracy mode:\t%s\n", st.AccuracyMode)
	_, _ = fmt.Fprintf(w, "MCP profile:\t%s\n", st.MCPProfile)
	if len(st.Capabilities) > 0 {
		_, _ = fmt.Fprintf(w, "Capabilities:\t%s\n", strings.Join(st.Capabilities, ", "))
	}
	if st.RecoveredParserPanics > 0 {
		_, _ = fmt.Fprintf(w, "Parser panics:\t%d (safely contained; partial coverage)\n", st.RecoveredParserPanics)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	es, _ := enrich.Load(filepath.Dir(g.DBPath()))
	if v := qualityVerdictWith(st, es); v != "" {
		writeQualityVerdict(cmd.OutOrStdout(), v)
	}
	if hint != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "\n%s\n", hint)
	}
	return nil
}

// verdictLanguage is a language's name as a reader writes it: C++, not Cpp.
func verdictLanguage(lang string) string {
	if d := capability.DisplayLanguage(lang); d != lang {
		return d
	}
	return titleCase(lang)
}

// isDataOrMigrationFile reports whether a file holds data or SQL rather than
// source, by its extension. A folder says nothing: db/ and fixtures/ hold Go and
// Python too, and those were called data when they failed to parse.
func isDataOrMigrationFile(p string) bool {
	switch strings.ToLower(path.Ext(filepath.ToSlash(p))) {
	case ".sql", ".csv", ".tsv", ".dump", ".bak":
		return true
	}
	return false
}

// onlyDataAbandoned reports whether every file the parse gave up on is data. The
// summary lists only the first of them, so it is said only when all are listed.
func onlyDataAbandoned(s registry.ParseSummary) bool {
	listed := slices.Concat(s.FailedFiles, s.IncompleteFiles)
	return len(listed) > 0 && int64(len(listed)) == s.Abandoned() &&
		!slices.ContainsFunc(listed, func(f registry.FileNote) bool { return !isDataOrMigrationFile(f.Path) })
}

// codeLanguages are the language names the index gives source code: each is
// counted under Code in status's scope breakdown. A source language missing
// here fell through to "Config & Infra", so a C# library was reported as
// configuration (the index names C# c_sharp, not csharp).
var codeLanguages = map[string]bool{}

func init() {
	for _, l := range strings.Fields(`go python typescript tsx javascript java kotlin c cpp csharp c_sharp
		rust ruby php swift scala dart zig elixir erlang haskell ocaml clojure julia lua luau perl r
		objc fsharp groovy apex hack crystal d fortran pascal ada cobol gleam elm purescript rescript
		racket scheme commonlisp elisp fennel janet nim odin hare v mojo solidity move cairo circom
		gdscript haxe matlab prolog raku tcl powershell squirrel teal vb vala cuda glsl hlsl wgsl
		verilog vhdl agda arduino brightscript forth wolfram coq smalltalk
		nushell fish awk asm llvm wat uxntal firrtl tablegen rego ql tlaplus
		smithy proto thrift capnp fidl facility`) {
		codeLanguages[l] = true
	}
}

// scopeCategory files a language under one of status's scope buckets.
func scopeCategory(lang string) string {
	l := strings.ToLower(lang)
	if codeLanguages[l] {
		return "Code"
	}
	switch l {
	case "vue", "svelte", "html", "css", "scss", "less", "astro", "jinja", "jinja2", "twig", "erb",
		"embedded_template", "eex", "heex", "pug", "blade", "liquid", "templ", "angular":
		return "UI / Templates"
	case "sql", "csv", "tsv", "dump", "prisma", "graphql":
		return "DB & Migrations"
	case "markdown", "text", "asciidoc", "rst", "latex", "tex", "org", "vimdoc", "djot", "norg", "typst", "bibtex", "todotxt":
		return "Docs & Text"
	case "":
		return "Other / Binary"
	}
	return "Config & Infra"
}

// countSymbols counts a run's symbols (file rows excepted) by the language of
// their file, in all, and those that are headings of a document: every symbol
// figure status prints, from one read of them.
func countSymbols(ctx context.Context, db *store.DB, runID int64) (byLang map[string]int64, total, headings int64, err error) {
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(f.language, ''), count(*), sum(s.kind = 'heading')
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind <> 'file'
		 GROUP BY f.language`, runID)
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = rows.Close() }()
	byLang = map[string]int64{}
	for rows.Next() {
		var lang string
		var n, h int64
		if err := rows.Scan(&lang, &n, &h); err != nil {
			return nil, 0, 0, err
		}
		byLang[lang] += n
		total += n
		headings += h
	}
	return byLang, total, headings, rows.Err()
}

func buildScopeBreakdown(ctx context.Context, db *store.DB, runID int64, st *statusReport, langSymbols map[string]int64) []ScopeTypeAnalysis {
	if st.Files == 0 {
		return nil
	}

	langFiles := make(map[string]int64)
	unparsed := make(map[string]int64) // files of a language with no clean parse
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(language, ''), count(*), sum(parse_status NOT IN ('ok', ''))
		FROM files
		WHERE index_run_id = ?
		GROUP BY language`, runID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var lang string
			var count, partly int64
			if err := rows.Scan(&lang, &count, &partly); err == nil {
				langFiles[lang], unparsed[lang] = count, partly
			}
		}
	}

	type bucket struct {
		name     string
		files    int64
		unparsed int64
		symbols  int64
	}

	buckets := map[string]*bucket{
		"Code":            {name: "Code"},
		"UI / Templates":  {name: "UI / Templates"},
		"DB & Migrations": {name: "DB & Migrations"},
		"Config & Infra":  {name: "Config & Infra"},
		"Docs & Text":     {name: "Docs & Text"},
	}

	classify := scopeCategory

	for lang, cnt := range langFiles {
		cat := classify(lang)
		if b, ok := buckets[cat]; ok {
			b.files += cnt
			b.unparsed += unparsed[lang]
		}
	}
	for lang, cnt := range langSymbols {
		cat := classify(lang)
		if b, ok := buckets[cat]; ok {
			b.symbols += cnt
		}
	}

	order := []string{"Code", "UI / Templates", "DB & Migrations", "Config & Infra", "Docs & Text"}
	var out []ScopeTypeAnalysis

	for _, name := range order {
		b := buckets[name]
		if b.files == 0 && b.symbols == 0 {
			continue
		}
		pct := float64(b.files) / float64(st.Files) * 100.0
		var scopeDesc string
		switch name {
		case "Code":
			var totalExact int64
			if st.GoTypes != nil {
				totalExact += st.GoTypes.ExactEdges
			}
			for _, l := range st.Compiler {
				totalExact += l.ExactEdges
			}
			if totalExact > 0 && st.Edges > 0 {
				exactPct := float64(totalExact) / float64(st.Edges) * 100.0
				scopeDesc = fmt.Sprintf("%.1f%% compiler-proven across repo (%d exact edges), remainder AST heuristics", exactPct, totalExact)
			} else {
				scopeDesc = "AST heuristics (run 'graphlume resolve' for compiler proof)"
			}
		case "UI / Templates":
			scopeDesc = "Component hierarchy, templates & UI bindings (Tree-sitter AST)"
		case "DB & Migrations":
			// This bucket's own files: the repository's count blamed the SQL
			// for a YAML file.
			if b.unparsed > 0 {
				scopeDesc = fmt.Sprintf("Schema tables & SQL ops (%d of %d not fully parsed)", b.unparsed, b.files)
			} else {
				scopeDesc = "Schema tables, column mappings & SQL ops (every file parsed)"
			}
		case "Config & Infra":
			scopeDesc = "Declarative service topology, Docker, env keys & manifests"
		case "Docs & Text":
			scopeDesc = "Full-text search (FTS5) & symbol mention index"
		}

		out = append(out, ScopeTypeAnalysis{
			Type:            name,
			Files:           b.files,
			FilesPercentage: pct,
			Symbols:         b.symbols,
			ResolutionScope: scopeDesc,
		})
	}

	return out
}

// verdictMinFiles is how many files with definitions a language needs before
// the verdict names it as parsed only. A handful of scripts in a repository of
// another language is not what decides how far its answers can be trusted.
const verdictMinFiles = 20

// qualityVerdict is the one line that says how far this index's answers can
// be trusted, for a reader who will not read the rows above it: how much a
// compiler proved, which sizeable languages nothing proved, and the command
// that says how to raise it. Empty when the index holds no relationship.
// writeQualityVerdict prints the verdict after a blank line. At a terminal
// it takes the report layout: a marked heading (⚠ when nothing is proven),
// the languages as tree rows and the command as a ↳ hint; elsewhere the
// plain lines scripts read.
func writeQualityVerdict(w io.Writer, v string) {
	_, _ = fmt.Fprintln(w)
	if !colorSupported(w) {
		_, _ = fmt.Fprintln(w, v)
		return
	}
	lines := strings.Split(v, "\n")
	head := strings.TrimPrefix(lines[0], "Quality: ")
	mark := ansiCyan + "ℹ" + ansiReset
	if strings.HasPrefix(head, "no relationship") {
		mark = ansiYellow + "⚠" + ansiReset
	}
	_, _ = fmt.Fprintf(w, "%s %sQuality:%s %s\n", mark, ansiBold, ansiReset, head)
	var rows []string
	raise := ""
	for _, l := range lines[1:] {
		if strings.HasPrefix(l, "Raise it:") {
			raise = l
			continue
		}
		rows = append(rows, l)
	}
	for i, l := range rows {
		label, rest, ok := strings.Cut(l, ": ")
		if ok {
			l = ansiDim + label + ":" + ansiReset + " " + rest
		}
		_, _ = fmt.Fprintf(w, "  %s%s%s%s\n", ansiGray, treeConnector(i, len(rows)), ansiReset, l)
	}
	if raise != "" {
		// The command is the one the verdict names, in its quotes.
		cmd := "graphlume indexers list"
		if _, rest, ok := strings.Cut(raise, "'"); ok {
			if c, _, ok := strings.Cut(rest, "'"); ok {
				cmd = c
			}
		}
		nextStepLine(w, "Raise it:", cmd)
	}
}

func qualityVerdict(st statusReport) string { return qualityVerdictWith(st, enrich.State{}) }

// qualityVerdictWith is qualityVerdict knowing the last enrichment: when a
// parsed-only language's indexer ran and failed, the way to raise it is to
// read why, not to install what is already installed.
func qualityVerdictWith(st statusReport, es enrich.State) string {
	if st.Edges == 0 {
		return ""
	}
	var exact int64
	var parsedOnly []registry.CheckedLanguage
	var partialLanguages []string
	if g := st.GoTypes; g != nil {
		exact += g.ExactEdges
		if g.ExactEdges == 0 && g.GoFiles >= verdictMinFiles {
			parsedOnly = append(parsedOnly, registry.CheckedLanguage{Language: "go", Files: g.GoFiles})
		} else if g.ExactEdges > 0 && g.GradedOnlyFiles > 0 {
			partialLanguages = append(partialLanguages, fmt.Sprintf("Go (%d files unproven)", g.GradedOnlyFiles))
		}
	}
	for _, l := range st.Compiler {
		exact += l.ExactEdges
		if l.Checked == 0 && l.Files >= verdictMinFiles && hasCompilerIndexer(l.Language) {
			parsedOnly = append(parsedOnly, l)
		} else if l.Checked > 0 && l.Files > l.Checked {
			partialLanguages = append(partialLanguages, fmt.Sprintf("%s (%d of %d files unproven)", verdictLanguage(l.Language), l.Files-l.Checked, l.Files))
		}
	}
	sort.SliceStable(parsedOnly, func(i, j int) bool { return parsedOnly[i].Files > parsedOnly[j].Files })

	var b strings.Builder
	if exact == 0 {
		b.WriteString("Quality: no relationship is compiler-proven; every answer is graded (very likely, uncertain or a guess), not proven.")
	} else {
		fmt.Fprintf(&b, "Quality: %.0f%% of relationships are compiler-proven; the rest are graded by how sure they are.",
			100*float64(exact)/float64(st.Edges))
	}
	if len(parsedOnly) > 0 {
		names := make([]string, 0, 3)
		for _, l := range parsedOnly[:min(3, len(parsedOnly))] {
			names = append(names, fmt.Sprintf("%s (%d files)", verdictLanguage(l.Language), l.Files))
		}
		more := ""
		if len(parsedOnly) > 3 {
			more = fmt.Sprintf(" and %d more", len(parsedOnly)-3)
		}
		fmt.Fprintf(&b, "\nParsed only, no compiler proof: %s%s.", strings.Join(names, ", "), more)
	}
	if len(partialLanguages) > 0 {
		fmt.Fprintf(&b, "\nPartial compiler coverage (indexer timed out or not resolved): %s.", strings.Join(partialLanguages, ", "))
	}
	var failed []string
	for _, l := range parsedOnly {
		if f, ok := failedIndexerFor(es, l.Language); ok && !slices.Contains(failed, f.Indexer) {
			failed = append(failed, f.Indexer)
		}
	}
	switch {
	case len(failed) > 0:
		fmt.Fprintf(&b, "\nRaise it: 'graphlume enrich status' shows why %s failed.", joinAnd(failed))
	case exact == 0 || len(parsedOnly) > 0 || len(partialLanguages) > 0:
		b.WriteString("\nRaise it: 'graphlume indexers list' shows what each language needs.")
	}
	return b.String()
}

// documentLanguage are languages whose "definitions" are headings and keys, so
// that a line about whether a compiler checked them would only be noise.
var documentLanguage = map[string]bool{
	"markdown": true, "json": true, "yaml": true, "toml": true, "html": true, "css": true,
	"ini": true, "xml": true, "text": true, "editorconfig": true, "dockerfile": true,
	"hcl": true, "terraform": true, "sql": true, "bash": true, "shell": true,
}

// compilerHint says what would put a compiler behind a language, when
// something could.
// failedIndexerFor is the last enrichment's failed run of lang's compiler
// indexer, if there was one.
func failedIndexerFor(s enrich.State, lang string) (enrich.Step, bool) {
	name := ""
	if pin, ok := indexer.PinFor(indexer.Language(lang)); ok {
		name = string(pin.Indexer)
	} else if lang == "kotlin" {
		// scip-java compiles a Gradle build's Kotlin too.
		name = string(indexer.SCIPJava)
	}
	if name == "" {
		return enrich.Step{}, false
	}
	for _, st := range s.Failed() {
		if st.Indexer == name {
			return st, true
		}
	}
	return enrich.Step{}, false
}

func compilerHint(lang string) string {
	if hasCompilerIndexer(lang) {
		return ": run 'graphlume resolve' with the language's indexer installed (see 'graphlume indexers list')"
	}
	return ": no compiler indexer is wired for it"
}

// hasCompilerIndexer is whether a compiler indexer exists for lang at all, so
// that its absence is something the user can fix. A stylesheet or a config
// format has none, and naming it as "no compiler proof" would send the reader
// looking for one.
func hasCompilerIndexer(lang string) bool {
	switch lang {
	case "go", "typescript", "tsx", "javascript", "jsx", "vue", "svelte", "python", "java", "kotlin", "c", "cpp", "rust", "csharp", "c_sharp", "ruby":
		return true
	}
	return false
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// ---------------------------------------------------------------- doctor

func newDoctorCmd(g *Global) *cobra.Command {
	var verifyIndex bool
	var precision bool
	var vacuum bool
	var size bool
	var engine bool
	var drift bool
	var suspectEdges bool
	var locks bool
	var claude bool
	var bundle bool
	var bundleOut string
	var strict bool
	var bf baselineFlags
	var verifyToolchains bool
	var offline bool
	var secrets, secretsFix bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose the environment and verify index integrity",
		Long: `Checks that GraphLume's runtime prerequisites hold, and optionally
validates the graph for structural defects.

It also reports the OS policy file (/etc/graphlume/policy.json, or
%ProgramData%\GraphLume\policy.json) and whether it was accepted, the
restrictions in force and which layer set each, the settings a weaker layer
wrote that tried to relax one, and the cached semantic model checked against
its pin and the policy's allow-list. That check reads the file only; doctor
never makes a network request.

Exit status: 0 when every check is ok or only warns, 1 when one warns and
--fail-on warn is given (--strict is its deprecated alias), 3 when one is
blocking (a failure).

--secrets rescans the text the index stores with the current redaction rules and
lists the files that would still change (paths only, never the text); it exits 1
when there are any. With --fix it redacts them in place.

--bundle exports a sanitized issue diagnostic bundle (JSON) for reporting bugs.

--engine copies the index twice, brings each copy up to date with one of the
incremental engines (index.incremental_engine v1 and v2), and compares the
files each re-resolved and the graph it left. It exits non-zero when the
graphs differ. The live index is only read; run it after editing files and
before the next index to check a repository against the v2 engine.

--verify-toolchains re-hashes the full edition's share/graphlume/toolchains
folder; at run time GraphLume checks only that each file is there at its
recorded size.

--offline answers one question: can this machine index this repository with
full compiler proof and no network? It lists what is missing (an indexer,
Node, module dependencies) and how to bring it on a pack.

--suspect-edges lists the low-confidence edges that cross languages or
communities, each with its reasons, ranked for review. It reads the index and
changes nothing.

--verify-index runs the graph invariant gate: dangling edges, orphaned
symbols, and edges claiming compiler certainty without compiler evidence.

--resolution-precision measures the heuristic resolver against compiler facts
already imported into this index, and reports agreement per confidence tier —
on YOUR repository, not on ours. It needs a run holding both, so import a SCIP
index first:

    graphlume index && graphlume resolve
    scip-go --output index.scip
    graphlume scip import index.scip
    graphlume doctor --resolution-precision

It reports precision, never recall, and it reports the coverage the precision
was computed over: how many heuristic edges were adjudicated out of how many
exist, and how many lines were excluded as ambiguous. A language with heuristic
edges and no imported SCIP index is named as unmeasured rather than left out.

Add --json to gate on it in CI; the report lands under "resolution_precision"
alongside the checks. doctor's exit status is not affected by the measurement —
see docs/accuracy.md for what the numbers do and do not mean.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if bf.active() {
				return runDoctorBaseline(cmd, g, &bf)
			}
			if secretsFix && !secrets {
				return fmt.Errorf("--fix applies only with --secrets")
			}
			if secrets {
				rep, err := auditStoredSecrets(cmd.Context(), g, secretsFix)
				if err != nil {
					return err
				}
				if g.JSON {
					if err := emitJSON(cmd.OutOrStdout(), rep); err != nil {
						return err
					}
				} else {
					writeSecretsReport(cmd.OutOrStdout(), rep)
				}
				if len(rep.Files) > 0 && !rep.Fixed {
					return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("stored text holds what the current redaction rules would redact")}
				}
				return nil
			}
			if verifyToolchains {
				return renderDoctor(cmd, g, []check{shippedToolchainsCheck(indexer.ShippedRoot())}, nil, strict)
			}
			if offline {
				cfg := g.Config()
				plan, err := indexer.NewPlan(cmd.Context(), cfg.RepoRoot, cfg)
				if err != nil {
					return fmt.Errorf("plan indexers: %w", err)
				}
				home, _ := os.UserHomeDir()
				gaps := indexer.OfflineGaps(plan, indexer.SetupEnv{GOOS: runtime.GOOS, LookPath: exec.LookPath, Home: home})
				checks := []check{offlineCheck(gaps, indexer.HostPlatform(), indexer.ShippedToolchainsDir())}
				if g.configErr != nil {
					// The answer above is for the defaults, not for the
					// configuration the user wrote.
					checks = append(checks, check{Name: "configuration", Status: "fail", Detail: g.configErr.Error(),
						Remedy: "fix the file named above; the answer above is for the defaults until it reads"})
				}
				return renderDoctor(cmd, g, checks, nil, strict)
			}
			if bundle {
				return runGenerateBundle(cmd, g, bundleOut)
			}
			if claude {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				checks := claudeChecks(cmd.Context(), g, home, exec.LookPath)
				checks = append(checks, hookChecks(cmd.Context(), home, g.Config().RepoRoot, exec.LookPath)...)
				checks = append(checks, instructionChecks(g.Config().RepoRoot)...)
				return renderDoctor(cmd, g, checks, nil, strict)
			}
			if locks {
				r := inspectLocks(g.DBPath())
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), r)
				}
				writeLocks(cmd.OutOrStdout(), r)
				return nil
			}
			if engine {
				cfg := g.Config()
				rep, err := compareEngines(cmd.Context(), g.DBPath(), cfg.RepoRoot, cfg)
				if err != nil {
					return err
				}
				if g.JSON {
					if err := emitJSON(cmd.OutOrStdout(), rep); err != nil {
						return err
					}
				} else {
					writeEngineReport(cmd.OutOrStdout(), rep)
				}
				if !rep.DigestsEqual {
					return fmt.Errorf("the v2 engine left a different graph than v1 (%s vs %s)", rep.DigestV2, rep.DigestV1)
				}
				return nil
			}
			if suspectEdges {
				rep, err := auditSuspectEdges(cmd.Context(), g.DBPath())
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), rep)
				}
				writeSuspectReport(cmd.OutOrStdout(), rep)
				return nil
			}
			if drift {
				cfg := g.Config()
				rep, err := auditDrift(cmd.Context(), cfg.RepoRoot, g.DBPath())
				if err != nil {
					return err
				}
				if g.JSON {
					if err := emitJSON(cmd.OutOrStdout(), rep); err != nil {
						return err
					}
				} else {
					writeDriftReport(cmd.OutOrStdout(), rep)
				}
				if rep.drifted() {
					return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("the live index differs from a clean build of the working tree")}
				}
				return nil
			}
			if size {
				s, err := measureIndexSize(cmd.Context(), g.DBPath())
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), s)
				}
				writeIndexSize(cmd.OutOrStdout(), s)
				return nil
			}
			checks, prec, err := doctorChecks(cmd, g, doctorOptions{verifyIndex: verifyIndex, precision: precision, vacuum: vacuum})
			if err != nil {
				return err
			}
			return renderDoctor(cmd, g, checks, prec, strict)
		},
	}
	cmd.Flags().BoolVar(&verifyIndex, "verify-index", false, "run graph invariant checks")
	cmd.Flags().BoolVar(&strict, "strict", false, "exit 1 when any check warns, for CI gates; without it warnings alone exit 0")
	addFailOnGate(cmd, "strict", "warn")
	cmd.Flags().BoolVar(&precision, "resolution-precision", false,
		"measure the heuristic resolver against imported compiler facts")
	cmd.Flags().BoolVar(&vacuum, "vacuum", false, "alias for 'graphlume index compact': reclaim freelist pages and defragment the index database")
	cmd.Flags().BoolVar(&locks, "locks", false, "report who holds the index and enrichment locks, and the write-ahead log's size: the first thing to look at when something seems stuck")
	cmd.Flags().BoolVar(&claude, "claude", false, "check only how Claude Code is set up to use GraphLume: status line, MCP registration, tool list, cache plugins and the PreToolUse hook; reads files, sends nothing")
	cmd.Flags().BoolVar(&engine, "engine", false, "run the v1 and v2 incremental engines on copies of the index and compare them")
	cmd.Flags().BoolVar(&suspectEdges, "suspect-edges", false, "list low-confidence edges that cross languages or communities, with the reasons, most suspect first (a review aid; changes nothing)")
	cmd.Flags().BoolVar(&drift, "drift", false, "build a snapshot of the working tree clean and compare its edges with this index: missing and stale per kind; exit 1 on drift")
	cmd.Flags().BoolVar(&offline, "offline", false, "say whether this machine can index this repository with full compiler proof and no network, and what is missing; reads files, sends nothing")
	cmd.Flags().BoolVar(&verifyToolchains, "verify-toolchains", false, "re-hash every file of the full edition's shipped toolchains against the digests recorded when it was built; reads files, sends nothing")
	cmd.Flags().BoolVar(&secrets, "secrets", false, "rescan the stored text with the current redaction rules and list the files that would change (paths only); exit 1 when any")
	cmd.Flags().BoolVar(&secretsFix, "fix", false, "with --secrets: redact that stored text in place")
	cmd.Flags().BoolVar(&size, "size", false, "report where the space under .graphlume goes: each table with its indexes, the write-ahead log, free pages and compiler indexes")
	cmd.Flags().BoolVarP(&bundle, "bundle", "b", false, "export a complete, sanitized issue diagnostic bundle (JSON) for reporting bugs")
	cmd.Flags().StringVarP(&bundleOut, "out", "o", "", "output file path for --bundle")
	addDeprecatedFlagAlias(cmd, "bundle-out", "out")
	bf.register(cmd)
	return cmd
}

// doctorOptions are the doctor flags that add work to the standard checks.
type doctorOptions struct {
	verifyIndex bool
	precision   bool
	vacuum      bool
}

// doctorChecks runs doctor's standard check list: the one plain doctor
// prints and the issue bundle carries, so the two cannot drift apart.
func doctorChecks(cmd *cobra.Command, g *Global, opts doctorOptions) ([]check, *precisionReport, error) {
	ctx := cmd.Context()
	cfg := g.Config()
	var checks []check

	checks = append(checks, check{
		Name: "go runtime", Status: "ok",
		Detail: fmt.Sprintf("%s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH),
	})
	checks = append(checks, networkTrustCheck())
	if root := cfg.RepoRoot; root != "" {
		checks = append(checks, stagedFilesCheck(root))
	}
	if g.configErr != nil {
		checks = append(checks, check{Name: "configuration", Status: "fail", Detail: g.configErr.Error(),
			Remedy: "fix the file named above; every command but status, doctor and policy explain refuses to run until it reads"})
	}

	// SQLite + FTS5. Search is unusable without FTS5, and modernc does
	// not document that it ships it, so this is a real check.
	mem, err := openScratchMemory(ctx)
	if err != nil {
		checks = append(checks, check{Name: "sqlite", Status: "fail", Detail: err.Error()})
	} else {
		var ver string
		_ = mem.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&ver)
		checks = append(checks, check{Name: "sqlite", Status: "ok", Detail: ver})
		if err := store.VerifyFTS5(ctx, mem.DB); err != nil {
			checks = append(checks, check{Name: "fts5", Status: "fail", Detail: err.Error()})
		} else {
			checks = append(checks, check{Name: "fts5", Status: "ok", Detail: "ENABLE_FTS5 present"})
		}
		_ = mem.Close()
	}

	// Where the index lives. SQLite's WAL is unsafe on a network file
	// system (see store.NetworkFileSystem).
	if fsName, network := store.NetworkFileSystem(filepath.Dir(g.DBPath())); network {
		checks = append(checks, check{Name: "index location", Status: "warn",
			Detail: "on a network file system (" + fsName + "): two machines, or a container and its host, using this index can corrupt it; keep the project on a local disk"})
	}

	if c, ok := setAsideCheck(g.DBPath()); ok {
		checks = append(checks, c)
	}

	// Config provenance. Worth surfacing: it tells the user which
	// settings could have come from the repository.
	userPath, _ := config.UserConfigPath()
	ucStatus, ucDetail := "ok", "using defaults (no user config)"
	if cfg.UserConfigPresent {
		ucDetail = userPath
	} else if userPath != "" {
		ucDetail = fmt.Sprintf("absent (%s) — using defaults", userPath)
	}
	checks = append(checks, check{Name: "user config", Status: ucStatus, Detail: ucDetail})

	repoCfg := cfg.RepoConfigFile
	if repoCfg == "" {
		repoCfg = filepath.Join(cfg.RepoRoot, config.RepoConfigName)
	}
	rcDetail := "none"
	if _, err := os.Stat(repoCfg); err == nil {
		rcDetail = repoCfg + " (indexing settings only; cannot grant execution)"
	}
	checks = append(checks, check{Name: "repo config", Status: "ok", Detail: rcDetail})
	checks = append(checks, policyChecks(cfg)...)
	if c, ok := repoBuildConsentCheck(cfg); ok {
		checks = append(checks, c)
	}
	checks = append(checks, semanticModelCheck(cfg))
	if c, ok := auditRedactionCheck(cfg); ok {
		checks = append(checks, c)
	}
	if c, ok := auditExportCheck(cfg); ok {
		checks = append(checks, c)
	}
	checks = append(checks, depsDoctorCheck(ctx, cfg))
	if home, err := os.UserHomeDir(); err == nil {
		checks = append(checks, hookChecks(ctx, home, cfg.RepoRoot, exec.LookPath)...)
	}
	checks = append(checks, instructionChecks(cfg.RepoRoot)...)
	checks = append(checks, gitHooksDoctorChecks(cfg.RepoRoot)...)
	checks = append(checks, shortNameCheck(ctx))
	if note := indexer.HostPlatformProofNote(); note != "" {
		checks = append(checks, check{Name: "compiler proof", Status: "ok", Detail: note})
	}

	// Index presence.
	var prec *precisionReport
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		checks = append(checks, check{Name: "index", Status: "warn", Detail: "absent",
			Remedy: "run 'graphlume init --index'"})
	} else {
		checks = append(checks, diskSpaceCheck(dbPath, freeDiskBytes))
		if bad := indexHealthCheck(cmd, dbPath); bad != nil {
			// An index the other commands refuse has nothing further
			// to examine.
			checks = append(checks, *bad)
			return checks, nil, nil
		}
		checks = append(checks, indexBuiltCheck(cmd, dbPath))
		checks = append(checks, deferredSchemaChecks(cmd, dbPath)...)
		checks = append(checks, parserPanicCheck(cmd, dbPath))
		checks = append(checks, parseChecks(cmd, dbPath)...)
		if opts.verifyIndex {
			stop := busy(cmd.OutOrStdout(), g, "Verifying the graph's invariants")
			checks = append(checks, verifyGraph(cmd, dbPath)...)
			stop()
		}
		if opts.precision {
			stop := busy(cmd.OutOrStdout(), g, "Measuring precision")
			prec, err = collectPrecision(cmd, dbPath)
			stop()
			if err != nil {
				return nil, nil, err
			}
		}
		if opts.vacuum {
			checks = append(checks, compactIndex(ctx, cmd, g, dbPath)...)
		} else {
			dbRO, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
			if err == nil {
				free, ferr := store.ReadFreeSpace(ctx, dbRO)
				_ = dbRO.Close()
				// An index whose writes reclaim free space by themselves
				// needs no advice: below the thresholds the pages are
				// left for the next write to reuse.
				automatic := g.Config().AutoCompact && free.Reclaimable()
				if freelist := free.FreePages; ferr == nil && !automatic && freelist > 0 {
					fragBytes := free.FreeBytes()
					if fragBytes > 2<<20 {
						checks = append(checks, check{
							Name:   "storage",
							Status: "warn",
							Detail: fmt.Sprintf("%s in %d freelist pages — run 'graphlume index compact' to reclaim", humanBytes(fragBytes), freelist),
						})
					}
				}
			}
		}
	}

	return checks, prec, nil
}

// diskSpaceCheck reports the free space on the volume holding the index at
// dbPath. Writers pause when it runs out (store.ClassDiskFull), so it fails
// below diskFullResumeBytes, and warns below the index's own size: a rebuild
// writes a new index of about that size beside the old one.
func diskSpaceCheck(dbPath string, free func(string) (uint64, error)) check {
	dir := filepath.Dir(dbPath)
	n, err := free(dir)
	if err != nil {
		return check{Name: "disk", Status: "warn", Detail: "could not read the free space on the volume holding " + dir + ": " + err.Error()}
	}
	have := int64(min(n, uint64(1<<62)))
	c := check{Name: "disk", Status: "ok", Detail: fmt.Sprintf("%s free on the volume holding %s", humanBytes(have), dir)}
	var size int64
	if fi, err := os.Stat(dbPath); err == nil {
		size = fi.Size()
	}
	switch {
	case have < diskFullResumeBytes:
		c.Status = "fail"
		c.Detail += " (" + store.ClassDiskFull + ")"
		c.Impact = "index updates are paused: a watcher or hook cannot write, so answers fall behind the code"
		c.Remedy = "free space on that volume; a paused watcher resumes by itself"
	case have < size:
		c.Status = "warn"
		c.Impact = fmt.Sprintf("less than the index's own size (%s): a rebuild or compaction may run out of space", humanBytes(size))
		c.Remedy = "free space on that volume before rebuilding or compacting the index ('graphlume index compact')"
	}
	return c
}

// indexHealthCheck opens the index read-only and returns a failing check when
// SQLite cannot read it, its pages fail a quick check, or it was made by a
// newer build; nil when it opens and reads.
func indexHealthCheck(cmd *cobra.Command, dbPath string) *check {
	ctx := cmd.Context()
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err == nil {
		defer func() { _ = db.Close() }()
		err = store.CheckVersion(ctx, db.DB)
	}
	var outdated *store.ErrSchemaOutdated
	if err == nil || errors.As(err, &outdated) {
		if damage := quickCheckIndex(ctx, db.DB); damage != nil {
			err = damage
		} else if trustGated(ctx, dbPath) {
			// Before the schema: migrate does not upgrade a foreign index.
			if v, why, terr := assessIndex(ctx, db, dbPath); terr != nil {
				err = terr
			} else if v == trustForeign {
				err = &untrustedIndexError{Path: dbPath, Why: why}
			}
		}
	}
	if err == nil {
		return nil
	}
	err = store.ExplainCorrupt(err)
	c := check{Name: "index", Status: "fail", Detail: err.Error()}
	var corrupt *store.ErrCorrupt
	var newer *store.ErrSchemaNewer
	var foreign *untrustedIndexError
	switch {
	case errors.As(err, &foreign):
		c.Detail = dbPath + " was not built on this machine (" + foreign.Why + "), so no command reads it"
		c.Remedy = "run 'graphlume index': it sets the file aside and builds a new index from the source"
	case errors.As(err, &outdated):
		c.Detail = fmt.Sprintf("the index is at schema v%d and this build reads v%d, so no query answers", outdated.Found, outdated.Wanted)
		c.Remedy = "run '" + outdated.Fix() + "'"
	case errors.As(err, &corrupt):
		c.Detail = dbPath + " is corrupt: " + corrupt.Cause.Error()
		c.Remedy = "run 'graphlume init': it moves the damaged file aside as a backup and creates a new index; then 'graphlume index'"
	case errors.As(err, &newer):
		c.Remedy = newer.Fix()
	}
	return &c
}

// indexBuiltCheck reports the index at dbPath, which indexHealthCheck passed,
// and whether anything has been indexed into it: init alone leaves an empty
// one, from which no query answers.
func indexBuiltCheck(cmd *cobra.Command, dbPath string) check {
	ok := check{Name: "index", Status: "ok", Detail: dbPath}
	ctx := cmd.Context()
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		return ok
	}
	defer func() { _ = db.Close() }()
	if _, err := registry.New(db).CurrentRun(ctx); !errors.Is(err, registry.ErrNoCommittedRun) {
		return ok
	}
	if indexLoading(dbPath) {
		return check{Name: "index", Status: "warn", Detail: "the first index is still being built: " + dbPath,
			Remedy: "wait for it to finish; 'graphlume status' shows its progress"}
	}
	return check{Name: "index", Status: "warn", Detail: "empty, nothing is indexed yet: " + dbPath, Remedy: "run 'graphlume index'"}
}

// indexQuickCheckBudget bounds the page check plain doctor runs, so doctor
// stays quick on a large index; --verify-index is the full check.
const indexQuickCheckBudget = 3 * time.Second

// quickCheckIndex runs SQLite's quick_check over the index, which reads every
// page as status and init do. Damage the schema read does not touch is found
// here. A check that does not finish within indexQuickCheckBudget is not a
// failure.
func quickCheckIndex(ctx context.Context, db *sql.DB) error {
	qctx, cancel := context.WithTimeout(ctx, indexQuickCheckBudget)
	defer cancel()
	var verdict string
	err := db.QueryRowContext(qctx, "PRAGMA quick_check(1)").Scan(&verdict)
	switch {
	case err != nil && qctx.Err() != nil && ctx.Err() == nil:
		return nil
	case err != nil:
		return err
	case verdict != "ok":
		return &store.ErrCorrupt{Cause: errors.New(verdict)}
	}
	return nil
}

// deferredSchemaChecks reports indexes and triggers that an interrupted first
// index set aside and did not put back. Nothing is reported when none are.
func deferredSchemaChecks(cmd *cobra.Command, dbPath string) []check {
	ctx := cmd.Context()
	if indexLoading(dbPath) {
		return nil // set aside by the load that holds the lock
	}
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()
	deferred, err := registry.New(db).DeferredObjects(ctx)
	if err != nil {
		return []check{{Name: "schema objects", Status: "warn", Detail: err.Error()}}
	}
	if len(deferred) == 0 {
		return nil
	}
	names := make([]string, 0, len(deferred))
	for _, o := range deferred {
		names = append(names, o.Name)
	}
	return []check{{
		Name: "schema objects", Status: "warn",
		Detail: fmt.Sprintf("%d missing: %s", len(names), strings.Join(names, ", ")),
		Impact: "an interrupted first index set these aside to load faster; until they are back, " +
			"queries can be slow and stored coverage figures can be stale",
		Remedy: "run 'graphlume index'; it restores them before doing anything else",
	}}
}

// parseChecks reports, as doctor checks, the files the index does not fully
// hold: abandoned parses, files over the size limit, and rows written under an
// older meaning of the parse status.
//
// A check that is "ok" is still printed with its numbers. An index nobody has
// looked at is the usual one, and "syntax errors: 121 files" beside an ok is
// the line that sends a reader to look.
// parserPanicCheck reports the panics recovered while building the current
// index, read from the committed run: a fresh CLI process has parsed nothing.
func parserPanicCheck(cmd *cobra.Command, dbPath string) check {
	ctx := cmd.Context()
	ok := check{Name: "parser resilience", Status: "ok", Detail: "zero extractor panics recorded for the current index"}
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		return ok
	}
	defer func() { _ = db.Close() }()
	run, err := registry.New(db).CurrentRun(ctx)
	if err != nil || run.RecoveredPanics <= 0 {
		return ok
	}
	return check{
		Name:   "parser resilience",
		Status: "warn",
		Detail: fmt.Sprintf("%d parser panic(s) were recovered while building the current index; some symbol facts may be missing", run.RecoveredPanics),
	}
}

func parseChecks(cmd *cobra.Command, dbPath string) []check {
	ctx := cmd.Context()
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()

	var runID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID); err != nil {
		return nil
	}
	s, err := parseSummaryFor(ctx, db, runID)
	if err != nil {
		return []check{{Name: "parse status", Status: "warn", Detail: err.Error()}}
	}

	parsed := check{
		Name: "parse status", Status: "ok",
		// The same split `index` prints: files a tree was built for, and
		// files it was not (text only, too large, no grammar). Counting the
		// skipped ones in the total made it disagree with `index`.
		Detail: fmt.Sprintf("%d files indexed, %d skipped (%d discovered): %d clean, %d with syntax errors, %d incomplete, %d failed, %d text only",
			s.Parsed(), s.Files-s.Parsed()-s.Failed, s.Files,
			s.Clean, s.SyntaxErrors, s.Incomplete, s.Failed, s.TextOnly),
	}
	if s.Abandoned() > 0 {
		parsed.Status = "warn"
		if onlyDataAbandoned(s) {
			parsed.Impact = "codebase is intact; only data/migration files were not fully read"
			parsed.Remedy = dataDumpRemedy
		} else {
			parsed.Impact = "definitions in these files, and every edge through them, are missing from answers"
			parsed.Remedy = "read the reason beside each file; a file stopped on a limit can be excluded or split"
		}
		parsed.Examples = append(noteLines(s.FailedFiles, s.Failed, true),
			noteLines(s.IncompleteFiles, s.Incomplete, true)...)
	}
	out := []check{parsed}

	if s.TooLarge > 0 {
		remedy := "raise index.max_file_bytes in " + config.RepoConfigName + ", or leave generated files out"
		isOnlyData := true
		for _, f := range s.LargestTooLarge {
			if !isDataOrMigrationFile(f.Path) {
				isOnlyData = false
				break
			}
		}
		if isOnlyData && len(s.LargestTooLarge) > 0 {
			remedy = "data/migration files exceed size limit; add to .graphlumeignore, or raise index.max_file_bytes if search is needed"
		}
		detail := fmt.Sprintf("%d %s over the size limit %s not in the index",
			s.TooLarge, files(s.TooLarge), isAre(s.TooLarge))
		impact := "nothing in these files can be found, by name or by text"
		if s.LineScanned > 0 {
			detail = fmt.Sprintf("%d %s over the size limit, %s", s.TooLarge, files(s.TooLarge), tooLargeReach(s))
			impact = "references and calls in these files are missing unless they are C or C++, and line-scanned definitions are less certain than parsed ones"
			if s.LineScanned < s.TooLarge {
				impact += "; the files not searchable cannot be found at all"
			}
		}
		out = append(out, check{
			Name: "size limit", Status: "warn",
			Detail:   detail,
			Impact:   impact,
			Remedy:   remedy,
			Examples: noteLines(s.LargestTooLarge, s.TooLarge, false),
		})
	}
	if s.LegacyPartial > 0 {
		out = append(out, check{
			Name: "parse status age", Status: "warn",
			Detail: fmt.Sprintf("%d %s carry a status written by an older version, where \"partial\" meant "+
				"\"no definitions found\" and syntax errors were not recorded",
				s.LegacyPartial, files(s.LegacyPartial)),
			Remedy: "run 'graphlume index --full' to rewrite them",
		})
	}
	// Recovered panics are parserPanicCheck's, which every caller of this
	// runs beside it: reporting them here too printed "parser resilience"
	// twice.
	return out
}

// ------------------------------------------------- resolution precision
//
// This is the only place the product tells a user how accurate it is on THEIR
// repository, so the report is held to three rules:
//
//  1. Every precision figure is printed next to the denominator it came from.
//     A tier percentage without its judged count, and a judged count without
//     the heuristic edges that were never adjudicated at all, both invite the
//     reader to generalise a number over cases it never covered.
//  2. It never becomes a pass/fail gate here. `--json` exists so a CI job can
//     set its own threshold; doctor's exit status stays a function of the
//     invariant checks, because the moment the measurement gates the build,
//     somebody tunes the threshold instead of the resolver.
//  3. A language nobody measured is named. Reporting only the languages that
//     had a SCIP index imported would let an unmeasured language read as a
//     passing one, which is the one failure mode a trust report cannot have.
//
// docs/accuracy.md is the method and the caveats. Nothing printed here may
// claim more than that document does.

// precisionTier is one confidence tier's agreement with the compiler, and the
// verdict the project attaches to that tier.
type precisionTier struct {
	Confidence string `json:"confidence"`
	// Verdict is the reading rule: act on / show / ignore.
	Verdict  string `json:"verdict"`
	Judged   int64  `json:"judged"`
	Agree    int64  `json:"agree"`
	Disagree int64  `json:"disagree"`
	// Precision is Agree/Judged in 0..1, and is meaningless when Judged is 0 —
	// hence Measured, so a consumer cannot read an unmeasured tier as 0%.
	Precision float64 `json:"precision"`
	Measured  bool    `json:"measured"`
}

// precisionCoverage is what the percentages were computed over.
type precisionCoverage struct {
	HeuristicEdges int64 `json:"heuristic_edges"`
	JudgedEdges    int64 `json:"judged_edges"`
	// UnjudgedEdges is heuristic edges no compiler fact could adjudicate. They
	// are neither right nor wrong in this report.
	UnjudgedEdges  int64   `json:"unjudged_edges"`
	JudgedFraction float64 `json:"judged_fraction"`
	CompilerFacts  int64   `json:"compiler_facts"`
	JudgeableLines int64   `json:"judgeable_lines"`
	AmbiguousLines int64   `json:"ambiguous_lines"`
}

// precisionLanguage is one language's standing in the measurement.
type precisionLanguage struct {
	Language       string `json:"language"`
	Files          int64  `json:"files"`
	HeuristicEdges int64  `json:"heuristic_edges"`
	CompilerFacts  int64  `json:"compiler_facts"`
	// Measured is false when the language has heuristic edges but no compiler
	// facts to judge them against.
	Measured bool `json:"measured"`
}

// precisionReport is the CLI's own shape for the comparison.
//
// Declared here rather than emitting registry.PrecisionReport directly: the
// registry type is a query result and may grow fields as the query changes,
// and a CI job gating on this output needs a shape that is stable because
// somebody promised it would be.
type precisionReport struct {
	// Measured is false when no compiler facts are present at all; every other
	// field is then empty and the report is a statement that nothing is known.
	Measured bool `json:"measured"`
	// Measures is always "precision". See Caveats.
	Measures    string              `json:"measures"`
	ReadingRule string              `json:"reading_rule"`
	Tiers       []precisionTier     `json:"tiers"`
	All         precisionTier       `json:"all"`
	Coverage    precisionCoverage   `json:"coverage"`
	Languages   []precisionLanguage `json:"languages"`
	// Unmeasured names the languages carrying heuristic edges that no compiler
	// index adjudicated. Unmeasured is not the same as accurate.
	Unmeasured []string `json:"unmeasured_languages"`
	Warnings   []string `json:"warnings"`
	Caveats    []string `json:"caveats"`
	Reference  string   `json:"reference"`
}

// tierVerdicts is the reading rule docs/accuracy.md states: act on `high`,
// show `medium`, ignore `low`. It is fixed policy, not a function of the
// numbers below — the numbers say whether this repository's tiers behave the
// way the measured ones did.
var tierVerdicts = []struct{ confidence, verdict string }{
	{"high", "act on"},
	{"medium", "show"},
	{"low", "ignore"},
}

// notRecall is the caveat that outlives every reformatting of this report.
const notRecall = "This is precision, not recall: the compiler records references, not calls, " +
	"so its edge set is a superset by construction."

// collectPrecision reads the comparison and the per-language coverage.
func collectPrecision(cmd *cobra.Command, dbPath string) (*precisionReport, error) {
	ctx := cmd.Context()
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if errors.Is(err, registry.ErrNoCommittedRun) {
		// Rewritten for the same reason `graphlume scip import` rewrites it: the
		// registry's message describes the store, not the next step.
		return nil, errors.New("no committed index to measure — run " +
			"'graphlume index && graphlume resolve' first")
	}
	if err != nil {
		return nil, fmt.Errorf("resolution precision: %w", err)
	}
	raw, err := reg.ResolutionPrecision(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	langs, err := languageCoverage(ctx, db.DB, run.ID)
	if err != nil {
		return nil, err
	}
	rep := buildPrecisionReport(raw, langs)
	return &rep, nil
}

// languageCoverage counts, per language, the edges that would be judged and
// the compiler facts available to judge them.
//
// Attribution is by the file the edge's SOURCE symbol lives in — the call
// site. evidence_file would do as well where it is populated, but every edge
// has a source symbol and every symbol has a file, so this cannot silently
// drop a language.
func languageCoverage(ctx context.Context, db *sql.DB, runID int64) ([]precisionLanguage, error) {
	byLang := map[string]*precisionLanguage{}
	get := func(lang string) *precisionLanguage {
		if l, ok := byLang[lang]; ok {
			return l
		}
		l := &precisionLanguage{Language: lang}
		byLang[lang] = l
		return l
	}

	files, err := db.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(language, ''), 'unknown') AS lang, COUNT(*)
		  FROM files WHERE index_run_id = ? GROUP BY lang`, runID)
	if err != nil {
		return nil, fmt.Errorf("language coverage: count files: %w", err)
	}
	defer func() { _ = files.Close() }()
	for files.Next() {
		var lang string
		var n int64
		if err := files.Scan(&lang, &n); err != nil {
			return nil, fmt.Errorf("language coverage: count files: %w", err)
		}
		get(lang).Files = n
	}
	if err := files.Err(); err != nil {
		return nil, fmt.Errorf("language coverage: count files: %w", err)
	}

	// The two source predicates mirror registry.ResolutionPrecision exactly: a
	// language column that counted a different edge set than the one being
	// adjudicated would be worse than no column.
	edges, err := db.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(f.language, ''), 'unknown') AS lang,
		       SUM(CASE WHEN e.source = 'source_code' AND e.kind IN ('CALLS', 'INSTANTIATES') THEN 1 ELSE 0 END),
		       SUM(CASE WHEN e.source = 'compiler' THEN 1 ELSE 0 END)
		  FROM edges_v e
		  JOIN symbols s ON s.id = e.src_id
		  JOIN files f ON f.id = s.file_id
		 WHERE e.index_run_id = ?
		 GROUP BY lang`, runID)
	if err != nil {
		return nil, fmt.Errorf("language coverage: count edges: %w", err)
	}
	defer func() { _ = edges.Close() }()
	for edges.Next() {
		var lang string
		var heuristic, compiler int64
		if err := edges.Scan(&lang, &heuristic, &compiler); err != nil {
			return nil, fmt.Errorf("language coverage: count edges: %w", err)
		}
		l := get(lang)
		l.HeuristicEdges, l.CompilerFacts = heuristic, compiler
	}
	if err := edges.Err(); err != nil {
		return nil, fmt.Errorf("language coverage: count edges: %w", err)
	}

	// Only languages with something at stake. A repository's YAML and Markdown
	// files carry no call edges, so listing them as "unmeasured" would bury the
	// one language that genuinely is.
	out := make([]precisionLanguage, 0, len(byLang))
	for _, l := range byLang {
		if l.HeuristicEdges == 0 && l.CompilerFacts == 0 {
			continue
		}
		l.Measured = l.CompilerFacts > 0
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].HeuristicEdges != out[j].HeuristicEdges {
			return out[i].HeuristicEdges > out[j].HeuristicEdges
		}
		return out[i].Language < out[j].Language
	})
	return out, nil
}

// buildPrecisionReport turns the raw comparison into what a reader is asked to
// act on. Slices are always non-nil: a CI job parsing this should iterate, not
// nil-check.
func buildPrecisionReport(raw registry.PrecisionReport, langs []precisionLanguage) precisionReport {
	rep := precisionReport{
		Measured:  raw.CompilerEdges > 0,
		Measures:  "precision",
		Tiers:     []precisionTier{},
		Languages: langs,
		Unmeasured: func() []string {
			out := []string{}
			for _, l := range langs {
				if !l.Measured {
					out = append(out, l.Language)
				}
			}
			return out
		}(),
		Warnings:  []string{},
		Caveats:   []string{notRecall},
		Reference: "docs/accuracy.md",
	}
	if rep.Languages == nil {
		rep.Languages = []precisionLanguage{}
	}

	byConfidence := map[string]registry.PrecisionRow{}
	for _, r := range raw.Rows {
		byConfidence[r.Confidence] = r
	}
	// Emitted in reading-rule order, not the query's alphabetical one, so the
	// tier a reader is told to act on is the first one they meet.
	for _, tv := range tierVerdicts {
		r := byConfidence[tv.confidence]
		rep.Tiers = append(rep.Tiers, precisionTier{
			Confidence: tv.confidence,
			Verdict:    tv.verdict,
			Judged:     r.Judged,
			Agree:      r.Agree,
			Disagree:   r.Disagree,
			Precision:  r.Precision(),
			Measured:   r.Judged > 0,
		})
		delete(byConfidence, tv.confidence)
	}
	// Any tier the resolver grew that this table does not know about still gets
	// reported; silence would be the wrong default for a trust report.
	for _, r := range raw.Rows {
		if _, ok := byConfidence[r.Confidence]; !ok {
			continue
		}
		rep.Tiers = append(rep.Tiers, precisionTier{
			Confidence: r.Confidence, Verdict: "unclassified",
			Judged: r.Judged, Agree: r.Agree, Disagree: r.Disagree,
			Precision: r.Precision(), Measured: r.Judged > 0,
		})
	}

	var judged, agree int64
	for _, t := range rep.Tiers {
		judged += t.Judged
		agree += t.Agree
	}
	rep.All = precisionTier{
		Confidence: "all", Verdict: "—",
		Judged: judged, Agree: agree, Disagree: judged - agree,
		Measured: judged > 0,
	}
	if judged > 0 {
		rep.All.Precision = float64(agree) / float64(judged)
	}

	rep.Coverage = precisionCoverage{
		HeuristicEdges: raw.HeuristicEdges,
		JudgedEdges:    judged,
		UnjudgedEdges:  raw.HeuristicEdges - judged,
		CompilerFacts:  raw.CompilerEdges,
		JudgeableLines: raw.JudgeableLines,
		AmbiguousLines: raw.AmbiguousLines,
	}
	if raw.HeuristicEdges > 0 {
		rep.Coverage.JudgedFraction = float64(judged) / float64(raw.HeuristicEdges)
	}

	rep.ReadingRule = "act on `high`, show `medium`, ignore `low`"
	rep.Warnings = precisionWarnings(rep)
	return rep
}

// precisionWarnings names the conditions under which the table above should
// not be read as a clean bill of health.
func precisionWarnings(rep precisionReport) []string {
	out := []string{}
	if !rep.Measured {
		return out
	}
	if len(rep.Unmeasured) > 0 {
		out = append(out, fmt.Sprintf(
			"%s carries heuristic edges that no compiler index in this run could judge. "+
				"Those edges are UNMEASURED here, which is not the same as accurate — "+
				"import a SCIP index for it before reading this report as covering them.",
			strings.Join(rep.Unmeasured, ", ")))
	}
	if rep.All.Judged == 0 {
		out = append(out, "No heuristic CALLS edge could be adjudicated: the compiler facts "+
			"and the resolver's edges share no unambiguous line. Nothing here is a "+
			"statement about accuracy.")
		return out
	}
	if rep.All.Judged < precisionSampleFloor {
		out = append(out, fmt.Sprintf(
			"Only %s edge(s) were judged. The percentages are arithmetic on a small "+
				"sample and will move materially with a few edges.",
			humanCount(rep.All.Judged)))
	}
	// docs/accuracy.md reports `high` between 86.8% and 96.1% across the five
	// repositories measured there, and rests "act on high" on that consistency.
	// A `high` tier materially under it is not behaving like the ones measured,
	// and the reading rule would be borrowing trust it has not earned here.
	for _, t := range rep.Tiers {
		if t.Confidence == "high" && t.Measured && t.Precision < highTierFloor {
			out = append(out, fmt.Sprintf(
				"`high` is %.1f%% here, materially below the 86.8–96.1%% docs/accuracy.md "+
					"reports across the repositories measured there. Treat 'act on high' as "+
					"unvalidated on this repository until that is explained.",
				100*t.Precision))
		}
	}
	return out
}

// precisionSampleFloor is where a percentage stops surviving a handful of
// edges moving. Not a threshold anything passes or fails — it only decides
// whether the reader is warned to distrust the decimal point.
const precisionSampleFloor = 200

// highTierFloor is where `high` stops resembling the tier docs/accuracy.md
// measured, as a fraction.
//
// Deliberately well under the bottom of that document's range (86.8% on
// prometheus) rather than at it. A repository landing a point or two below the
// lowest measured value is inside the spread of measuring a different codebase
// — today's prometheus run reads 86.7% — and a warning that fires on the
// project's own headline number is one every reader learns to skip. This
// catches a tier that has stopped meaning what the label says, not one at the
// edge of the band.
const highTierFloor = 0.80

// renderPrecision writes the human report.
func renderPrecision(out io.Writer, rep *precisionReport) error {
	_, _ = fmt.Fprintf(out, "\nRESOLUTION PRECISION\n")

	if !rep.Measured {
		_, _ = fmt.Fprintf(out,
			"Not measured. This index holds no compiler facts, so nothing here has been\n"+
				"checked against a compiler — including every language listed below.\n"+
				"To measure it, give a language its compiler indexer: run 'graphlume indexers list'\n"+
				"to see what each one needs, 'graphlume indexers install', then 'graphlume resolve'.\n"+
				"C and C++ also need a compile_commands.json from the project's build.\n")
		renderPrecisionLanguages(out, rep)
		return nil
	}

	// Warnings first. A caveat printed under the table is a caveat read after
	// the number it qualifies, which is too late.
	for _, warn := range rep.Warnings {
		_, _ = fmt.Fprintf(out, "%s\n", wrapIndented("  ! ", "    ", warn))
	}
	if len(rep.Warnings) > 0 {
		_, _ = fmt.Fprintln(out)
	}

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "  TIER\tVERDICT\tJUDGED\tAGREE\tDISAGREE\tPRECISION")
	for _, t := range append(append([]precisionTier{}, rep.Tiers...), rep.All) {
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\t%s\n",
			t.Confidence, t.Verdict,
			humanCount(t.Judged), humanCount(t.Agree), humanCount(t.Disagree),
			precisionCell(t))
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("render precision table: %w", err)
	}

	// The reading rule, tied to the numbers immediately above it rather than to
	// the ones in the documentation. A user acts on their repository.
	high, medium, low := rep.tier("high"), rep.tier("medium"), rep.tier("low")
	_, _ = fmt.Fprintf(out, "\nHOW TO READ IT\n")
	_, _ = fmt.Fprintf(out, "  Act on `high`, show `medium`, ignore `low`.\n")
	_, _ = fmt.Fprintf(out, "  On THIS repository `high` is %s and `medium` is %s. "+
		"An agent consuming every\n  edge equally gets %s; one filtering "+
		"--min-confidence high gets %s.\n",
		precisionCell(high), precisionCell(medium), precisionCell(rep.All), precisionCell(high))
	if low.Measured {
		_, _ = fmt.Fprintf(out, "  `low` is %s: a hint that a name exists, nothing more.\n",
			precisionCell(low))
	}

	c := rep.Coverage
	_, _ = fmt.Fprintf(out, "\nCOVERAGE\n")
	_, _ = fmt.Fprintf(out, "  Judged %s of %s heuristic CALLS edge(s) (%.1f%%); "+
		"%s were not adjudicated\n  at all and are neither right nor wrong above.\n",
		humanCount(c.JudgedEdges), humanCount(c.HeuristicEdges),
		100*c.JudgedFraction, humanCount(c.UnjudgedEdges))
	_, _ = fmt.Fprintf(out, "  Against %s compiler fact(s), on the %s line(s) the compiler "+
		"resolved to\n  exactly one target; %s ambiguous line(s) were excluded.\n",
		humanCount(c.CompilerFacts), humanCount(c.JudgeableLines), humanCount(c.AmbiguousLines))

	renderPrecisionLanguages(out, rep)

	// Deliberately NOT wrapped: this is the sentence that keeps the whole
	// report honest, and a caveat somebody greps for must be greppable.
	_, _ = fmt.Fprintf(out, "\nWHAT THIS IS NOT\n")
	for _, caveat := range rep.Caveats {
		_, _ = fmt.Fprintf(out, "  %s\n", caveat)
	}
	_, _ = fmt.Fprintf(out, "  The method, and the caveats this summary does not repeat, "+
		"are in %s.\n", rep.Reference)
	return nil
}

// wrapWidth is where lines fold. Narrow enough to survive a split terminal,
// which is where an agent's output is usually read.
const wrapWidth = 78

// wrapIndented folds text to wrapWidth, prefixing the first line and indenting
// the rest. It never breaks a word, so a long path stays copyable.
func wrapIndented(prefix, indent, text string) string {
	var b strings.Builder
	line := prefix
	col := len([]rune(prefix))
	for i, word := range strings.Fields(text) {
		n := len([]rune(word))
		if i > 0 && col+1+n > wrapWidth {
			b.WriteString(line)
			b.WriteString("\n")
			line, col = indent, len([]rune(indent))
		} else if i > 0 {
			line += " "
			col++
		}
		line += word
		col += n
	}
	b.WriteString(line)
	return b.String()
}

func renderPrecisionLanguages(out io.Writer, rep *precisionReport) {
	if len(rep.Languages) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out, "\nLANGUAGES\n")
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "  LANGUAGE\tFILES\tCALLS EDGES\tCOMPILER FACTS\tSTATUS")
	for _, l := range rep.Languages {
		status := "measured"
		if !l.Measured {
			status = "NOT MEASURED — no SCIP index imported for it"
		}
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\n",
			l.Language, humanCount(l.Files), humanCount(l.HeuristicEdges),
			humanCount(l.CompilerFacts), status)
	}
	_ = w.Flush()
}

// tier returns one tier, or a zero (unmeasured) tier if absent.
func (r *precisionReport) tier(confidence string) precisionTier {
	for _, t := range r.Tiers {
		if t.Confidence == confidence {
			return t
		}
	}
	return precisionTier{Confidence: confidence}
}

// precisionCell prints a percentage, or a dash when nothing was judged.
//
// An unmeasured tier printed as "0.0%" reads as "measured, and wrong", which
// is the opposite of what it means.
func precisionCell(t precisionTier) string {
	if !t.Measured {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", 100*t.Precision)
}

// humanCount groups digits so five- and six-figure counts can be compared at a
// glance — this report's numbers are routinely both.
func humanCount(n int64) string {
	s := fmt.Sprintf("%d", n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, d := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

type check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail,omitempty"`

	// Impact says what the finding does to the ANSWERS, and Remedy what the
	// reader can do about it. A count on its own is not actionable: nobody
	// running this owns the extractor, so "47 duplicate declarations" without
	// these two lines is an invitation to stop trusting the tool rather than
	// to do anything.
	Impact string `json:"impact,omitempty"`
	Remedy string `json:"remedy,omitempty"`

	// Examples locate the finding. Whether it sits in vendored code or in the
	// module someone is about to change decides whether it matters at all,
	// and only the reader can judge that.
	Examples []string `json:"examples,omitempty"`
}

func verifyGraph(cmd *cobra.Command, dbPath string) []check {
	ctx := cmd.Context()
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return []check{{Name: "graph", Status: "fail", Detail: err.Error()}}
	}
	defer func() { _ = db.Close() }()

	invariants := []struct {
		name     string
		desc     string
		sql      string
		impact   string
		remedy   string
		examples string
	}{
		{
			name: "dangling edges",
			desc: "edges pointing at symbols that do not exist",
			sql: `SELECT count(*) FROM edges_v e
			 WHERE NOT EXISTS (SELECT 1 FROM symbols s WHERE s.id = e.src_id)
			    OR NOT EXISTS (SELECT 1 FROM symbols s WHERE s.id = e.dst_id)`,
			impact: "graph queries may return relationships whose ends cannot be shown",
			remedy: "re-run 'graphlume index --full && graphlume resolve'; report it if it comes back",
		},
		{
			name: "orphaned symbols",
			desc: "symbols whose file is gone",
			sql: `SELECT count(*) FROM symbols s
			 WHERE NOT EXISTS (SELECT 1 FROM files f WHERE f.id = s.file_id)`,
			impact: "search and symbol lookup can return locations that no longer exist",
			remedy: "re-run 'graphlume index --full'; report it if it comes back",
		},
		{
			name:   "unproven exact edges",
			desc:   "edges claiming compiler certainty without compiler evidence",
			sql:    `SELECT count(*) FROM edges_v WHERE confidence = 'exact' AND source <> 'compiler'`,
			impact: "a heuristic guess is being presented as compiler-proven fact",
			remedy: "do not act on 'exact' results from this index; report it — this should be impossible",
		},
		{
			name: "cross-run edges",
			desc: "edges joining symbols from different index runs",
			sql: `SELECT count(*) FROM edges_v e
			 JOIN symbols a ON a.id = e.src_id
			 JOIN symbols b ON b.id = e.dst_id
			 WHERE a.index_run_id <> e.index_run_id OR b.index_run_id <> e.index_run_id`,
			impact: "relationships may mix code from two different revisions",
			remedy: "re-run 'graphlume index --full && graphlume resolve'; report it if it comes back",
		},
		{
			name: "uncommitted visible runs",
			desc: "more than one run marked committed",
			sql: `SELECT CASE WHEN count(*) > 1 THEN count(*) ELSE 0 END
			 FROM index_runs WHERE committed = 1`,
			impact: "queries may read a half-finished revision",
			remedy: "re-run 'graphlume index --full'; report it if it comes back",
		},
		{
			// Double extraction. Two declarations that agree on file, qualified
			// name and KIND within a few lines are one declaration counted
			// twice, not two things a reader could tell apart: a decorated
			// Python function was captured at both the decorator and the `def`,
			// 4,224 times on one service.
			//
			// The discriminator is the END line, not proximity. Two captures
			// of ONE declaration cover the same code and therefore end
			// together: a decorated Python function starts at the decorator
			// (14) and at the `def` (15) but both end at 18. Two DISTINCT
			// declarations end apart, however close they start — Go's
			// generated protobuf writes
			//
			//   func (*CountInt) isHistogram_Count()   {}   // 480 -> 480
			//   func (*CountFloat) isHistogram_Count() {}   // 481 -> 481
			//
			// which share a name and a file and are one line apart, and are
			// two real methods on two receivers. A
			// check keyed on proximity would report 69 of those on prometheus
			// on the corpus gate.
			name: "duplicate declarations",
			desc: "one declaration extracted more than once",
			sql: `SELECT count(*) FROM symbols a JOIN symbols b
			   ON b.file_id = a.file_id AND b.fqn = a.fqn AND b.kind = a.kind
			  AND b.end_line = a.end_line AND b.start_line > a.start_line
			  AND b.index_run_id = a.index_run_id`,
			impact: "symbol counts are inflated and a context pack may spend budget saying the same thing twice; callers and references are unaffected",
			remedy: "exclude the affected paths under index.exclude in .graphlume.yml if they are vendored, otherwise report the language and one example line",
			examples: `SELECT f.path || ':' || a.start_line || ' (' || a.name || ')'
			   FROM symbols a JOIN symbols b
			     ON b.file_id = a.file_id AND b.fqn = a.fqn AND b.kind = a.kind
			    AND b.end_line = a.end_line AND b.start_line > a.start_line
			    AND b.index_run_id = a.index_run_id
			   JOIN files f ON f.id = a.file_id LIMIT 3`,
		},
		{
			// A name nothing can refer to is a row that can only be noise.
			// Go's blank identifier is a definition to a tags query, and a real
			// service contributed 46 of them.
			name:   "unreferenceable symbols",
			desc:   "symbols named `_` or nothing, which no reference can bind to",
			sql:    `SELECT count(*) FROM symbols WHERE name = '_' OR trim(name) = ''`,
			impact: "symbol search returns rows nobody can use; nothing else is affected",
			remedy: "harmless to ignore; report the language so the extractor can drop them",
			examples: `SELECT f.path || ':' || s.start_line FROM symbols s
			   JOIN files f ON f.id = s.file_id
			  WHERE s.name = '_' OR trim(s.name) = '' LIMIT 3`,
		},
		{
			// A table name that is not an identifier did not come from SQL. A
			// Vue template's `class="truncate flex-1"` reads as TRUNCATE of a
			// table called `flex-1`, and an invented table costs more trust
			// than a missed one earns.
			name: "implausible table names",
			desc: "table names containing characters no SQL identifier can hold",
			// An access through an ORM model declared in another file is
			// stored as model.EntityRef (@entity:module:Class) until bound:
			// a reference the extractor wrote, not text read as SQL.
			sql: `SELECT count(*) FROM table_accesses
			  WHERE table_name GLOB '*[^A-Za-z0-9_.$ ]*' AND table_name NOT GLOB '@entity:*'`,
			impact: "'graphlume db' lists tables your schema does not have; real tables are still correct",
			remedy: "ignore those rows, and report the file and line below — a string in that file is being read as SQL",
			examples: `SELECT f.path || ':' || t.start_line || ' (' || t.table_name || ')'
			   FROM table_accesses t JOIN files f ON f.id = t.file_id
			  WHERE t.table_name GLOB '*[^A-Za-z0-9_.$ ]*' AND t.table_name NOT GLOB '@entity:*' LIMIT 3`,
		},
		{
			// A configuration key of pure punctuation came from a comment, not
			// a call site.
			name:   "implausible config keys",
			desc:   "configuration keys with no letter or digit in them",
			sql:    `SELECT count(*) FROM config_usages WHERE key_name NOT GLOB '*[A-Za-z0-9]*'`,
			impact: "'graphlume config' lists keys your service does not read; real keys are still correct",
			remedy: "ignore those rows, and report the file and line below",
			examples: `SELECT f.path || ':' || c.start_line || ' (' || c.key_name || ')'
			   FROM config_usages c JOIN files f ON f.id = c.file_id
			  WHERE c.key_name NOT GLOB '*[A-Za-z0-9]*' LIMIT 3`,
		},
		{
			// This state is why `graphlume arch` once reported "No violations"
			// on a repo that had one: the reference had been silently orphaned
			// by an edit to the definition it pointed at, and resolve skips
			// anything not marked pending, so the call edge never came back.
			name: "orphaned resolutions",
			desc: "references marked resolved that point at no symbol",
			sql: `SELECT count(*) FROM symbol_references
			 WHERE resolution = 'resolved' AND resolved_symbol_id IS NULL`,
			impact: "callers, references and arch may under-report: edges that should exist are missing",
			remedy: "run 'graphlume resolve' — it repairs this state; report it if the count survives",
		},
		{
			// The file rollups are a cache of edges and symbols, kept by
			// every writer (registry.RefreshFileRollup, UpdateFileRollup).
			// A row that disagrees with the live grouping is a writer that
			// skipped them. Not a file the triggers recorded as touched
			// (file_rollup_dirty), nor any file of a run marked to be summed
			// whole (file_id 0): those rows are queued for the next update,
			// which is where a writer killed before its own update leaves
			// them.
			name: "stale file rollup",
			desc: "file_edges or file_symbols rows that disagree with the edges and symbols they sum",
			sql: `WITH run(id) AS (SELECT id FROM index_runs WHERE committed = 1
			                       AND NOT EXISTS (SELECT 1 FROM file_rollup_dirty d WHERE d.index_run_id = index_runs.id AND d.file_id = 0)),
			  queued(f) AS (SELECT file_id FROM file_rollup_dirty WHERE index_run_id IN run),
			  live AS (SELECT s.file_id AS a, d.file_id AS b, e.kind AS k, e.confidence AS c, count(*) AS n
			             FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
			            WHERE e.index_run_id IN run AND s.file_id <> d.file_id
			              AND s.file_id NOT IN queued AND d.file_id NOT IN queued GROUP BY 1, 2, 3, 4),
			  kept AS (SELECT src_file_id, dst_file_id, kind, confidence, n FROM file_edges WHERE index_run_id IN run
			              AND src_file_id NOT IN queued AND dst_file_id NOT IN queued),
			  live_syms AS (SELECT file_id, count(*) FROM symbols WHERE index_run_id IN run AND file_id NOT IN queued GROUP BY file_id),
			  kept_syms AS (SELECT file_id, n FROM file_symbols WHERE index_run_id IN run AND file_id NOT IN queued)
			SELECT (SELECT count(*) FROM (SELECT * FROM live EXCEPT SELECT * FROM kept))
			     + (SELECT count(*) FROM (SELECT * FROM kept EXCEPT SELECT * FROM live))
			     + (SELECT count(*) FROM (SELECT * FROM live_syms EXCEPT SELECT * FROM kept_syms))
			     + (SELECT count(*) FROM (SELECT * FROM kept_syms EXCEPT SELECT * FROM live_syms))`,
			impact: "the portal's Map and Matrix draw relationships between directories that the index no longer holds, or miss ones it does",
			remedy: "run 'graphlume resolve' — it sums them again; report it if the count survives",
		},
	}

	out := make([]check, 0, len(invariants))
	for _, inv := range invariants {
		var n int64
		if err := db.QueryRowContext(ctx, inv.sql).Scan(&n); err != nil {
			out = append(out, check{Name: inv.name, Status: "fail", Detail: err.Error()})
			continue
		}
		if n == 0 {
			out = append(out, check{Name: inv.name, Status: "ok", Detail: "none"})
			continue
		}
		c := check{
			Name:   inv.name,
			Status: "fail",
			Detail: fmt.Sprintf("%d found — %s", n, inv.desc),
			Impact: inv.impact,
			Remedy: inv.remedy,
		}
		if inv.examples != "" {
			c.Examples = queryExamples(ctx, db.DB, inv.examples)
		}
		out = append(out, c)
	}
	return append(out, depSummaryCheck(ctx, db))
}

// depSummaryCheck compares the policy rules' dependency summaries (schema v6)
// with a recompute from the edges. The directory of a file is path.Dir of
// its path, which SQL cannot compute, so this check is Go rather than one of
// the SQL invariants above. Summaries the rules do not read (a write pending
// in file_rollup_dirty, or no published run) are not compared.
func depSummaryCheck(ctx context.Context, db *store.DB) check {
	const name = "stale dependency summaries"
	var runID int64
	err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return check{Name: name, Status: "ok", Detail: "no published run"}
	}
	if err != nil {
		return check{Name: name, Status: "fail", Detail: err.Error()}
	}
	diff, inUse, err := registry.New(db).VerifyDependencySummaries(ctx, runID)
	if err != nil {
		return check{Name: name, Status: "fail", Detail: err.Error()}
	}
	if !inUse {
		return check{Name: name, Status: "ok",
			Detail: "not in use until the next 'graphlume index' or 'graphlume resolve' sums them; the policy rules read the edges meanwhile"}
	}
	if len(diff) == 0 {
		return check{Name: name, Status: "ok", Detail: "none"}
	}
	return check{
		Name:     name,
		Status:   "fail",
		Detail:   fmt.Sprintf("%d found — dep_dir_edges, dep_symbol_fanout or dep_file_out rows that disagree with the edges they sum", len(diff)),
		Impact:   "policy check (acyclic_packages, no_new_cycles, max_out_degree, forbid_edge) may report dependencies the index no longer holds, or miss ones it does",
		Remedy:   "run 'graphlume resolve' — it sums them again; report it if the count survives",
		Examples: diff[:min(3, len(diff))],
	}
}

// queryExamples returns up to a few locations for a failing invariant.
//
// Errors are swallowed on purpose: an example is a convenience, and a
// diagnostic command that fails while explaining a failure helps nobody.
func queryExamples(ctx context.Context, db *sql.DB, query string) []string {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() && len(out) < 3 {
		var s string
		if err := rows.Scan(&s); err != nil {
			return out
		}
		out = append(out, s)
	}
	return out
}

// renderChecks writes doctor's findings, and the precision report when one was
// requested (prec is nil otherwise).
//
// One JSON document, not two. `--json` must not emit the precision report and
// the checks as separate top-level objects on the same stream, which no JSON
// parser accepts — so the report could not actually be gated on in CI, which
// is the only reason to emit it as JSON at all.
// renderChecks prints checks and fails when any check failed.
func renderChecks(cmd *cobra.Command, g *Global, checks []check, prec *precisionReport) error {
	if err := writeChecks(cmd, g, checks, prec, nil); err != nil {
		return err
	}
	// Failing checks are invariant violations. The precision measurement is
	// deliberately not part of this: see the note above precisionTier.
	if failed := countStatus(checks, "fail"); failed > 0 {
		return fmt.Errorf("%d check(s) failed", failed)
	}
	return nil
}

// exampleLine is one example under a check. noteLines ends a cut list with
// "and N more; list them with: ...", a sentence rather than a location:
// prefixing it with "at" printed "at and 28 more".
func exampleLine(ex string) string {
	if strings.HasPrefix(ex, "and ") {
		return "… " + ex
	}
	return "at " + ex
}

// writeChecks prints checks as text, or as JSON with extra's keys added.
func writeChecks(cmd *cobra.Command, g *Global, checks []check, prec *precisionReport, extra map[string]any) error {
	if g.JSON {
		doc := map[string]any{"checks": checks, "failed": countStatus(checks, "fail"), "degraded": countStatus(checks, "warn")}
		for k, v := range extra {
			doc[k] = v
		}
		if prec != nil {
			doc["resolution_precision"] = prec
		}
		if err := emitJSON(cmd.OutOrStdout(), doc); err != nil {
			return err
		}
	} else {
		ui := NewUI(cmd.OutOrStdout())
		if ui.color {
			// One aligned row per check with the marks every command uses
			// (✔ ⚠ ✘); colour goes to what needs attention, and a blank line
			// only after a check that has more to say.
			out := cmd.OutOrStdout()
			nameW := 0
			for _, c := range checks {
				if n := visibleWidth(c.Name); n > nameW {
					nameW = n
				}
			}
			var warns, fails int
			for i, c := range checks {
				mark, detail := ansiGreen+"✔"+ansiReset, c.Detail
				switch c.Status {
				case "warn":
					warns++
					mark, detail = ansiYellow+"⚠"+ansiReset, ansiYellow+c.Detail+ansiReset
				case "fail":
					fails++
					mark, detail = ansiRed+"✘"+ansiReset, ansiRed+c.Detail+ansiReset
				}
				fmt.Fprintf(out, "%s %s %s\n", mark, alignText(ansiBold+c.Name+ansiReset, nameW+2), detail)
				more := len(c.Examples) > 0 || c.Impact != "" || c.Remedy != ""
				for _, ex := range c.Examples {
					fmt.Fprintf(out, "    %s%s%s\n", ansiDim, exampleLine(ex), ansiReset)
				}
				if c.Impact != "" {
					fmt.Fprintf(out, "    %smeans: %s%s\n", ansiDim, c.Impact, ansiReset)
				}
				if c.Remedy != "" {
					ui.ActionHint("Remedy", c.Remedy)
				}
				if more && i < len(checks)-1 {
					fmt.Fprintln(out)
				}
			}
			fmt.Fprintln(out)
			switch {
			case fails > 0:
				ui.Error("%d of %d checks failed%s", fails, len(checks), plusWarnings(warns))
			case warns > 0:
				ui.Warn("%d of %d checks need attention", warns, len(checks))
			default:
				ui.Success("All %d checks passed", len(checks))
			}
		} else {
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			for _, c := range checks {
				mark := "ok  "
				switch c.Status {
				case "warn":
					mark = "warn"
				case "fail":
					mark = "FAIL"
				}
				_, _ = fmt.Fprintf(w, "[%s]\t%s\t%s\n", mark, c.Name, c.Detail)
				for _, ex := range c.Examples {
					_, _ = fmt.Fprintf(w, "\t\t  %s\n", exampleLine(ex))
				}
				if c.Impact != "" {
					_, _ = fmt.Fprintf(w, "\t\t  means: %s\n", c.Impact)
				}
				if c.Remedy != "" {
					_, _ = fmt.Fprintf(w, "\t\t  do:    %s\n", c.Remedy)
				}
			}
			if err := w.Flush(); err != nil {
				return err
			}
			warns, fails := countStatus(checks, "warn"), countStatus(checks, "fail")
			out := cmd.OutOrStdout()
			switch {
			case fails > 0:
				fmt.Fprintf(out, "\n%d of %d checks failed%s.\n", fails, len(checks), plusWarnings(warns))
			case warns > 0:
				fmt.Fprintf(out, "\n%d of %d checks need attention.\n", warns, len(checks))
			default:
				fmt.Fprintf(out, "\nAll %d checks passed.\n", len(checks))
			}
		}
		if prec != nil {
			if err := renderPrecision(cmd.OutOrStdout(), prec); err != nil {
				return err
			}
		}
	}
	return nil
}

func plusWarnings(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", %d more need attention", n)
}

// stateValue colours an index state at a terminal: READY green, DEGRADED or
// STALE yellow, anything else (ABSENT, EMPTY, CORRUPT) red.
func stateValue(w io.Writer, state string) string {
	if !colorSupported(w) {
		return state
	}
	switch state {
	case "READY":
		return ansiBold + ansiGreen + state + ansiReset
	case "DEGRADED", "STALE", "PARTIAL":
		return ansiBold + ansiYellow + state + ansiReset
	}
	return ansiBold + ansiRed + state + ansiReset
}

// warnValue colours a value that needs attention yellow at a terminal.
func warnValue(w io.Writer, s string) string {
	if !colorSupported(w) {
		return s
	}
	return ansiYellow + s + ansiReset
}

// ---------------------------------------------------------------- migrate

func newMigrateCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:         "migrate",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Bring an existing index schema up to date with this build",
		Long: `Applies any unapplied schema migrations to the project's index database.
Safe and idempotent; does not rebuild or clear existing indexed data.

With --check, nothing is changed: the pending migrations are listed and the
exit code is 1 when there are any.

With --down --to N, the schema is stepped back to version N by undoing the
newest migrations first. A migration with no down step cannot be crossed: the
command then changes nothing and says which one stops it. See
docs/compatibility.md for which builds read which schema versions.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			check, _ := cmd.Flags().GetBool("check")
			down, _ := cmd.Flags().GetBool("down")
			if down && !cmd.Flags().Changed("to") {
				return fmt.Errorf("--down needs --to N, the schema version to step back to")
			}
			if !down && cmd.Flags().Changed("to") {
				return fmt.Errorf("--to only goes with --down")
			}
			dbPath := g.DBPath()
			if _, err := os.Stat(dbPath); os.IsNotExist(err) {
				return errNoIndex(dbPath)
			}
			unlock, err := lockIndex(ctx, dbPath)
			if err != nil {
				return err
			}
			defer unlock()
			db, err := store.Open(ctx, store.Options{Path: dbPath})
			if err != nil {
				return fmt.Errorf("open index: %w", err)
			}
			defer func() { _ = db.Close() }()

			// Judged before anything changes: an index every other command
			// refuses is not upgraded only to be refused again.
			legacy := false
			if !check && !down && trustGated(ctx, dbPath) {
				v, why, err := assessIndex(ctx, db, dbPath)
				if err != nil {
					return err
				}
				if v == trustForeign {
					return &untrustedIndexError{Path: dbPath, Why: why}
				}
				legacy = v == trustLegacy
			}

			before, err := store.SchemaVersion(ctx, db.DB)
			if err != nil {
				return err
			}
			latest, err := store.LatestVersion()
			if err != nil {
				return err
			}
			if check {
				return softenGate(cmd, reportPendingMigrations(cmd.OutOrStdout(), before))
			}
			if down {
				to, _ := cmd.Flags().GetInt("to")
				losses, err := store.DownLosses(ctx, db.DB, to)
				if err != nil {
					return fmt.Errorf("step schema back: %w", err)
				}
				for _, l := range losses {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: stepping back drops data a re-index does not rebuild: %s\n", l)
				}
				reverted, err := store.MigrateDown(ctx, db.DB, to)
				if err != nil {
					return fmt.Errorf("step schema back: %w", err)
				}
				if len(reverted) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "index is at schema v%d; nothing to step back to v%d\n", before, to)
					return nil
				}
				fmt.Fprintf(cmd.OutOrStdout(), "stepped index schema back to v%d (reverted migrations: %v)\n", to, reverted)
				return nil
			}
			keepCopy := ""
			if before < latest {
				if err := checkMigrateSpace(dbPath); err != nil {
					return err
				}
				if keepCopy, err = backupBeforeMigrate(ctx, db, dbPath, before); err != nil {
					return err
				}
			}

			stopMigrate := busy(cmd.OutOrStdout(), g, "Applying schema migrations")
			applied, err := store.Migrate(ctx, db.DB, time.Now().Unix)
			stopMigrate()
			if err != nil {
				return fmt.Errorf("apply schema: %w", err)
			}
			version, err := store.SchemaVersion(ctx, db.DB)
			if err != nil {
				return err
			}
			if legacy {
				if err := admitLegacyIndex(ctx, dbPath); err != nil {
					return &untrustedIndexError{Path: dbPath, Why: failedLegacyChecks(err)}
				}
			}
			// A successful run lets the copies of earlier runs go; this
			// run's own copy stays until the next one.
			pruneOldPreCopies(dbPath, keepCopy)
			if len(applied) == 0 {
				if ui := NewUI(cmd.OutOrStdout()); ui.color {
					ui.Success("The index is already at the latest schema, v%d", version)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "index is already at latest schema version v%d\n", version)
				}
			} else {
				if ui := NewUI(cmd.OutOrStdout()); ui.color {
					ui.Success("Upgraded the index schema to v%d (applied migrations: %v)", version, applied)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "upgraded index schema to v%d (applied migrations: %v)\n", version, applied)
				}
			}
			reg := registry.New(db)
			if run, err := reg.CurrentRun(ctx); err == nil {
				if n, err := reg.PruneImpossibleEdges(ctx, run.ID); err == nil && n > 0 {
					reg.MarkMutated(ctx, run.ID)
					fmt.Fprintf(cmd.OutOrStdout(), "pruned %d impossible edge(s) from earlier index schema\n", n)
				}
			}
			return nil
		},
	}
	cmd.Flags().Bool("check", false, "list the pending migrations without applying them; exit 1 if there are any")
	cmd.Flags().Bool("down", false, "step the schema back (undo migrations, newest first) to the version given by --to")
	cmd.Flags().Int("to", 0, "with --down: the schema version to step back to")
	addFailOnCheck(cmd, "check", "pending")
	return cmd
}

// reportPendingMigrations prints the embedded migrations newer than the
// index's schema version and returns an error (exit 1) when there are any.
func reportPendingMigrations(w io.Writer, have int) error {
	all, err := store.LoadMigrations()
	if err != nil {
		return err
	}
	var pending []store.Migration
	for _, m := range all {
		if m.Version > have {
			pending = append(pending, m)
		}
	}
	if len(pending) == 0 {
		fmt.Fprintf(w, "no pending migrations; the index is at schema v%d\n", have)
		return nil
	}
	fmt.Fprintf(w, "%d pending migration(s); the index is at schema v%d:\n", len(pending), have)
	for _, m := range pending {
		fmt.Fprintf(w, "  v%d %s\n", m.Version, m.Name)
	}
	return exitVerdict(fmt.Errorf("%d pending migration(s); run 'graphlume migrate'", len(pending)))
}

// maxStatusChangedListed bounds the changed files status names.
const maxStatusChangedListed = 10

// statusChangedList names the changed files status holds, with how many more.
func statusChangedList(st statusReport) string {
	s := strings.Join(st.ChangedFiles, ", ")
	if more := st.ChangedSinceIndex - len(st.ChangedFiles); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// statusFreshness is the word an MCP answer from this index would open its
// provenance with (see internal/mcp/diskstate.go): current when the files on
// disk match the index, uncommitted edits included, stale when they do not,
// unknown when the comparison did not finish.
func statusFreshness(st statusReport) string {
	switch {
	case st.ChangedSinceIndex < 0:
		return devmcp.FreshnessUnknown
	case st.ChangedSinceIndex > 0:
		return devmcp.FreshnessStale
	}
	return devmcp.FreshnessCurrent
}

// changedSinceIndexFn is the working-tree comparison status runs; a variable
// so a test can stand in a walk that does not finish.
var changedSinceIndexFn = changedSinceIndex

// statusWalkBudget is how long status waits for that comparison. It walks the
// whole tree (1.3 s on a 32,626-file repository), so status starts it first
// and reports "not measured" rather than wait longer than this.
var statusWalkBudget = 1500 * time.Millisecond

// changedSince is what status's comparison of the files on disk with the
// index found: the files that differ, or ok false when it could not tell.
type changedSince struct {
	files []string
	ok    bool
}

// startChangedSinceIndex starts the comparison and returns the function that
// collects it; ok is false when it failed or ran past the budget.
func startChangedSinceIndex(ctx context.Context, g *Global, db *store.DB, runID int64) func() changedSince {
	wctx, cancel := context.WithCancel(ctx)
	ch := make(chan changedSince, 1)
	start := time.Now()
	go func() {
		files, ok := changedSinceIndexFn(wctx, g, db, runID)
		ch <- changedSince{files, ok}
	}()
	return func() changedSince {
		defer cancel()
		t := time.NewTimer(max(statusWalkBudget-time.Since(start), 0))
		defer t.Stop()
		select {
		case c := <-ch:
			return c
		case <-t.C:
			return changedSince{}
		}
	}
}

// changedSinceIndex lists the files on disk whose content differs from the
// index's, uncommitted edits included, as the MCP answers' freshness counts
// them (compareDisk): files GraphLume does not index never count, nor does
// an upgrade alone.
func changedSinceIndex(ctx context.Context, g *Global, db *store.DB, runID int64) ([]string, bool) {
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil || run.ID != runID {
		return nil, false
	}
	walker, err := fs.NewWalker(g.Config().RepoRoot, g.Config())
	if err != nil {
		return nil, false
	}
	changed, _, err := compareDisk(ctx, reg, run, walker)
	if err != nil {
		return nil, false
	}
	return changed, true
}

// networkTrustCheck reports how GraphLume's own downloads reach the network:
// the proxy a registry request goes through (credentials removed) and the
// certificate roots it trusts. It makes no request.
func networkTrustCheck() check {
	_, roots, err := download.RootCAs()
	if err != nil {
		return check{Name: "network trust", Status: "fail", Detail: err.Error(),
			Remedy: "point " + download.CAFileEnv + " at a readable PEM file of CA certificates, or unset it"}
	}
	return check{Name: "network trust", Status: "ok",
		Detail: fmt.Sprintf("proxy for https://registry.npmjs.org: %s; trusted roots: %s",
			download.ProxyReport("https://registry.npmjs.org/"), roots)}
}

// offlineCheck answers U-12: can this machine index with full compiler proof
// and no network, and if not, what is missing.
func offlineCheck(gaps []indexer.SetupItem, platform, shipped string) check {
	c := check{Name: "offline proof"}
	if len(gaps) == 0 {
		c.Status = "ok"
		c.Detail = "yes: every detected language can be compiler-proven here with no network"
		if shipped != "" {
			c.Detail += " (full edition toolchains in " + shipped + ")"
		}
		return c
	}
	c.Status = "warn"
	c.Detail = fmt.Sprintf("no: %d %s missing for compiler proof with no network", len(gaps), plural(len(gaps), "thing is", "things are"))
	for _, it := range gaps {
		what := it.Missing
		if what == "" {
			what = it.Question
		}
		line := it.Language + ": " + what
		if m := strings.TrimSpace(it.Manual); m != "" {
			line += " (" + m + ")"
		}
		c.Examples = append(c.Examples, line)
	}
	c.Impact = "those languages are indexed with graded edges, not compiler-proven ones, until what is listed is here"
	// A pack carries indexers and Node only; a container or a build is
	// done as its own line says, and a full edition is not offered twice.
	c.Remedy = "do what each line above says"
	for _, it := range gaps {
		if it.Kind == indexer.SetupIndexer || it.Kind == indexer.SetupManagedNode {
			c.Remedy = "on a connected machine run graphlume indexers bundle --platform " + platform +
				" --out pack.tar.gz, copy it here and run graphlume indexers install --from pack.tar.gz"
			if shipped == "" {
				c.Remedy += "; or install the full edition (install.sh --full)"
			}
			break
		}
	}
	return c
}

// shippedToolchainsCheck re-hashes a full edition's toolchains folder
// against the marker written when the edition was built.
func shippedToolchainsCheck(root string) check {
	c := check{Name: "shipped toolchains"}
	bad, err := indexer.VerifyShippedToolchains(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		c.Status = "fail"
		c.Detail = "the full edition's toolchains in " + root + " cannot be verified: " + err.Error()
		c.Impact = "what GraphLume runs from that folder may not be the pinned releases"
		c.Remedy = "reinstall the full edition"
		return c
	}
	if err != nil {
		c.Status = "warn"
		c.Detail = "no full-edition toolchains beside this binary (" + root + ")"
		c.Remedy = "the full edition ships them; the lean one installs them into your cache with graphlume indexers install"
		return c
	}
	if len(bad) > 0 {
		c.Status = "fail"
		c.Detail = fmt.Sprintf("%d %s in %s differ from what the edition shipped", len(bad), plural(len(bad), "file", "files"), root)
		c.Examples = bad
		c.Impact = "GraphLume still uses a toolchain whose files are present at their size; a changed one may not be the pinned release"
		c.Remedy = "reinstall the full edition"
		return c
	}
	m, _ := os.ReadFile(filepath.Join(root, indexer.ShippedMarker)) //nolint:gosec // the marker just verified
	n := strings.Count(string(m), `"path"`)
	c.Status = "ok"
	c.Detail = fmt.Sprintf("%d %s in %s match their recorded SHA-256", n, plural(n, "file", "files"), root)
	return c
}

// stagedFilesCheck reports files a compiler pass that died left in the
// repository: Vue and notebook mirrors, pyrightconfig.json files.
func stagedFilesCheck(root string) check {
	s, err := pipeline.SweepStaged(root, false)
	switch {
	case errors.Is(err, pipeline.ErrPassRunning):
		return check{Name: "staged files", Status: "ok", Detail: "a compiler pass is running; its files are in use"}
	case err != nil:
		return check{Name: "staged files", Status: "warn", Detail: err.Error()}
	case s.Staged > 0:
		return check{Name: "staged files", Status: "warn",
			Detail: fmt.Sprintf("%d file(s) an interrupted compiler pass wrote are still in the repository", s.Staged),
			Remedy: "run `graphlume indexers fix --safe`, or any resolve, to remove the ones still exactly as GraphLume wrote them"}
	}
	return check{Name: "staged files", Status: "ok", Detail: "none left behind"}
}

// checkStatusStale is the --fail-if-stale gate: it answers 1 (verdict) when
// the index cannot be trusted to match the tree. spec is "head" (behind HEAD
// only) or a duration that the last index must also be younger than.
func checkStatusStale(ctx context.Context, g *Global, st statusReport, spec string) error {
	var maxAge time.Duration
	if spec != "head" {
		d, err := time.ParseDuration(spec)
		if err != nil || d <= 0 {
			return exitUsage(fmt.Errorf("%w: --fail-if-stale: %q is not a positive duration such as 24h", errInvalidArgument, spec))
		}
		maxAge = d
	}
	stale := func(why string) error {
		return &ExitCodeError{Code: 1, Err: fmt.Errorf("index is stale: %s", why)}
	}
	switch st.IndexStatus {
	case "absent", "empty", "outdated", "newer", "untrusted":
		return stale("index is " + st.IndexStatus)
	}
	if head := headRevision(ctx, g.Config().RepoRoot); head != "" && st.GitRevision != head {
		return stale("index was built at " + shortRevision(st.GitRevision) + ", HEAD is " + shortRevision(head))
	}
	if st.ChangedSinceIndex > 0 {
		return stale(fmt.Sprintf("%d %s changed on disk since the last index (%s)",
			st.ChangedSinceIndex, plural(st.ChangedSinceIndex, "file has", "files have"), statusChangedList(st)))
	}
	if maxAge > 0 {
		at, err := time.Parse(time.RFC3339, st.LastIndexed)
		if err != nil {
			return stale("no index time recorded")
		}
		if age := time.Since(at); age > maxAge {
			return stale(fmt.Sprintf("last indexed %s ago, limit %s", age.Round(time.Second), maxAge))
		}
	}
	return nil
}

// dataDumpRemedy is what doctor suggests when only data or migration dumps
// stopped on a parse limit.
const dataDumpRemedy = "exclude database migration dumps with .graphlumeignore or index.exclude in .graphlume.yml; " +
	"the parse limits cannot be raised, so a dump that reaches them is excluded or split"
