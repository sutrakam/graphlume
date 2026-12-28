package mcp

import (
	stdctx "context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/capability"
	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/prune"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// taskContextArgs is the highest-value tool in the product, so its schema text
// gets the most care: this description is what decides whether an agent calls
// it FIRST or falls back to grepping the repository.
type taskContextArgs struct {
	Task string `json:"task,omitempty" jsonschema:"The change you are about to make, in plain English, e.g. 'Add idempotency to payment callback processing'. Sentences work better than keywords: it is parsed for intent, not matched literally. Omit it for up to 8 suggested questions."`

	MaxFiles int `json:"max_files,omitempty" jsonschema:"Most items to return (default 20); max_tokens wins over it. Raise it only if the default answer is too narrow."`

	// MaxTokens is the budget the pack is assembled for. Without it every pack
	// was built for the default 8,000 whatever the caller planned to spend, so
	// a larger budget changed nothing and a smaller one was overrun. The
	// answer is held to it too, notes and metadata included (fitBudget).
	MaxTokens int `json:"max_tokens,omitempty" jsonschema:"Token budget (characters / 4) to assemble the pack for, 1000 to 64000. Default 2000. A larger budget carries more source and items. The whole answer fits it; next_cursor reads on."`

	pageArg

	Within string `json:"within,omitempty" jsonschema:"Only items under this directory or file, e.g. 'src/'."`

	// The floor applies to the PACK, not to the traversal. internal/context
	// deliberately walks every edge and discounts weak ones during ranking
	// (see internal/context/expand.go) so a weakly-supported path can still
	// surface and say so; raising a floor inside the walk would silently
	// shrink the reachable set instead. What a caller asking for compiler-grade
	// context wants is the items it can defend, which is a question about the
	// answer, not about the search.
	precisionMinConfidenceArg

	// Unlike the floor above, this one DOES apply to the traversal — it is the
	// only knob here that can. The expansion follows every edge by design, so
	// the thing that makes a pack enormous is not a weak edge, it is one wide
	// node whose neighbourhood is the whole repository.
	hubDegreeLimitArg

	freshArg
	expandArg
	fieldsArg

	View string `json:"view,omitempty" jsonschema:"'signatures' (or 'outline') adds pruned signatures and docstrings; 'bodies' adds full item source."`

	Seeds []string `json:"seeds,omitempty" jsonschema:"Up to 10 symbols to start the walk from, whatever the task says: ids, names or qualified names such as 'billing.Process'. A name with several definitions is refused with its candidates: re-send the id or a qualified name."`
}

// budgetDropRE is the reason of an item dropped to fit the token budget
// (devctx: "relevant (0.85) but dropped to stay inside the ~1000-token
// budget"): the same sentence for each but for the score.
var budgetDropRE = regexp.MustCompile(`^relevant \(([0-9.]+)\) (but dropped to stay inside .+)$`)

// sharedReason is the part of an exclusion's reason that others may share,
// and the score it gave, if any.
func sharedReason(reason string) (shared, score string) {
	if m := budgetDropRE.FindStringSubmatch(reason); m != nil {
		return "it is relevant " + m[2] + " (relevance follows each name)", m[1]
	}
	return reason, ""
}

// maxContextSeeds bounds how many explicit seeds one call resolves.
const maxContextSeeds = 10

// registerTaskContext adds context when the context engine is wired.
//
// It is registered separately from the other tools because it needs the graph,
// which the other tools do not — keeping that dependency out of the base
// registration means the server still starts and answers symbol queries on an
// index that has never been resolved.
func (s *Server) registerTaskContext(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "context",
		Description: toolDescriptions()["context"],
	}, s.getTaskContext)
}

