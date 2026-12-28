package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type handoffArgs struct {
	Base   string `json:"base,omitempty" jsonschema:"Git revision to compare the working tree against. Default: the revision the index was built at, so changed lines map onto indexed definitions; HEAD when the index has none. A revision git cannot resolve is refused."`
	Budget int    `json:"budget,omitempty" jsonschema:"Estimated token budget (bytes/4) for the capsule text, 100 to 20000. Default 1500. Every emitted byte counts."`
	Goal   string `json:"goal,omitempty" jsonschema:"Optional short description of the session goal to include in the capsule header."`
	FromPR string `json:"from_pr,omitempty" jsonschema:"Render a task brief instead of a capsule: a pull request number (diffed against refs/pull/<n>/head, which must be fetched) or 'diff' for the working tree's diff."`
	Client string `json:"client,omitempty" jsonschema:"Target client format of the brief: claude-code (default), cursor or codex. Only with from_pr."`
}

// Line mapping states of a handoff capsule.
const (
	// mappingAligned: the diff's old side is the revision the index was
	// built at, so its line numbers are the index's line numbers.
	mappingAligned = "aligned"
	// mappingWorkingTree: the index already holds the working tree's
	// content of some changed files (serve's check-edits, watch, or an
	// index run over uncommitted edits), so those are mapped on the diff's
	// new side; the rest on its old side. Definitions removed from those
	// files are no longer in the index.
	mappingWorkingTree = "aligned_to_working_tree"
	// mappingUnaligned: the diff is against some other revision, or the
	// index holds every changed file in a version that is neither the base's
	// nor the working tree's. Its line numbers say nothing about where
	// indexed definitions are, so nothing is mapped onto them and only files
	// are listed.
	mappingUnaligned = "line_mapping_unaligned"
	// mappingUnavailable: there is no diff to map (no repository, or git
	// failed).
	mappingUnavailable = "unavailable"
)

// Handoff budget bounds, in estimated tokens.
const (
	// HandoffDefaultBudget is the capsule budget when none is passed. 800
	// was below what the headings and caveats alone take on a large
	// repository, which left every list empty.
	HandoffDefaultBudget = 1500
	handoffMinBudget     = 100
	handoffMaxBudget     = 20000
	// handoffMaxLookups bounds the changed definitions whose callers and
	// tests are looked up: each is a graph traversal.
	handoffMaxLookups = 12
	// handoffMaxHashBytes bounds a working-tree file read to compare it
	// with the index; the indexer skips larger files anyway.
	handoffMaxHashBytes = 8 << 20
	// handoffMaxGoalBytes bounds the goal kept in the capsule; the text
	// shows at most an eighth of the budget of it.
	handoffMaxGoalBytes = 2000
)

// defaultHandoffGitBudget bounds handoff's git reads (rev-parse, status, diff
// and the base blobs) together. It bounds nothing else: the index reads that
// follow run under the call's own deadline. A server starts with it
// (Server.handoffGitBudget); Deps.HandoffGitBudget replaces it for one server.
var defaultHandoffGitBudget = 5 * time.Second

// HandoffSymbol is one indexed definition the working tree changed.
type HandoffSymbol struct {
	Name       string `json:"name"`
	File       string `json:"file"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	Change     string `json:"change"` // "modified" | "deleted"
	Confidence string `json:"confidence"`
}

// HandoffCaller is a definition that calls a changed one.
type HandoffCaller struct {
	Name       string `json:"name"`
	File       string `json:"file"`
	Line       int    `json:"line"`
	Confidence string `json:"confidence"`
	// Of is the changed definition it calls.
	Of string `json:"of"`
}

// HandoffCapsule is the deterministic structured session handoff, in the
// structured result under `handoff`; the text summary is rendered from it.
type HandoffCapsule struct {
	BaseRef    string `json:"base_ref"`
	HeadRef    string `json:"head_ref,omitempty"`
	BuiltAtSHA string `json:"built_at_sha,omitempty"`
	Goal       string `json:"goal,omitempty"`
	IndexStale bool   `json:"index_stale"`
	// LineMapping is aligned, aligned_to_working_tree, line_mapping_unaligned
	// or unavailable.
	LineMapping string   `json:"line_mapping"`
	Caveats     []string `json:"caveats,omitempty"`

	// ChangedSymbols are the indexed definitions the diff touches, deleted
	// ones first: a deleted definition's callers are the largest risk.
	// Mapped only when LineMapping is aligned or aligned_to_working_tree.
	ChangedSymbols []HandoffSymbol `json:"changed_symbols"`
	// ChangedFiles lists every file the diff touches, with how ("modified",
	// "deleted", "added", "renamed from X").
	ChangedFiles []string `json:"changed_files"`
	// UnindexedChanges are changes no indexed definition covers: new files,
	// untracked files, lines outside any definition.
	UnindexedChanges []string        `json:"unindexed_changes"`
	ExactCallers     []HandoffCaller `json:"exact_callers"`
	InferredCallers  []HandoffCaller `json:"inferred_callers"`
	// RecommendedTests are in the order the tests capability ranked them,
	// strongest signal first.
	RecommendedTests []string `json:"recommended_tests"`
	// Unresolved names the sections that found nothing because nothing could
	// be looked up, as opposed to looking and finding none.
	Unresolved []string `json:"unresolved,omitempty"`

	// LastFailure is the last command's kept output, when it reports a
	// failure, and AgentNotes the notes about the changed files and the
	// newest others.
	LastFailure *HandoffOutput `json:"last_failure,omitempty"`
	AgentNotes  []HandoffNote  `json:"agent_notes,omitempty"`

	// TruncatedCounts is, per section, how many entries the budget left out
	// of the text. The lists above are complete.
	TruncatedCounts map[string]int `json:"truncated_counts,omitempty"`
	BudgetTokens    int            `json:"budget_tokens"`
	EstimatedTokens int            `json:"estimated_tokens"`

	// Stable is the part of the capsule that holds across a session: the
	// files not to open in full and the hotspots among the changed files.
	// It is rendered first, so the capsule's text starts with a stable
	// prefix.
	Stable *StableContext `json:"stable_context,omitempty"`

	// touched is every path the diff names, old and new.
	touched []string
	// removedUnmapped: lines were removed from a file the index holds as
	// edited, so a removed definition cannot be named.
	removedUnmapped bool
	// unmappedFiles: some changed files are held in the index in a version
	// that is neither the base's nor the working tree's, so their changed
	// definitions cannot be named.
	unmappedFiles bool
	// statusFailed: git status did not answer, so untracked files are unknown.
	statusFailed bool
	// gitFailure is what a failed git read left out, for the first line.
	gitFailure string
	// behind is how many changed files the index holds in a version other
	// than the working tree's: re-indexing them would change the answer.
	behind int
}

func (s *Server) registerHandoff(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "handoff",
		Description: toolDescriptions()["handoff"],
	}, s.buildHandoff)
}

// ------------------------------------------------------------------ diff

type diffHunk struct {
	OldStart, OldCount int
	NewStart, NewCount int
}

// fileDiff is one file of a unified diff. OldPath is "" for an added file
// and NewPath "" for a deleted one.
type fileDiff struct {
	OldPath, NewPath string
	Hunks            []diffHunk
}

func (f fileDiff) deleted() bool { return f.NewPath == "" && f.OldPath != "" }
func (f fileDiff) added() bool   { return f.OldPath == "" && f.NewPath != "" }
func (f fileDiff) renamed() bool {
	return f.OldPath != "" && f.NewPath != "" && f.OldPath != f.NewPath
}

var hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// diffPath reads the path of a ---/+++ line: "" for /dev/null, and the
// prefix and any C-style quoting removed.
func diffPath(raw, prefix string) string {
	raw = strings.TrimRight(raw, "\t")
	if raw == "/dev/null" {
		return ""
	}
	if strings.HasPrefix(raw, `"`) {
		if uq, err := strconv.Unquote(raw); err == nil {
			raw = uq
		}
	}
	return filepath.ToSlash(strings.TrimPrefix(raw, prefix))
}