func (s *Server) getTaskContext(ctx stdctx.Context, call *sdk.CallToolRequest, args taskContextArgs) (*sdk.CallToolResult, *Response, error) {
	var err error
	ctx = withFilter(ctx, args.Within, "")
	if ctx, err = withFieldsArg(ctx, args.fieldsArg); err != nil {
		return failEcho("invalid_argument", "Pass valid fields (kind, symbol, fqn, path, line, evidence, confidence, source, why, excerpt).", "invalid fields"+errEvidenceTail, err.Error())
	}
	if strings.TrimSpace(args.Task) == "" {
		return s.suggestedQuestions(ctx, call)
	}
	minConf, err := parseContextMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}
	if err := parseHubDegreeLimit(args.HubDegreeLimit); err != nil {
		return failFrom(err, "%v", err)
	}
	viewMode, err := parseContextView(args.View)
	if err != nil {
		return failEvidence("invalid_argument", "Pass view=signatures or view=bodies, or omit view.", "view is not signatures or bodies", err.Error())
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, call, err)
	}
	seedIDs, sc, scResp := s.resolveContextSeeds(ctx, call, runID, args.Seeds)
	if sc != nil || scResp != nil {
		return sc, scResp, nil
	}
	// Read alongside the pack: which of its files a sibling worktree edits.
	siblings := s.startSiblingCheck(ctx)

	// CLAMPED, not merely defaulted. max_files arrives from the agent, and it
	// bounds the excerpt-read loop inside Assemble — an unclamped 1,000,000
	// would read a million file excerpts of up to 20,000 lines each into
	// memory. The response bounds further down trim the OUTPUT; they do not
	// stop the work.
	//
	// search three files away already clamps its limit against exactly
	// this ceiling. Two answers to one threat in one server would be a defect.
	if args.MaxTokens < 0 {
		return failWith("invalid_argument", "Pass max_tokens as a number from 1000 to 64000, or omit it.",
			"max_tokens must not be negative (got %d)", args.MaxTokens)
	}
	page, err := s.page(args.pageArg, "item(s)")
	if err != nil {
		return pageFailure(err)
	}
	// Validated here as well as in the assembler, so the cache key below
	// holds what is searched, in one order, however the caller wrote it.
	expand, _ := devctx.ValidateExpand(args.Task, args.Expand)
	req := devctx.Request{Task: args.Task, Semantic: s.deps.PackSemantic, Expand: args.Expand, Seeds: seedIDs,
		Observed: s.observed(ctx, runID)}
	// Only a pack that fuses seed candidates weighs the working diff, so
	// only one that can (semantic hits or expand terms) reads it.
	if req.Semantic != nil || len(expand) > 0 {
		req.WorkingDiff = s.workingDiff(ctx, runID).symbols
	}
	var sizeNote string
	req.Budget, sizeNote = contextBudget(args, s.limits.MaxItems)
	if args.MaxTokens == 0 && argGiven(call, "max_tokens") {
		sizeNote = fmt.Sprintf("max_tokens 0 means the default, so the pack was sized for %d.", contextDefaultTokens)
	}
	// Not clamped, unlike MaxFiles: this value can only make the walk SMALLER,
	// so a pathological figure costs nothing to honour. Budget.withDefaults
	// leaves an unset value at zero, which is "no pruning".
	req.Budget.HubDegreeLimit = args.HubDegreeLimit

	// Paging through a pack, or switching back to a budget, asks the same
	// question again within seconds; the assembled pack is kept briefly so the
	// next page is read, not rebuilt. Keyed by the run's content fingerprint,
	// so an incremental re-index is never answered from memory.
	key := ""
	if fp, ferr := s.deps.Registry.CatalogueFingerprint(ctx, runID); ferr == nil {
		key = fmt.Sprintf("%d|%v|%q|%+v|semantic=%t|expand=%q|diff=%v|seeds=%v|observed=%s", runID, fp, args.Task, req.Budget, req.Semantic != nil, expand, req.WorkingDiff, seedIDs, observedKey(req.Observed))
	}
	pack, err := s.packs.get(key, func() (devctx.Pack, error) {
		return s.assembler.Assemble(ctx, s.deps.Registry, s.deps.Graph, runID, req)
	})
	if err != nil {
		return failFrom(err, "assemble context: %v", err)
	}

	// Filtered here rather than inside Assemble, and the token estimate is
	// recomputed from what survives — a pack that reports the unfiltered cost
	// of an answer it did not return would misprice every budget decision the
	// agent makes next.
	dropped := 0
	if minConf != model.ConfidenceLow {
		kept := make([]devctx.Item, 0, len(pack.Items))
		for _, it := range pack.Items {
			// An item with no tier ranks 0 and is dropped by any explicit
			// floor. That is the honest reading: the caller asked for what
			// GraphLume can defend to a stated tier, and an ungraded item is
			// not that.
			if model.Confidence(it.Confidence).AtLeast(minConf) {
				kept = append(kept, it)
			}
		}
		dropped = len(pack.Items) - len(kept)
		pack.Items = kept
		pack.TokenEstimate = pack.EstimateTokens()
	}

	// Like the floor, applied to the finished pack and priced afterwards.
	outside := 0
	if args.Within != "" {
		kept := make([]devctx.Item, 0, len(pack.Items))
		for _, it := range pack.Items {
			if matchesWithinPath(it.Path, args.Within) {
				kept = append(kept, it)
			}
		}
		outside = len(pack.Items) - len(kept)
		pack.Items = kept
		pack.TokenEstimate = pack.EstimateTokens()
	}

	// Line ranges unless signatures or full bodies were asked for: the pack
	// names what to read and the agent reads what it needs. A copy, since the
	// pack may be the cached one.
	ranged := 0
	if viewMode != contextViewBodies {
		items := make([]devctx.Item, len(pack.Items))
		for i, it := range pack.Items {
			if it.Excerpt != "" {
				if viewMode == contextViewSignatures {
					if pruned, perr := prune.PruneFile(it.Path, []byte(it.Excerpt)); perr == nil && len(pruned) > 0 {
						it.Excerpt = strings.TrimSpace(string(pruned))
					} else {
						it.Excerpt = firstNonEmptyLine(it.Excerpt)
					}
				} else {
					it.Excerpt = ""
					ranged++
				}
			}
			if viewMode == contextViewRanges {
				// No row shows source here, so why this one would not is
				// nothing to say on it.
				it.Why = devctx.WithoutSourceNote(it.Why)
			}
			items[i] = it
		}
		pack.Items = items
		pack.TokenEstimate = pack.EstimateTokens()
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("%d item(s) for %q (whole pack ~%d tokens).",
			len(pack.Items), pack.Task, pack.TokenEstimate),
		// The summary above quotes a bytes/4 token estimate, not a measured
		// count — see internal/mcp/basis.go.
		Basis: BasisTokenCount,
		// The answer is held to the budget the pack was assembled for, the
		// caller's or the default, not to the limit of tools that take none:
		// its rows first (maxBytes), then the whole of it (limit).
		maxBytes:  MaxBytesForTokens(packTokens(req.Budget)),
		limit:     answerLimit{tokens: packTokens(req.Budget), arg: "max_tokens", given: args.MaxTokens > 0, floor: true},
		clipWhy:   true,
		selection: true,
	}

	// The interpretation goes first. Almost every bad pack comes from a
	// misread task rather than bad ranking, so showing what was understood
	// lets an agent correct course in one turn instead of concluding the
	// index is wrong.
	if pack.Interpretation != "" {
		resp.Notes = append(resp.Notes, "Understood as: "+pack.Interpretation)
	}
	if sizeNote != "" {
		resp.Notes = append(resp.Notes, sizeNote)
	}
	if note := floorNote(minConf, dropped); note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	if ranged > 0 {
		resp.addDetail(fmt.Sprintf(
			"%d item(s) give their line range, not their source; read those lines, or pass view=signatures or view=bodies.", ranged))
	}
	if outside > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"Limited to %q by within: %d item(s) elsewhere in the repository were left out.", args.Within, outside))
	}

	// The pack keeps the assembler's RELEVANCE order. It used to be re-sorted
	// by certainty tier, which put an item three hops away ahead of the one
	// the task named whenever the far one happened to be compiler-proven:
	// certainty says how sure the link is, not how much the item matters to
	// the task. What the byte bound cuts is therefore the least relevant tail,
	// and a caller that wants the rest pages for it (limit, offset).
	// Agent notes go in after the cache: a note whose symbol changed since
	// is never served as current, even from a pack kept from an earlier call.
	packItems := s.withAgentNotes(ctx, runID, pack.Items)
	items := make([]Item, 0, len(packItems))
	secret := 0
	for _, it := range packItems {
		// Second barrier: the assembler already leaves these out.
		if security.IsSecretBearingPath(it.Path) {
			secret++
			continue
		}
		items = append(items, Item{
			Kind:       it.Kind,
			Name:       it.Name,
			FQN:        it.FQN,
			Path:       it.Path,
			Line:       it.Line,
			EndLine:    it.EndLine,
			Confidence: it.Confidence,
			Why:        it.Why,
			Relevance:  it.Relevance,
			Excerpt:    it.Excerpt,

			DiscoveryMode: it.DiscoveryMode,
			NoteState:     it.NoteState,
		})
	}
	if secret > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d item(s) from environment, key or credential files were left out; they are never part of a context pack.", secret))
	}
	// The ADRs and OpenAPI operations that name the pack's leading
	// definitions, each right after the definition it names.
	items = s.withDocItems(ctx, runID, items, minConf)
	// What runs before the pack's routes, each right after its route or the
	// handler of one.
	items = s.withGuardItems(ctx, runID, items, minConf)
	// Signatures of the dependency calls the cited code makes, after the
	// pack's own items. They are rows of the list like the others, so the
	// page's total counts them and a cut leaves them for the next page:
	// appended after paging, they were returned beyond the total and lost
	// whenever a page was full (E2E D11).
	resp.Items = items
	s.attachDependencySignatures(ctx, runID, pack.Items, resp)
	// Always paged, so an answer its budget or the row cap cut short says
	// where the rest starts and carries the cursor that reads on.
	paginate(resp, page, resp.Items)

	// The files not to open in full, repository-wide by path and size and
	// for this pack's own files by their header too, and the change
	// hotspots among this pack's files. A failed read is said, never shown
	// as an empty list. The hotspot ranking reads git log, so context waits
	// for it only hotspotSoftWait; a ranking not ready by then is left out,
	// said, and cached for the next call.
	focus := make([]string, 0, len(items))
	for _, it := range items {
		focus = append(focus, it.Path)
	}
	if dnr, total, derr := s.doNotRead(ctx, runID, focus); derr != nil {
		resp.Notes = append(resp.Notes, "do_not_read is unresolved: "+derr.Error())
	} else {
		adv, _, note := s.hotspotAdvisories(ctx, runID, focus, hotspotSoftWait)
		if note != "" {
			resp.Notes = append(resp.Notes, note)
		}
		resp.Stable = newStableContext(dnr, total, adv)
	}

	// Exclusions are a trust feature, not noise. An agent that can see WHY a
	// plausible-looking file was left out can judge whether the omission was
	// right, instead of assuming the tool simply missed it.
	resp.addDetail(exclusionNotes(pack.Excluded)...)
	for _, n := range pack.Notes {
		if viewMode == contextViewRanges && strings.HasPrefix(n, devctx.AllocationNotePrefix) {
			continue // how source was shared out, in an answer that shows none
		}
		if explainsSelection(n) {
			resp.addDetail(n)
		} else {
			resp.Notes = append(resp.Notes, n)
		}
	}
	applySiblingAdvisory(resp, siblings(), focus)
	s.noteLocks(ctx, resp, focus)

	// Exact only when every call of the names the pack cites was attributed.
	var citedNames []string
	for _, it := range pack.Items {
		if it.Kind == "function" || it.Kind == "method" {
			citedNames = append(citedNames, it.Name)
		}
	}
	s.setEpistemic(ctx, resp, runID, citedNames)

	// The pack is found by walking the graph, so it is as complete as the
	// graph is. Judged over the run, since a task is not about one symbol.
	cov := s.coverageFor(ctx, runID, "", "", capability.TargetBinding{}, aboutContext)
	s.applyCoverage(resp, cov, "context assembly")
	// A task about a route no endpoint serves: say so first.
	s.applyAbsentRoute(ctx, runID, args.Task, resp)

	if len(pack.Items) == 0 {
		note := "Nothing matched. Either the task names code that is not in this repository, " +
			"or the index did not bind the relationships that lead to it."
		if len(pack.TextMatches) > 0 {
			note = "No definition matched, and the words of the task are in files the index holds: " +
				"the work may be there. Search for them, or read the files named above."
		}
		// 'graphlume resolve' is named only when it would change something.
		if cov.Pending > 0 {
			note += fmt.Sprintf(" %d reference(s) have not been resolved yet: run 'graphlume resolve'.", cov.Pending)
		}
		resp.Notes = append(resp.Notes, note)
	}
	// Last, so its notes lead: whether this caller looks stuck.
	s.escalate(ctx, call, "context", resp, nil)
	return s.replyDeduped(ctx, call, resp, args.freshArg)
}