// parseUnifiedDiff reads `git diff -M --unified=0` output into files. Old
// and new paths are kept apart, so a deleted file keeps the path its
// definitions are indexed under, and a rename is old path -> new path.
//
// A file's headers all come before its first hunk. Once a hunk starts, every
// line up to the next "diff --git" is content: a removed "-- comment" (SQL,
// Lua, Haskell) is emitted as "--- comment" and an added "++ x" as "+++ x",
// and neither may be read as a path. No content line starts with "diff " or
// "@@ " (each starts with '-', '+', ' ' or '\'), so those two still parse.
func parseUnifiedDiff(text string) []fileDiff {
	var out []fileDiff
	cur := -1
	inHunk := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			out = append(out, fileDiff{})
			cur = len(out) - 1
			inHunk = false
			// Paths come from the lines below; this header is ambiguous when
			// a path holds a space.
		case cur < 0:
			continue
		case inHunk && !strings.HasPrefix(line, "@@ "):
			continue
		case strings.HasPrefix(line, "rename from "):
			out[cur].OldPath = filepath.ToSlash(strings.TrimPrefix(line, "rename from "))
		case strings.HasPrefix(line, "rename to "):
			out[cur].NewPath = filepath.ToSlash(strings.TrimPrefix(line, "rename to "))
		case strings.HasPrefix(line, "--- "):
			out[cur].OldPath = diffPath(strings.TrimPrefix(line, "--- "), "a/")
		case strings.HasPrefix(line, "+++ "):
			out[cur].NewPath = diffPath(strings.TrimPrefix(line, "+++ "), "b/")
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
			m := hunkHeaderRe.FindStringSubmatch(line)
			if len(m) < 5 {
				continue
			}
			h := diffHunk{OldCount: 1, NewCount: 1}
			h.OldStart, _ = strconv.Atoi(m[1])
			if m[2] != "" {
				h.OldCount, _ = strconv.Atoi(m[2])
			}
			h.NewStart, _ = strconv.Atoi(m[3])
			if m[4] != "" {
				h.NewCount, _ = strconv.Atoi(m[4])
			}
			out[cur].Hunks = append(out[cur].Hunks, h)
		}
	}
	// A mode-only change has neither ---/+++ nor rename lines.
	kept := out[:0]
	for _, f := range out {
		if f.OldPath != "" || f.NewPath != "" {
			kept = append(kept, f)
		}
	}
	return kept
}

// ------------------------------------------------------------------ build

// handoffGit is the git reads buildHandoff makes, a value so a test can
// replace them.
type handoffGit struct {
	revParse func(ctx context.Context, root, rev string) (string, error)
	diff     func(ctx context.Context, root, base string) ([]byte, error)
	status   func(ctx context.Context, root string) ([]acquiregit.StatusEntry, []byte, error)
	// baseHashes returns, per path rev holds, the content hashes (as the
	// index computes them) its committed bytes may have on disk.
	baseHashes func(ctx context.Context, root, rev string, paths []string) (map[string][]string, error)
	// worktreeHashes returns, per path, the content hash of the file as it
	// is on disk now. nil: never compared.
	worktreeHashes func(root string, paths []string) map[string]string
}

var realHandoffGit = handoffGit{
	revParse:       acquiregit.RevParse,
	diff:           acquiregit.WorkingTreeDiff,
	status:         acquiregit.WorkingTreeStatus,
	baseHashes:     gitBaseHashes,
	worktreeHashes: diskHashes,
}

// diskHashes hashes each path's bytes on disk the way the index does. Only
// regular files under root are read; one that cannot be read is left out.
//
// A symlink is left out too, even one that stays inside root: the walk records
// a link without reading it, so the bytes behind one are never what the index
// holds. Lstat, because os.Root follows a link that stays inside.
func diskHashes(root string, paths []string) map[string]string {
	out := make(map[string]string, len(paths))
	for _, p := range paths {
		if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p))); err != nil || !info.Mode().IsRegular() {
			continue
		}
		b, _, err := security.ReadFileContained(root, p, security.WithMaxBytes(handoffMaxHashBytes))
		if err == nil {
			out[p] = fs.HashBytes(b)
		}
	}
	return out
}

// gitBaseHashes reads each path at rev and returns its content hash
// candidates.
func gitBaseHashes(ctx context.Context, root, rev string, paths []string) (map[string][]string, error) {
	blobs, err := acquiregit.BlobsAt(ctx, root, rev, paths)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(blobs))
	for p, b := range blobs {
		out[p] = contentHashCandidates(b)
	}
	return out, nil
}

// contentHashCandidates is the content hash of a committed blob as checked
// out: its bytes as stored and, when it has line ends, with CRLF line ends
// (core.autocrlf), so a clean Windows checkout still matches.
func contentHashCandidates(blob []byte) []string {
	out := []string{fs.HashBytes(blob)}
	if bytes.IndexByte(blob, '\n') >= 0 {
		crlf := bytes.ReplaceAll(bytes.ReplaceAll(blob, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
		if h := fs.HashBytes(crlf); h != out[0] {
			out = append(out, h)
		}
	}
	return out
}

func (s *Server) buildHandoff(ctx context.Context, call *sdk.CallToolRequest, args handoffArgs) (*sdk.CallToolResult, *Response, error) {
	return s.buildHandoffWith(ctx, call, args, realHandoffGit)
}

func (s *Server) buildHandoffWith(ctx context.Context, call *sdk.CallToolRequest, args handoffArgs, g handoffGit) (*sdk.CallToolResult, *Response, error) {
	budget := args.Budget
	switch {
	case budget == 0:
		budget = HandoffDefaultBudget
	case budget < handoffMinBudget || budget > handoffMaxBudget:
		return failWith("invalid_argument", fmt.Sprintf("Pass budget from %d to %d.", handoffMinBudget, handoffMaxBudget),
			"budget %d is out of range", budget)
	}
	base := strings.TrimSpace(args.Base)
	if strings.HasPrefix(base, "-") {
		return failWith("invalid_argument", "Pass base as a revision, not an option.", "base %q starts with '-'", base)
	}

	brief, bad := parseBriefArgs(&args, &base)
	if bad != "" {
		return failWith("invalid_argument", bad, "from_pr or client is invalid")
	}

	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, call, err)
	}
	// Read alongside the diff: which changed files a sibling worktree edits.
	siblings := s.startSiblingCheck(ctx)
	run, err := s.deps.Registry.CurrentRun(ctx)
	if err != nil {
		return failFrom(err, "read the committed index: %v", err)
	}

	c := HandoffCapsule{
		Goal:             truncateUTF8(strings.TrimSpace(args.Goal), handoffMaxGoalBytes),
		BuiltAtSHA:       run.GitRevision,
		LineMapping:      mappingUnavailable,
		ChangedSymbols:   []HandoffSymbol{},
		ChangedFiles:     []string{},
		UnindexedChanges: []string{},
		ExactCallers:     []HandoffCaller{},
		InferredCallers:  []HandoffCaller{},
		RecommendedTests: []string{},
		TruncatedCounts:  map[string]int{},
		BudgetTokens:     budget,
	}
	if run.ParseFailures > 0 {
		c.Caveats = append(c.Caveats, fmt.Sprintf("The index has %d parse failure(s); definitions in those files are missing.", run.ParseFailures))
	}
	if run.IndexState == model.IndexStatePartial {
		c.Caveats = append(c.Caveats, "The index is partial; some files are not in it.")
	}

	repoRoot := s.deps.Config.RepoRoot
	// The hotspot ranking below reads git history; start it now, so it runs
	// while the diff is read instead of after it. The later call joins the
	// same ranking through the cache, which keeps it per HEAD.
	if repoRoot != "" && s.deps.History != nil {
		go func() { _, _, _ = s.rankHotspots(context.WithoutCancel(ctx), runID, time.Nanosecond) }()
	}
	var lookups []model.Symbol
	if repoRoot == "" {
		c.Caveats = append(c.Caveats, "No repository root is configured, so there is no diff to hand off.")
	} else {
		lookups, err = s.handoffDiff(ctx, runID, repoRoot, base, &c, g)
		var bad errUnresolvableBase
		if errors.As(err, &bad) {
			return failEcho("invalid_argument", "Pass base as a branch, tag or commit this repository has, or leave it out.",
				"base %q is not a revision in this repository"+errEvidenceTail, bad.err.Error(), bad.base)
		}
		if err != nil {
			return failFrom(err, "%v", err)
		}
	}
	s.handoffCallersAndTests(ctx, runID, lookups, &c)
	c.Unresolved = unresolvedSections(&c)
	c.LastFailure = s.handoffFailure(time.Now())
	c.AgentNotes = s.handoffNotes(ctx, runID, c.touched)
	// handoff does not run the edit check (answersBeforeRefresh), so say
	// when the index is behind the working tree and what catches it up.
	if c.behind > 0 && s.deps.Refresher != nil {
		c.Caveats = append(c.Caveats, fmt.Sprintf("The index does not hold the working tree's content of %d changed "+
			"file(s) yet, and handoff does not wait for them to be re-indexed, so it maps them as the index holds "+
			"them (see the line mapping). Other tools re-index them before they answer.", c.behind))
	}

	// The files not to open in full and the hotspots among the changed
	// files: the part of the capsule that holds across a session, laid out
	// first so it stays a stable prefix.
	var hotFiles []string
	if dnr, total, derr := s.doNotRead(ctx, runID, c.touched); derr != nil {
		c.Caveats = append(c.Caveats, "do_not_read is unresolved: "+derr.Error())
	} else {
		var adv []string
		var note string
		adv, hotFiles, note = s.hotspotAdvisories(ctx, runID, c.touched, 0)
		if note != "" && len(c.touched) > 0 {
			c.Caveats = append(c.Caveats, note)
		}
		c.Stable = newStableContext(dnr, total, adv)
	}

	var text string
	if brief {
		// The brief's own text (front matter, findings, tests, task) is
		// emitted too, so the capsule gets the budget less that overhead.
		overhead := (len(formatTaskBrief(&c, args, "")) + 3) / 4
		text = formatTaskBrief(&c, args, formatHandoffCapsule(&c, max(budget-overhead, 1)))
		if est := (len(text) + 3) / 4; est > budget {
			text += fmt.Sprintf("\nbudget_too_small: the brief's findings and headings alone take about %d tokens, "+
				"over the budget of %d. Pass a larger budget.\n", overhead, budget)
		}
	} else {
		text = formatHandoffCapsule(&c, budget)
	}
	c.EstimatedTokens = (len(text) + 3) / 4
	items := make([]Item, 0, len(c.ChangedSymbols))
	for _, cs := range c.ChangedSymbols {
		items = append(items, Item{
			Name: cs.Name, Path: cs.File, Line: cs.StartLine, Confidence: cs.Confidence,
			Why: cs.Change + " in the working tree",
		})
	}
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       text,
		Items:         items,
		Notes:         append([]string(nil), c.Caveats...),
		Handoff:       &c,
		gitClause:     c.gitFailure,
		document:      true,
		repeatable:    true,
		Provenance:    handoffProvenance(s.provenanceFor(ctx, runID)),
	}
	applySiblingAdvisory(resp, siblings(), c.touched)
	s.noteLocks(ctx, resp, c.touched)
	// Last, so its notes lead: whether this caller looks stuck, and whether
	// the change touches hotspots a person should review.
	s.escalate(ctx, call, "handoff", resp, hotFiles)
	return s.reply(ctx, call, resp)
}