// contextBodies reads context's view argument: true when the caller asked for
// each item's source, false for the default of line ranges.
type contextView int

const (
	contextViewRanges contextView = iota
	contextViewSignatures
	contextViewBodies
)

func parseContextView(view string) (contextView, error) {
	switch strings.ToLower(strings.TrimSpace(view)) {
	case "":
		return contextViewRanges, nil
	case "signatures", "outline":
		return contextViewSignatures, nil
	case "bodies":
		return contextViewBodies, nil
	}
	return contextViewRanges, fmt.Errorf("view %q is not signatures or bodies", view)
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// explainsSelection reports whether a pack note only explains how candidates
// were scored or how source was shared out. Every other note of a pack says
// something is missing from it, which a reader has to know at any budget.
func explainsSelection(note string) bool {
	return strings.HasPrefix(note, devctx.AllocationNotePrefix) || strings.Contains(note, devctx.MarginalNoteText)
}

// argGiven reports whether the call names arg at its top level: a zero in the
// decoded arguments does not say whether the caller wrote it.
func argGiven(call *sdk.CallToolRequest, arg string) bool {
	if call == nil || call.Params == nil {
		return false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(call.Params.Arguments, &raw); err != nil {
		return false
	}
	_, ok := raw[arg]
	return ok
}

// packTokens is the token budget a pack is assembled for: the caller's, or
// the default when the caller named none.
func packTokens(b devctx.Budget) int {
	if b.MaxTokensEstimate > 0 {
		return b.MaxTokensEstimate
	}
	return devctx.DefaultMaxTokensEstimate
}

// contextBudget resolves the three size knobs of context into one budget.
// limit is an alias of max_files (max_files wins when both are given), and
// max_tokens wins over both: a token budget sizes the pack by what it costs,
// so an item cap passed beside it is set aside, and the note says so.
func contextBudget(args taskContextArgs, maxItems int) (devctx.Budget, string) {
	files := args.MaxFiles
	if files == 0 {
		files = args.Limit
	}
	if args.MaxTokens > 0 {
		var notes []string
		// Said, not done silently: a caller who asked for 500 tokens and got
		// a pack sized for 1000 had no way to tell (E2E D11).
		if used := clampContextTokens(args.MaxTokens); used != args.MaxTokens {
			notes = append(notes, fmt.Sprintf("max_tokens %d is outside the 1000 to 64000 this tool assembles for, so the pack was sized for %d.", args.MaxTokens, used))
		}
		if files > 0 {
			notes = append(notes, fmt.Sprintf("max_tokens %d sized this pack; the item cap of %d (max_files or limit) was not applied. max_tokens wins when both are given.", args.MaxTokens, files))
		}
		return budgetForTokens(args.MaxTokens), strings.Join(notes, " ")
	}
	b := budgetForTokens(contextDefaultTokens)
	if files > 0 {
		b.MaxFiles = min(files, maxItems)
	}
	return b, ""
}

// contextDefaultTokens is the budget context is assembled for when the
// caller gives no max_tokens. Chosen from the sweep in contextsweep_test.go,
// which counts what the first page names, at the default floor and view: 31.6%
// at 1000 tokens, 63.2% from 2000 to 4000 and 68.4% (one name more of 19) from
// 6000, at twice the size. It was 1000 while a budget covered the rows alone:
// that answer took about 1,720 tokens in all and found the same 63.2%.
const contextDefaultTokens = 2000

// clampContextTokens is a caller's token figure within the range a pack is
// assembled for.
func clampContextTokens(tokens int) int { return max(1000, min(tokens, 64000)) }

// budgetForTokens is the pack budget for a caller's token figure. The token
// ceiling is the figure itself, clamped; the item and file counts follow the
// calibrated profile nearest to it, so a 32k pack can hold more than an 8k
// one instead of the same items with longer excerpts. The graph walk is not
// widened: depth multiplies the work, and a budget is about what is returned.
func budgetForTokens(tokens int) devctx.Budget {
	tokens = clampContextTokens(tokens)
	b := devctx.DefaultBudget()
	switch {
	case tokens <= 4000:
		p := devctx.BudgetForProfile(devctx.ProfileCompact)
		b.MaxFiles, b.MaxSymbols, b.MaxLines = p.MaxFiles, p.MaxSymbols, p.MaxLines
	case tokens >= 24000:
		p := devctx.BudgetForProfile(devctx.ProfileDeep)
		b.MaxFiles, b.MaxSymbols, b.MaxLines = max(b.MaxFiles, p.MaxFiles), max(b.MaxSymbols, p.MaxSymbols), max(b.MaxLines, p.MaxLines)
	}
	b.MaxTokensEstimate = tokens
	return b
}

// PrewarmContext loads what the first context pack needs (the catalogue of
// the current run) so a person's first pack is not the one that pays for it.
// Meant to be run in the background by a long-lived front end; it never
// fails loudly, since the first real request loads anything it missed.
func (s *Server) PrewarmContext(ctx stdctx.Context) {
	if s == nil || s.deps.Graph == nil || s.assembler == nil {
		return
	}
	runID, _, err := s.currentRun(ctx)
	if err != nil {
		return
	}
	if s.assembler.Warm(ctx, s.deps.Registry, runID) != nil {
		return
	}
	// One throwaway pack and the run's coverage figures: the first request
	// otherwise also pays for the full-text tables and the coverage queries
	// reaching the page cache, measured at seconds on a large index.
	_, _ = s.assembler.Assemble(ctx, s.deps.Registry, s.deps.Graph, runID,
		devctx.Request{Task: "warm the context index for the first request"})
	_ = s.coverageFor(ctx, runID, "", "", capability.TargetBinding{}, aboutContext)
	// The symbol table every impact and change analysis walks from.
	_, _ = s.capDeps.SymbolIndex(ctx, runID)
}

// packCache keeps the last few assembled packs for packCacheTTL. A pack is a
// value (its slices are not mutated by the handler, which copies them into
// the response), so sharing one between two answers is safe.
type packCache struct {
	mu      sync.Mutex
	entries map[string]packEntry
}

type packEntry struct {
	at   time.Time
	pack devctx.Pack
}

const (
	packCacheTTL  = 2 * time.Minute
	packCacheSize = 8
)

func (c *packCache) get(key string, build func() (devctx.Pack, error)) (devctx.Pack, error) {
	if key == "" {
		return build()
	}
	now := time.Now()
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && now.Sub(e.at) <= packCacheTTL {
		c.mu.Unlock()
		return clonePack(e.pack), nil
	}
	c.mu.Unlock()
	p, err := build()
	if err != nil {
		return p, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]packEntry{}
	}
	for k, e := range c.entries {
		if now.Sub(e.at) > packCacheTTL {
			delete(c.entries, k)
		}
	}
	if len(c.entries) >= packCacheSize {
		var oldest string
		for k, e := range c.entries {
			if oldest == "" || e.at.Before(c.entries[oldest].at) {
				oldest = k
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = packEntry{at: now, pack: clonePack(p)}
	c.mu.Unlock()
	return p, nil
}

// clonePack copies the slices the handler filters in place.
func clonePack(p devctx.Pack) devctx.Pack {
	p.Items = append([]devctx.Item(nil), p.Items...)
	p.Excluded = append([]devctx.Exclusion(nil), p.Excluded...)
	p.Notes = append([]string(nil), p.Notes...)
	return p
}

// resolveContextSeeds turns the caller's seeds into symbol ids. A seed is an id
// or a name; a name that does not come down to one definition refuses the whole
// call with the candidates, never a guess, and so does one that is not indexed.
// A non-nil result is the finished answer to hand back.
func (s *Server) resolveContextSeeds(ctx stdctx.Context, call *sdk.CallToolRequest, runID int64, seeds []string) ([]int64, *sdk.CallToolResult, *Response) {
	if len(seeds) == 0 {
		return nil, nil, nil
	}
	if len(seeds) > maxContextSeeds {
		sc, r, _ := failWith("invalid_argument", fmt.Sprintf("Pass at most %d seeds.", maxContextSeeds),
			"seeds has %d entries", len(seeds))
		return nil, sc, r
	}
	var ids []int64
	for _, raw := range seeds {
		name := strings.TrimSpace(raw)
		if name == "" {
			sc, r, _ := failWith("invalid_argument", "Pass each seed as a symbol id or a name, or drop it.", "seeds holds an empty entry")
			return nil, sc, r
		}
		if id, err := strconv.ParseInt(name, 10, 64); err == nil {
			if _, ok, herr := s.deps.Registry.SymbolByID(ctx, runID, id); herr == nil && ok {
				ids = append(ids, id)
				continue
			}
		}
		sel, sc, r := s.selectSymbol(ctx, call, symbolQuery{
			Tool: "context", Param: "seeds", PathParam: "within", LineParam: "line", ByID: true, Name: name,
		})
		if sc != nil || r != nil {
			return nil, sc, r
		}
		ids = append(ids, sel.Target.ID)
	}
	return ids, nil, nil
}

// observed is the observed-profile hotness context packs rank by, the same
// the CLI's context reads, so one question gets one pack over either.
func (s *Server) observed(ctx stdctx.Context, runID int64) map[int64]float64 {
	if s.deps.Observed == nil {
		return nil
	}
	return s.deps.Observed(ctx, runID)
}

// observedKey fingerprints a hotness map for the pack cache key, so a
// profile imported between two calls is not answered from memory.
func observedKey(h map[int64]float64) string {
	if len(h) == 0 {
		return ""
	}
	ids := make([]int64, 0, len(h))
	for id := range h {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	f := fnv.New64a()
	for _, id := range ids {
		fmt.Fprintf(f, "%d=%g;", id, h[id])
	}
	return strconv.FormatUint(f.Sum64(), 16)
}

// maxExcludedNames is how many candidates one exclusion note names.
const maxExcludedNames = 5

// exclusionNotes states why each candidate was left out of a pack. One left
// out for a reason of its own gets its own note. Those left out for relevance
// alone share one cut-off and one sentence, so two or more of them are one
// note naming each with its score and how it was reached: the sentence was
// repeated per candidate before, about 170 bytes each, to say one thing.
//
// The same holds for a reason several candidates share word for word (the
// tests past a file's quota) or but for their score (the items dropped to fit
// the token budget): one note states the reason and names each candidate, in
// the order they were excluded, with its score where the reason gave one. A
// name that occurs twice in such a note is followed by its file, since "app"
// six times names nothing. Past maxExcludedNames the rest are counted.
func exclusionNotes(excluded []devctx.Exclusion) []string {
	var notes []string
	var low []devctx.Exclusion
	type group struct {
		reason  string // the shared sentence, without a score
		members []devctx.Exclusion
		scores  []string
		note    int // index in notes
	}
	var groups []*group
	byReason := map[string]*group{}
	for _, ex := range excluded {
		if ex.BelowFloor {
			low = append(low, ex)
			continue
		}
		reason, score := sharedReason(ex.Reason)
		g := byReason[reason]
		if g == nil {
			g = &group{reason: reason, note: len(notes)}
			byReason[reason] = g
			groups = append(groups, g)
			notes = append(notes, "")
		}
		g.members = append(g.members, ex)
		g.scores = append(g.scores, score)
	}
	for _, g := range groups {
		if len(g.members) == 1 {
			notes[g.note] = fmt.Sprintf("Excluded %s: %s", g.members[0].Name, g.members[0].Reason)
			continue
		}
		seen := map[string]int{}
		for _, ex := range g.members {
			seen[ex.Name]++
		}
		parts := make([]string, 0, len(g.members))
		for i, ex := range g.members {
			if i == maxExcludedNames && len(g.members) > maxExcludedNames+1 {
				parts = append(parts, fmt.Sprintf("and %d more", len(g.members)-i))
				break
			}
			part := ex.Name
			if seen[ex.Name] > 1 && ex.Path != "" {
				part += " in " + ex.Path
			}
			if g.scores[i] != "" {
				part += " " + g.scores[i]
			}
			parts = append(parts, part)
		}
		notes[g.note] = fmt.Sprintf("Excluded %d candidates, each because %s: %s", len(g.members), g.reason, strings.Join(parts, "; "))
	}
	switch len(low) {
	case 0:
		return notes
	case 1:
		return append(notes, fmt.Sprintf("Excluded %s: %s", low[0].Name, low[0].Reason))
	}
	parts := make([]string, 0, len(low))
	for _, ex := range low {
		parts = append(parts, fmt.Sprintf("%s %.2f (%s)", ex.Name, ex.Score, ex.Via))
	}
	return append(notes, fmt.Sprintf("Excluded %d candidates whose relevance is below this task's cut-off of %.2f, "+
		"so each would cost more context than it explains: %s", len(low), low[0].Floor, strings.Join(parts, "; ")))
}