// handoffWorkingTreeCaveat replaces the generic "commits only" caveat: the
// changed files come from the working tree itself, and only what is mapped
// onto them comes from the index.
const handoffWorkingTreeCaveat = "The changed files come from git diff and git status of the working tree, " +
	"so staged, unstaged and untracked changes are included. The changed definitions, their callers and " +
	"the tests are read from the index; the line mapping above says whether its lines match the diff."

// handoffProvenance is the provenance of any answer, with the caveat that
// says staged, unstaged and untracked changes are invisible replaced: for a
// handoff they are the input.
func handoffProvenance(p *Provenance) *Provenance {
	if p == nil {
		return nil
	}
	if strings.HasSuffix(p.Caveat, uncommittedCaveat) {
		p.Caveat = strings.TrimSuffix(p.Caveat, uncommittedCaveat) + handoffWorkingTreeCaveat
	} else {
		p.Caveat = strings.TrimSpace(p.Caveat + " " + handoffWorkingTreeCaveat)
	}
	return p
}

// handoffDiff diffs the working tree and, when the diff's old side is the
// revision the index describes, maps its lines onto indexed definitions. It
// returns the changed definitions whose callers to look up. An error is a
// failed index read: mislabelling every change as unindexed would be worse
// than no answer.
//
// The git reads share s.handoffGitBudget (or Deps.HandoffGitBudget); the index
// reads run under ctx. On a
// large index the definitions read alone took seconds, and under the git
// budget it failed the whole call.
func (s *Server) handoffDiff(ctx context.Context, runID int64, root, base string, c *HandoffCapsule, g handoffGit) ([]model.Symbol, error) {
	budget := s.handoffGitBudget
	if s.deps.HandoffGitBudget > 0 {
		budget = s.deps.HandoffGitBudget
	}
	gitCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	// late is whether git ran out of its own time: what it was asked is then
	// not known, which is not the same as a failure it reported.
	late := func(err error) bool {
		return err != nil && ctx.Err() == nil && gitCtx.Err() != nil
	}
	said := func(err error) string {
		if late(err) {
			return fmt.Sprintf("git did not answer within %s", budget)
		}
		return err.Error()
	}
	// status (for untracked files) needs no revision, and it and the diff each
	// walk the tree: it runs beside the reads below. All are read-only.
	type statusResult struct {
		entries []acquiregit.StatusEntry
		err     error
	}
	statusDone := make(chan statusResult, 1)
	go func() {
		entries, _, err := g.status(gitCtx, root)
		statusDone <- statusResult{entries, err}
	}()
	explicit := base != ""
	head, herr := g.revParse(gitCtx, root, "HEAD")
	if herr == nil {
		c.HeadRef = head
	}
	if c.BuiltAtSHA != "" && head != "" && c.BuiltAtSHA != head {
		c.IndexStale = true
		c.Caveats = append(c.Caveats, fmt.Sprintf("The index was built at %s; HEAD is %s.", shortSHA(c.BuiltAtSHA), shortSHA(head)))
	}

	// Default to the index's own revision, so the diff's old side is what
	// the index read.
	if base == "" {
		base = c.BuiltAtSHA
		if base == "" {
			base = "HEAD"
		}
	}
	// HEAD was just resolved; an index built at it needs no second git.
	baseSHA, berr := head, herr
	if base != "HEAD" && (herr != nil || base != head) {
		baseSHA, berr = g.revParse(gitCtx, root, base)
	}
	if berr != nil && !late(berr) && base == c.BuiltAtSHA && base != "" {
		// The built revision is gone (rebased, or a shallow clone). HEAD
		// still says what changed, but not where in the index.
		c.Caveats = append(c.Caveats, fmt.Sprintf("The revision the index was built at (%s) is not in this repository: %v. "+
			"Diffing against HEAD instead.", shortSHA(base), berr))
		base = "HEAD"
		baseSHA, berr = head, herr
	}
	c.BaseRef = base
	if berr != nil && explicit && herr == nil && !late(berr) {
		// git works (HEAD resolves), so the caller's revision is wrong.
		return nil, errUnresolvableBase{base: base, err: berr}
	}
	if berr != nil {
		c.gitFailure = "nothing was diffed: " + gitFailureClause(late(berr), said(berr))
		c.Caveats = append(c.Caveats, fmt.Sprintf("git_unavailable: could not resolve %s: %s. Nothing was diffed.", shortSHA(base), said(berr)))
		return nil, nil
	}

	diffOut, err := g.diff(gitCtx, root, baseSHA)
	if st := <-statusDone; st.err != nil {
		c.statusFailed = true
		c.gitFailure = "untracked files are not listed: " + gitFailureClause(late(st.err), said(st.err))
		c.Caveats = append(c.Caveats, fmt.Sprintf("git status failed (%s): untracked files are not listed.", said(st.err)))
	} else {
		for _, e := range st.entries {
			if e.Untracked() {
				c.UnindexedChanges = append(c.UnindexedChanges, "untracked file "+e.Path+" (not in the index)")
			}
		}
	}
	if err != nil {
		c.gitFailure = "nothing was diffed: " + gitFailureClause(late(err), said(err))
		c.Caveats = append(c.Caveats, fmt.Sprintf("git_unavailable: git diff against %s failed: %s.", shortSHA(base), said(err)))
		return nil, nil
	}
	files := parseUnifiedDiff(string(diffOut))
	for _, f := range files {
		for _, p := range []string{f.OldPath, f.NewPath} {
			if p != "" {
				c.touched = append(c.touched, p)
			}
		}
		switch {
		case f.deleted():
			c.ChangedFiles = append(c.ChangedFiles, "deleted "+f.OldPath)
		case f.added():
			c.ChangedFiles = append(c.ChangedFiles, "added "+f.NewPath)
		case f.renamed():
			c.ChangedFiles = append(c.ChangedFiles, "renamed "+f.OldPath+" -> "+f.NewPath)
		default:
			c.ChangedFiles = append(c.ChangedFiles, "modified "+f.NewPath)
		}
	}

	if c.BuiltAtSHA == "" || baseSHA != c.BuiltAtSHA {
		c.LineMapping = mappingUnaligned
		what := "an index with no recorded revision"
		if c.BuiltAtSHA != "" {
			what = shortSHA(c.BuiltAtSHA)
		}
		c.Caveats = append(c.Caveats, fmt.Sprintf("%s: the diff is against %s but the index describes %s, so its "+
			"line numbers cannot be mapped onto indexed definitions. Changed files are listed; changed definitions "+
			"and their callers are not. Run graphlume index to align them.", mappingUnaligned, shortSHA(baseSHA), what))
		return nil, nil
	}

	// Only the changed files' definitions are read, each with its content
	// hash in the same statement, so the two describe one version of the
	// file even while a refresh rewrites it.
	indexed, err := s.deps.Registry.DefinitionsInFiles(ctx, runID, c.touched)
	if err != nil {
		return nil, fmt.Errorf("read the index's definitions: %w", err)
	}
	// The run is stamped with HEAD, but index, watch, refresh and serve's
	// check-edits read the files on disk: a file indexed over uncommitted
	// edits holds the edited line numbers. Each changed file is mapped on the
	// side of the diff the index holds: the base's lines when it holds the
	// committed content, the working tree's when it holds the edited
	// content, and not at all when it holds neither. Only when no changed
	// file can be mapped is the whole capsule unaligned.
	sides, why := s.indexSides(gitCtx, root, baseSHA, files, indexed, g)
	if why != "" && countMapped(sides) == 0 {
		c.LineMapping = mappingUnaligned
		c.Caveats = append(c.Caveats, fmt.Sprintf("%s: %s, so the index's line numbers are neither %s's nor the "+
			"working tree's and cannot be mapped onto indexed definitions. Changed files are listed; changed "+
			"definitions and their callers are not. Run graphlume index to align them.", mappingUnaligned, why, shortSHA(baseSHA)))
		return nil, nil
	}
	c.LineMapping = mappingAligned
	if n := countNewSide(sides); n > 0 {
		c.LineMapping = mappingWorkingTree
		c.Caveats = append(c.Caveats, fmt.Sprintf("%s: the index already holds the edits to %d changed file(s), so "+
			"their changes were mapped on the working tree's lines; a definition removed from those files is no "+
			"longer in the index and cannot be named.", mappingWorkingTree, n))
	}
	for _, sd := range sides {
		if sd.path != "" && !sd.newSide {
			c.behind++
		}
	}
	if why != "" {
		c.unmappedFiles = true
		c.Caveats = append(c.Caveats, fmt.Sprintf("Partly unmapped: %s, so the changes to those files are listed "+
			"but not mapped onto indexed definitions; the other changed files are. Ask again once the index has "+
			"caught up with the working tree, or run graphlume index.", why))
	}
	return mapHunks(files, sides, indexed, c), nil
}

// indexSide says where a changed file's definitions are found in the index:
// under path, with line numbers of the diff's new side (the working tree)
// when newSide, else of its old side (the base). neither: the index holds
// the file in a version that is neither, so its lines map onto nothing.
type indexSide struct {
	path    string
	newSide bool
	neither bool
}

// countMapped is how many changed files map onto indexed definitions.
func countMapped(sides []indexSide) int {
	n := 0
	for _, sd := range sides {
		if sd.path != "" && !sd.neither {
			n++
		}
	}
	return n
}

func countNewSide(sides []indexSide) int {
	n := 0
	for _, sd := range sides {
		if sd.newSide {
			n++
		}
	}
	return n
}

// indexSides returns, per file of the diff, the side of the diff the index
// holds, and, when it holds neither for some files, why, naming them. A
// check that cannot be made is a reason too: unverified is not aligned. A
// file the index does not hold at either path gets an empty path.
func (s *Server) indexSides(ctx context.Context, root, base string, files []fileDiff, indexed map[string]*registry.FileDefinitions, g handoffGit) ([]indexSide, string) {
	hashOf := make(map[string]string, len(indexed))
	for p, fd := range indexed {
		hashOf[p] = fd.File.ContentHash
	}
	sides := make([]indexSide, len(files))
	var oldPaths, newPaths []string
	for i, f := range files {
		if _, ok := hashOf[f.OldPath]; ok && !f.added() {
			oldPaths = append(oldPaths, f.OldPath)
			sides[i].path = f.OldPath
		}
		if _, ok := hashOf[f.NewPath]; ok && !f.deleted() {
			newPaths = append(newPaths, f.NewPath)
		}
	}
	var want map[string][]string
	var baseErr error
	if len(oldPaths) > 0 {
		if g.baseHashes == nil {
			baseErr = errors.New("no way to read the base")
		} else {
			want, baseErr = g.baseHashes(ctx, root, base, oldPaths)
		}
	}
	var now map[string]string
	if len(newPaths) > 0 && g.worktreeHashes != nil {
		now = g.worktreeHashes(root, newPaths)
	}
	holdsBase := func(p string) bool {
		for _, h := range want[p] {
			if h != "" && h == hashOf[p] {
				return true
			}
		}
		return false
	}
	var differ []string
	for i, f := range files {
		switch {
		case sides[i].path != "" && baseErr == nil && holdsBase(f.OldPath):
			// the base's lines
		case !f.deleted() && now[f.NewPath] != "" && now[f.NewPath] == hashOf[f.NewPath]:
			sides[i] = indexSide{path: f.NewPath, newSide: true}
		case sides[i].path != "" || hashOf[f.NewPath] != "":
			sides[i] = indexSide{path: firstNonEmpty(sides[i].path, f.NewPath), neither: true}
			differ = append(differ, firstNonEmpty(f.OldPath, f.NewPath))
		}
	}
	if len(differ) == 0 {
		return sides, ""
	}
	named := strings.Join(differ[:min(len(differ), 3)], ", ")
	if len(differ) > 3 {
		named += fmt.Sprintf(" and %d more", len(differ)-3)
	}
	if baseErr != nil {
		return sides, fmt.Sprintf("the index's content of %s could not be compared with %s (%v)", named, shortSHA(base), baseErr)
	}
	return sides, fmt.Sprintf("the index read %s with uncommitted edits other than the working tree's, not as committed at %s", named, shortSHA(base))
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// errUnresolvableBase is a base the caller passed that git, which otherwise
// works, cannot resolve: a wrong argument, not git being unavailable.
// gitFailureClause words a failed git read for the first line. git's own
// message can quote the repository, so only a timeout is given in full there;
// the caveat carries the rest.
func gitFailureClause(late bool, said string) string {
	if late {
		return said
	}
	return "git failed (see the caveats)"
}

type errUnresolvableBase struct {
	base string
	err  error
}

func (e errUnresolvableBase) Error() string {
	return fmt.Sprintf("could not resolve %s: %v", e.base, e.err)
}

// mapHunks maps each file's hunks, on the side of the diff the index holds,
// onto the definitions indexed for it. A deleted file's definitions are all
// deleted; a definition whose every line a pure deletion removed is deleted;
// any other touch modifies.
func mapHunks(files []fileDiff, sides []indexSide, indexed map[string]*registry.FileDefinitions, c *HandoffCapsule) []model.Symbol {
	pathOf := make(map[int64]string, len(indexed))
	byFile := map[string][]model.Symbol{}
	for p, fd := range indexed {
		pathOf[fd.File.ID] = p
		for _, sym := range fd.Symbols {
			if handoffDefinition(sym.Kind) {
				byFile[p] = append(byFile[p], sym)
			}
		}
	}

	changed := map[int64]string{} // symbol -> change
	var order []model.Symbol
	mark := func(sym model.Symbol, change string) {
		prev, seen := changed[sym.ID]
		if !seen {
			order = append(order, sym)
		}
		if !seen || (prev == "modified" && change == "deleted") {
			changed[sym.ID] = change
		}
	}
	for i, f := range files {
		side := sides[i]
		if side.path == "" || indexed[side.path] == nil {
			if f.added() {
				c.UnindexedChanges = append(c.UnindexedChanges, "new file "+f.NewPath+" (not in the index)")
			} else {
				c.UnindexedChanges = append(c.UnindexedChanges, "changes in "+f.OldPath+", which is not in the index "+
					"(generated, oversized, excluded, or not a parsed language)")
			}
			continue
		}
		if side.neither {
			c.UnindexedChanges = append(c.UnindexedChanges, "changes in "+firstNonEmpty(f.NewPath, f.OldPath)+
				", not mapped: the index holds a version of it that is neither the base's nor the working tree's")
			continue
		}
		fileSyms := byFile[side.path]
		if f.deleted() {
			for _, sym := range fileSyms {
				mark(sym, "deleted")
			}
			continue
		}
		for _, h := range f.Hunks {
			// The lines this hunk touches on the side the index holds. A
			// hunk that adds (old side) or removes (new side) lines only
			// sits after line start: it changes the definition that line is
			// inside, if any.
			start, count := h.OldStart, h.OldCount
			if side.newSide {
				start, count = h.NewStart, h.NewCount
				if h.OldCount > 0 {
					// Removed lines may have held a definition the
					// index no longer has.
					c.removedUnmapped = true
				}
			}
			lo, hi := start, start+count-1
			if count == 0 {
				lo, hi = start, start
			}
			matched := false
			for _, sym := range fileSyms {
				if sym.Range.Start.Line > hi || lo > sym.Range.End.Line {
					continue
				}
				matched = true
				change := "modified"
				if !side.newSide && h.OldCount > 0 && h.NewCount == 0 && lo <= sym.Range.Start.Line && sym.Range.End.Line <= hi {
					change = "deleted"
				}
				mark(sym, change)
			}
			if !matched {
				where := fmt.Sprintf("%s:%d-%d", f.NewPath, h.NewStart, h.NewStart+max(0, h.NewCount-1))
				if h.NewCount == 0 {
					where = fmt.Sprintf("%s:%d-%d (removed)", f.OldPath, h.OldStart, h.OldStart+max(0, h.OldCount-1))
				}
				c.UnindexedChanges = append(c.UnindexedChanges, "change outside any indexed definition at "+where)
			}
		}
	}

	// Deleted first: their callers are the largest risk. Otherwise in diff
	// order, which is path then line.
	var deleted, modified []model.Symbol
	for _, sym := range order {
		if changed[sym.ID] == "deleted" {
			deleted = append(deleted, sym)
		} else {
			modified = append(modified, sym)
		}
	}
	all := append(append([]model.Symbol(nil), deleted...), modified...)
	for _, sym := range all {
		c.ChangedSymbols = append(c.ChangedSymbols, HandoffSymbol{
			Name: sym.Name, File: pathOf[sym.FileID], StartLine: sym.Range.Start.Line, EndLine: sym.Range.End.Line,
			Change: changed[sym.ID], Confidence: string(sym.Confidence),
		})
	}
	return all
}

// handoffDefinition reports a kind whose change is worth naming: not the
// file, directory or package rows, which every hunk would touch.
func handoffDefinition(k model.EntityKind) bool {
	switch k {
	case model.KindRepository, model.KindModule, model.KindDirectory, model.KindFile, model.KindPackage, model.KindHeading:
		return false
	}
	return true
}

// handoffCallersAndTests looks up direct callers and tests of the first
// handoffMaxLookups changed definitions. A failed lookup is a caveat naming
// the definition, never a silent gap.
func (s *Server) handoffCallersAndTests(ctx context.Context, runID int64, changed []model.Symbol, c *HandoffCapsule) {
	if len(changed) > handoffMaxLookups {
		c.Caveats = append(c.Caveats, fmt.Sprintf("Callers and tests were looked up for the first %d of %d changed "+
			"definitions; the rest are unresolved.", handoffMaxLookups, len(changed)))
		changed = changed[:handoffMaxLookups]
	}
	var failures []string
	seenCaller := map[string]bool{}
	seenTest := map[string]bool{}
	var found []scopeTest
	for _, sym := range changed {
		tgt := capability.Target{Query: sym.FQN, SymbolID: sym.ID, Name: sym.Name, FQN: sym.FQN,
			Kind: string(sym.Kind), Exported: sym.Exported, Confidence: sym.Confidence, Source: sym.Source}
		imp, err := impact.AnalyzeTarget(ctx, s.capDeps, runID, tgt, impact.Options{MaxDepth: 1})
		if err != nil {
			failures = append(failures, fmt.Sprintf("callers of %s: %v", sym.Name, err))
		} else {
			for _, hit := range imp.Direct {
				line := 0
				if len(hit.Evidence) > 0 {
					line = hit.Evidence[0].Range.Start.Line
				}
				hc := HandoffCaller{Name: hit.Name, File: filepath.ToSlash(hit.FilePath), Line: line,
					Confidence: string(hit.Confidence), Of: sym.Name}
				k := hc.Name + "|" + hc.File + "|" + strconv.Itoa(hc.Line) + "|" + hc.Of
				if seenCaller[k] {
					continue
				}
				seenCaller[k] = true
				// exact here is the edge's own grade: only a compiler-sourced
				// edge can carry it (model.Edge.Validate).
				if hit.Confidence == model.ConfidenceExact {
					c.ExactCallers = append(c.ExactCallers, hc)
				} else {
					c.InferredCallers = append(c.InferredCallers, hc)
				}
			}
		}
		tr, err := tests.FindTestsForTarget(ctx, s.capDeps, runID, tgt, tests.Options{})
		if err != nil {
			failures = append(failures, fmt.Sprintf("tests of %s: %v", sym.Name, err))
			continue
		}
		for _, t := range tr.Tests {
			if p := filepath.ToSlash(t.FilePath); p != "" && !seenTest[p] {
				seenTest[p] = true
				found = append(found, scopeTest{hit: t, of: sym.Name})
			}
		}
	}
	// Strongest evidence first across every changed definition, not in the
	// order the definitions were changed.
	rankTests(found)
	for _, t := range found {
		c.RecommendedTests = append(c.RecommendedTests, filepath.ToSlash(t.hit.FilePath))
	}
	for i, f := range failures {
		if i == 3 {
			c.Caveats = append(c.Caveats, fmt.Sprintf("%d more lookups failed.", len(failures)-3))
			break
		}
		c.Caveats = append(c.Caveats, "Lookup failed, so this is unresolved: "+f+".")
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
		c.Caveats = append(c.Caveats, "The request ended before every lookup finished.")
	}
}

// unresolvedSections names the sections that are empty because nothing
// could be looked up: no aligned diff, or no changed definition to ask about.
func unresolvedSections(c *HandoffCapsule) []string {
	var out []string
	mapped := c.LineMapping == mappingAligned || c.LineMapping == mappingWorkingTree
	if !mapped || c.removedUnmapped || c.unmappedFiles {
		out = append(out, "changed_symbols")
	}
	if c.LineMapping == mappingUnavailable {
		// Nothing was diffed: the changed files are unknown, not absent.
		out = append(out, "changed_files", "unindexed_changes")
	} else if c.statusFailed && len(c.UnindexedChanges) == 0 {
		out = append(out, "unindexed_changes")
	}
	if !mapped || len(c.ChangedSymbols) > 0 {
		// With changed definitions, an empty caller or test list is still
		// only what the index could bind: unresolved, not absent.
		if len(c.ExactCallers) == 0 {
			out = append(out, "exact_callers")
		}
		if len(c.InferredCallers) == 0 {
			out = append(out, "inferred_callers")
		}
		if len(c.RecommendedTests) == 0 {
			out = append(out, "recommended_tests")
		}
	}
	return out
}

// ------------------------------------------------------------------ text

// truncateUTF8 cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

type handoffSection struct {
	key, title, empty string
	lines             []string
}

// formatHandoffCapsule renders the capsule within budgetTokens*4 bytes.
//
// Never dropped: the header, the caveats, and every section's heading with
// its count and either its first lines, its "none" line or its "(+N more)"
// marker. The space for those is reserved first; list lines fill what is
// left, in priority order (changed definitions, then exact callers, tests,
// inferred callers, unindexed changes, changed files). If the never-dropped
// part alone is over budget, the lists are omitted and a budget_too_small
// caveat says so: the output is then over budget, and says by how much.
func formatHandoffCapsule(c *HandoffCapsule, budgetTokens int) string {
	maxBytes := budgetTokens * 4
	unresolved := map[string]bool{}
	for _, k := range c.Unresolved {
		unresolved[k] = true
	}
	none := func(key, otherwise string) string {
		if unresolved[key] {
			return "none found (unresolved, not absent)"
		}
		return otherwise
	}

	callerLines := func(cs []HandoffCaller, withConf bool) []string {
		out := make([]string, 0, len(cs))
		for _, x := range cs {
			if withConf {
				out = append(out, fmt.Sprintf("%s (%s:%d, %s) calls %s", x.Name, x.File, x.Line, x.Confidence, x.Of))
			} else {
				out = append(out, fmt.Sprintf("%s (%s:%d) calls %s", x.Name, x.File, x.Line, x.Of))
			}
		}
		return out
	}
	symLines := make([]string, 0, len(c.ChangedSymbols))
	for _, s := range c.ChangedSymbols {
		symLines = append(symLines, fmt.Sprintf("%s %s (%s:%d-%d, %s)", s.Change, s.Name, s.File, s.StartLine, s.EndLine, s.Confidence))
	}
	changedEmpty := "none: no change touches an indexed definition"
	switch {
	case c.unmappedFiles:
		changedEmpty = "none found (unresolved, not absent: some changed files could not be mapped; see the caveats)"
	case unresolved["changed_symbols"] && c.LineMapping == mappingWorkingTree:
		changedEmpty = "none found (unresolved, not absent: lines were removed from a file the index holds edited)"
	case c.LineMapping != mappingAligned && c.LineMapping != mappingWorkingTree:
		changedEmpty = "not mapped (" + c.LineMapping + "; see the caveats)"
	}
	noLookup := "none: no changed definition to look up"
	sections := []handoffSection{
		{"changed_symbols", "Changed definitions", changedEmpty, symLines},
		{"exact_callers", "Callers proven by a compiler (exact)", none("exact_callers", noLookup), callerLines(c.ExactCallers, false)},
		{"recommended_tests", "Tests to run", none("recommended_tests", noLookup), c.RecommendedTests},
		{"inferred_callers", "Inferred callers (leads to verify)", none("inferred_callers", noLookup), callerLines(c.InferredCallers, true)},
		{"unindexed_changes", "Changes outside indexed definitions", none("unindexed_changes", "none"), c.UnindexedChanges},
		{"changed_files", "Changed files", none("changed_files", "none"), c.ChangedFiles},
	}

	// After the changed definitions and the callers proven: what failed and
	// what is known rank above leads.
	sections = slices.Insert(sections, 2, c.moreSections()...)

	header := func(extra []string) string {
		var b strings.Builder
		b.WriteString("# Session handoff\n")
		b.WriteString(c.Stable.render(nil))
		if c.Goal != "" {
			// The goal is caller text: it gets at most an eighth of the
			// budget, so it can never push the capsule's lists out.
			goal := c.Goal
			if lim := maxBytes / 8; len(goal) > lim {
				goal = truncateUTF8(goal, max(0, lim-len(" (truncated)"))) + " (truncated)"
			}
			b.WriteString("Goal: " + goal + "\n")
		}
		if c.BaseRef != "" {
			fmt.Fprintf(&b, "Base: %s  Line mapping: %s\n", shortSHA(c.BaseRef), c.LineMapping)
		}
		for _, cav := range append(append([]string(nil), c.Caveats...), extra...) {
			b.WriteString("Caveat: " + cav + "\n")
		}
		return b.String()
	}
	heading := func(sec handoffSection) string {
		if len(sec.lines) == 0 && unresolved[sec.key] {
			// Never counted, so it has no count: "(0)" reads as none.
			return fmt.Sprintf("\n## %s (unknown)\n", sec.title)
		}
		return fmt.Sprintf("\n## %s (%d)\n", sec.title, len(sec.lines))
	}
	tail := func(sec handoffSection, n int) string {
		if len(sec.lines) == 0 {
			return "- " + sec.empty + "\n"
		}
		return fmt.Sprintf("- (+%d more not shown)\n", n)
	}

	head := header(nil)
	fixed := len(head)
	for _, sec := range sections {
		fixed += len(heading(sec)) + len(tail(sec, len(sec.lines)))
	}
	tooSmall := fixed > maxBytes
	if tooSmall {
		head = header([]string{fmt.Sprintf("budget_too_small: %d tokens is below the %d the headings and caveats "+
			"need, so no list entries are shown. Pass a larger budget.", budgetTokens, (fixed+3)/4+1)})
		fixed += len(head) - len(header(nil))
	}
	remaining := maxBytes - fixed

	var b strings.Builder
	b.WriteString(head)
	for _, sec := range sections {
		b.WriteString(heading(sec))
		shown := 0
		for _, ln := range sec.lines {
			line := "- " + ln + "\n"
			if tooSmall || len(line) > remaining {
				break
			}
			b.WriteString(line)
			remaining -= len(line)
			shown++
		}
		switch {
		case len(sec.lines) == 0:
			b.WriteString(tail(sec, 0))
		case shown < len(sec.lines):
			rem := len(sec.lines) - shown
			c.TruncatedCounts[sec.key] = rem
			b.WriteString(tail(sec, rem))
		}
	}
	return b.String()
}

// Target client formats of a task brief.
const (
	clientClaudeCode = "claude-code"
	clientCursor     = "cursor"
	clientCodex      = "codex"
)

// parseBriefArgs validates from_pr and client. For a pull request number it
// sets *base to the ref a fetched pull request lives under. brief reports
// whether a task brief was asked for.
func parseBriefArgs(args *handoffArgs, base *string) (brief bool, bad string) {
	args.Client = strings.ToLower(strings.TrimSpace(args.Client))
	pr := strings.TrimSpace(args.FromPR)
	args.FromPR = pr
	if pr == "" {
		if args.Client != "" {
			return false, ("Pass client only together with from_pr.")
		}
		return false, ""
	}
	switch args.Client {
	case "":
		args.Client = clientClaudeCode
	case clientClaudeCode, clientCursor, clientCodex:
	default:
		return false, fmt.Sprintf("Pass client as %s, %s or %s.", clientClaudeCode, clientCursor, clientCodex)
	}
	if pr == "diff" {
		return true, ""
	}
	n, aerr := strconv.Atoi(pr)
	if aerr != nil || n <= 0 || pr != strconv.Itoa(n) {
		return false, ("Pass from_pr as a pull request number or 'diff'.")
	}
	if *base != "" {
		return false, ("Pass either base or a from_pr number, not both.")
	}
	*base = fmt.Sprintf("refs/pull/%d/head", n)
	return true, ""
}

// formatTaskBrief wraps the capsule text as a task brief in the target
// client's convention: findings (what changed, from the capsule), the graph
// context (callers and tests, the capsule itself) and what to do with them.
func formatTaskBrief(c *HandoffCapsule, args handoffArgs, capsule string) string {
	var b strings.Builder
	src := "the working tree's diff"
	if args.FromPR != "diff" {
		src = "pull request " + args.FromPR
	}
	switch args.Client {
	case clientCursor:
		b.WriteString("---\ndescription: Task brief from " + src + "\nalwaysApply: false\n---\n")
	case clientCodex:
		b.WriteString("<!-- Task brief for AGENTS.md or a Codex prompt -->\n")
	}
	b.WriteString("# Task brief\n")
	if args.Client == clientClaudeCode {
		b.WriteString("For Claude Code: paste as the first message or save as a CLAUDE.md note.\n")
	}
	b.WriteString("Source: " + src + "\n")
	b.WriteString("\n## Findings\n")
	if len(c.ChangedSymbols) == 0 {
		b.WriteString("- no indexed definition is changed; see the changed files below\n")
	}
	for i, s := range c.ChangedSymbols {
		if i == 5 {
			fmt.Fprintf(&b, "- (+%d more in the graph context)\n", len(c.ChangedSymbols)-i)
			break
		}
		fmt.Fprintf(&b, "- %s %s (%s:%d)\n", s.Change, s.Name, s.File, s.StartLine)
	}
	b.WriteString("\n## Tests to run\n")
	if len(c.RecommendedTests) == 0 {
		b.WriteString("- none found; see the graph context\n")
	}
	for i, tn := range c.RecommendedTests {
		if i == 5 {
			break
		}
		b.WriteString("- " + tn + "\n")
	}
	b.WriteString("\n## Graph context\n")
	b.WriteString(strings.Replace(capsule, "# Session handoff\n", "", 1))
	b.WriteString("\n## Task\nReview the findings, check the callers that may break, and run the tests above before finishing.\n")
	return b.String()
}
