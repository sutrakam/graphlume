package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/diffmini"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/prune"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- coverage gate
//
// A RELATIONSHIP ANSWER IS ONLY AS GOOD AS THE RESOLUTION BEHIND IT.
//
// callers, references, impact and tests all answer the
// same underlying question — what connects to this symbol — and all of them
// read the same graph. When most of a repository's references were never bound
// to a definition, that graph is a minority report, and three callers rendered
// in a tidy list look exactly like three callers rendered from complete data.
// The response has to say which one it is BEFORE the list, not merely append a
// caveat after it.
//
// The philosophy and the mandatory wording live in internal/capability's
// Completeness, which every capability report already embeds. This gate is the
// MCP-side trigger for that same mechanism, not a second one: the caveat text
// it emits is capability.LowerBoundCaveat verbatim, so the two cannot drift.

// The gate itself is in signal.go: coverage, Reliability and OverallSignal.

// Tool argument types.
//
// The SDK infers each tool's JSON Schema from these structs, and the
// `jsonschema` tags become the descriptions an agent reads when deciding which
// tool to call. They are therefore part of the product surface, not comments:
// a vague description produces a wrong tool choice, which costs a whole round
// trip.

type emptyArgs struct{}

type fileOutlineArgs struct {
	Path string `json:"path" jsonschema:"File path to outline (relative to repo root or absolute). Prunes implementation bodies to reduce token size while preserving all types, structs, interfaces, signatures, and the first line of each comment. Files outside the repository and files under .graphlume/ or .git/ are refused."`
}

type minimizeDiffArgs struct {
	Diff string `json:"diff" jsonschema:"Unified diff text (e.g. git diff output) to compress into a structured, token-efficient representation."`
}

type symbolArgs struct {
	Name   string `json:"name,omitempty" jsonschema:"Symbol name, e.g. 'TransactionService'. Omit it and pass within and/or kind to list the definitions there, paged."`
	Kind   string `json:"kind,omitempty" jsonschema:"Only this kind: class, interface, function, method, field, constant, type_alias."`
	Within string `json:"within,omitempty" jsonschema:"Only definitions in this file or directory, e.g. 'src/'."`
	Offset int    `json:"offset,omitempty" jsonschema:"Rows to skip; the answer names the next offset."`
	Match  string `json:"match,omitempty" jsonschema:"exact (default: the whole name, not a substring), prefix or fuzzy (prefix, substring and near-miss spellings, best first)."`

	minConfidenceArg
	fieldsArg
}

// symbolRefArgs selects one definition: by name, and by path and line when the
// name is shared.
type symbolRefArgs struct {
	Name string `json:"name" jsonschema:"Symbol name, e.g. 'updateStatus'."`
	Path string `json:"path,omitempty" jsonschema:"File or directory of the definition, to choose between namesakes."`
	lineArg

	minConfidenceArg

	freshArg
}

// definitionArgs is symbolRefArgs with whole, which definition alone takes.
type definitionArgs struct {
	symbolRefArgs
	Whole bool `json:"whole,omitempty" jsonschema:"Every line of the definition, not an excerpt."`
}

// getDefinition is the definition tool: getSymbol, or readSymbol when asked
// for the whole of it.
func (s *Server) getDefinition(ctx context.Context, req *sdk.CallToolRequest, args definitionArgs) (*sdk.CallToolResult, *Response, error) {
	if args.Whole && strings.TrimSpace(args.Name) != "" {
		return s.readSymbol(ctx, req, readSymbolArgs{Tool: "definition", Name: args.Name, Path: args.Path, Line: args.Line})
	}
	return s.getSymbol(ctx, req, args.symbolRefArgs)
}

// relationArgs is symbolRefArgs for a tool that lists the relationships of the
// selected definition, and so can be paged.
type relationArgs struct {
	Name string `json:"name" jsonschema:"Symbol name whose relationships you want."`
	Path string `json:"path,omitempty" jsonschema:"File or directory of the definition, to choose between namesakes."`
	lineArg

	minConfidenceArg
	pageArg
	fieldsArg
}

// siteArgs is relationArgs for the two tools whose rows are sites in the
// code (callers, references), which can be narrowed by where the
// site is.
type siteArgs struct {
	relationArgs
	Within       string `json:"within,omitempty" jsonschema:"Only sites in this file or directory (e.g. 'src/'); the first line and verdict then describe those alone."`
	ExcludeTests bool   `json:"exclude_tests,omitempty" jsonschema:"Leave out sites in test files; the first line and verdict then describe the rest."`
}

// minConfidenceArg carries the confidence floor every confidence-bearing tool
// offers.
//
// EMBEDDED RATHER THAN REPEATED. The jsonschema tag is the sentence an agent
// reads before it decides what to pass, so it is product surface; Go struct
// tags cannot reference a constant, and a copy per tool would drift until two
// tools described the same parameter differently — which is worse than not
// offering it, because the agent cannot tell which description is true.
//
// The floor is a floor, not a preference: results below it are omitted and the
// omission is reported in the response notes (see floorNote). A filter that
// silently drops evidence would be worse than no filter.
//
// A tool whose items carry NO confidence tier must not embed this. Accepting a
// parameter that changes nothing tells the agent its answer was filtered when
// it was not. minConfidenceSurface in minconfidence_test.go records that
// decision per tool and fails the build when a new tool leaves it unmade.
type minConfidenceArg struct {
	MinConfidence string `json:"min_confidence,omitempty" jsonschema:"Lowest confidence to return: exact, high, medium or low (default). Pass high for automated edits and blast radius."`
}

// contextMinConfidenceArg is like minConfidenceArg for tools whose default
// floor is medium rather than low (plan).
type contextMinConfidenceArg struct {
	MinConfidence string `json:"min_confidence,omitempty" jsonschema:"Lowest confidence to return: exact, high, medium (default) or low. Pass high for automated edits and blast radius."`
}

// precisionMinConfidenceArg is context's floor, whose default is
// precisionFloor: low relationships are left out unless asked for.
type precisionMinConfidenceArg struct {
	MinConfidence string `json:"min_confidence,omitempty" jsonschema:"Lowest confidence to return: exact, high, medium (default) or low. Pass low to see low ones, or high for proven and strong ones only."`
}

// hubDegreeLimitArg carries the hub bound offered by the traversal-backed
// tools.
//
// EMBEDDED RATHER THAN REPEATED, for the same reason minConfidenceArg is: the
// jsonschema tag is the sentence an agent reads before deciding what to pass,
// and a copy per tool would drift until two tools described the same parameter
// differently.
//
// A tool whose answer does NOT come from a graph traversal must not embed this.
// The limit refuses to expand THROUGH a wide node, so a tool that answers from
// a single registry query has no expansion to refuse — accepting the parameter
// there would tell an agent its blast radius was bounded when nothing was
// bounded at all. hubPruneSurface in hubprune_mcp_test.go records that decision
// per tool and fails the build when a new tool leaves it unmade.
type hubDegreeLimitArg struct {
	HubDegreeLimit int `json:"hub_degree_limit,omitempty" jsonschema:"Do not expand THROUGH a symbol with more than this many edges. Default 0 (off). Set it (start at 50) when a result is enormous because the walk crossed a logger, util or base class; pruned symbols are still listed and counted, their neighbours not explored."`
}

// parseHubDegreeLimit validates the wire value.
//
// Zero is not an error: it means the caller expressed no preference, which is
// exactly "no pruning" and is what every existing caller already gets. A
// NEGATIVE value IS an error rather than a silent zero — a caller who wrote -1
// has a bug, and quietly answering the unbounded question would return a wider
// blast radius than was asked for while looking like a success.
func parseHubDegreeLimit(n int) error {
	if n < 0 {
		return argumentError{
			msg:  fmt.Sprintf("hub_degree_limit %d is negative", n),
			hint: "Pass hub_degree_limit as a positive edge count, or omit it to disable pruning.",
		}
	}
	return nil
}

// parseMinConfidence maps the wire value onto a tier.
//
// An empty value is not an error: it means the caller expressed no preference,
// which is exactly ConfidenceLow, the floor that admits everything. An
// unrecognised value IS an error — silently treating "hgih" as "no threshold"
// would hand an agent low-confidence edges it explicitly tried to exclude.
func parseMinConfidence(raw string) (model.Confidence, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return model.ConfidenceLow, nil
	}
	c := model.Confidence(trimmed)
	if !c.Valid() {
		return "", argumentError{
			msg:  fmt.Sprintf("unknown confidence %q: use exact, high, medium or low", clipEchoed(raw)),
			hint: "Pass min_confidence as exact, high, medium or low, or omit it.",
		}
	}
	return c, nil
}

// parseImpactFloor decodes the floor for impact alone.
//
// Absent must stay the ZERO value here, not low. impact.AnalyzeWith applies
// impact.DefaultMinConfidence (medium) to an unset floor, so mapping "no
// preference" onto low would widen every existing caller's blast radius and
// weaken the risk score computed from it — precisely what adding an optional
// parameter must never do. The decoding itself is still parseMinConfidence's;
// only the empty case differs, because only the default differs.
func parseImpactFloor(raw string) (model.Confidence, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return parseMinConfidence(raw)
}

// precisionFloor is the confidence floor context and pack apply when the
// caller names none: low relationships are left out unless asked for. It is
// the sweep's best point (contextsweep_test.go): medium kept the recall of
// low, while high lost a table reached only through a medium edge.
const precisionFloor = model.ConfidenceMedium

// parseContextMinConfidence is the floor of context and pack: precisionFloor by default,
// exactly what the caller names otherwise.
func parseContextMinConfidence(raw string) (model.Confidence, error) {
	if strings.TrimSpace(raw) == "" {
		return precisionFloor, nil
	}
	return parseMinConfidence(raw)
}

// floorNote is the one sentence a filtered response says about its own filter.
//
// Shared, because a short answer that does not admit it was filtered is read
// as "nothing further exists" — and two tools phrasing this separately would
// end with one of them not saying it at all.
//
// Gated on dropped, not merely on minConf being set. A floor that admits
// everything it was handed (dropped == 0) has filtered nothing, and "lower-
// confidence results exist but were omitted" is false in that case — provably
// so at symbol when the only match already meets the floor, and
// self-contradictory at context, which would append "0 item(s)
// were dropped by this floor" to the very sentence claiming an omission.
// Saying nothing when dropped is 0 is the chosen behaviour over saying
// something true-but-vacuous ("the floor was applied and excluded nothing"):
// every other Response note here exists to change what the reader does next,
// and a floor that changed nothing has no action to prompt.
//
// dropped is a caller-supplied exact count, not a boolean, so the sentence
// can name how many were left out instead of merely asserting that some were.
func floorNote(minConf model.Confidence, dropped int) string {
	if dropped <= 0 {
		return ""
	}
	return fmt.Sprintf(
		"Filtered to confidence %q and above: %d lower-confidence result(s) were omitted; re-run with min_confidence=\"low\" to see them.",
		minConf, dropped)
}

// weakConfidenceNote is the warning advisory note attached when results include
// medium- or low-confidence edges/results, which have high false positive rates in empirical
// benchmarks (up to 94.3% on medium, up to 100% on low). It informs agents to pass min_confidence='high'.
func weakConfidenceNote(weakCount int) string {
	if weakCount <= 0 {
		return ""
	}
	return fmt.Sprintf(
		"Note: %d result(s) are medium or low confidence (heuristic inference with higher error rates). Pass min_confidence='high' to restrict to compiler-verified and high-precision edges.",
		weakCount)
}

// countWeakConfidence returns the count of items whose confidence tier is medium or low.
func countWeakConfidence(items []Item) int {
	weak := 0
	for _, it := range items {
		if it.Confidence == string(model.ConfidenceMedium) || it.Confidence == string(model.ConfidenceLow) {
			weak++
		}
	}
	return weak
}

func isWeakConfidenceNote(n string) bool {
	return strings.Contains(n, "medium or low confidence (heuristic inference with higher error rates)")
}

// attachWeakConfidenceNote ensures the response carries an up-to-date advisory note
// if any medium- or low-confidence items are present in r.Items.
func (r *Response) attachWeakConfidenceNote() {
	if r == nil {
		return
	}
	var filtered []string
	for _, n := range r.Notes {
		if !isWeakConfidenceNote(n) {
			filtered = append(filtered, n)
		}
	}
	if note := weakConfidenceNote(countWeakConfidence(r.Items)); note != "" {
		filtered = append(filtered, note)
	}
	r.Notes = filtered
}

// atLeastConfidence keeps the definitions a caller can defend at minConf.
//
// A symbol whose recorded confidence is unrecognised or empty ranks 0 and is
// therefore dropped by ANY explicit floor. That is the honest reading: the
// caller asked for facts GraphLume can defend to a stated tier, and an ungraded
// row is not one.
func atLeastConfidence(syms []registry.SymbolHit, minConf model.Confidence) ([]registry.SymbolHit, int) {
	if minConf == "" || minConf == model.ConfidenceLow {
		return syms, 0
	}
	kept := make([]registry.SymbolHit, 0, len(syms))
	for _, sym := range syms {
		if model.Confidence(sym.Confidence).AtLeast(minConf) {
			kept = append(kept, sym)
		}
	}
	return kept, len(syms) - len(kept)
}

// belowFloorOnly is the recoverable "the name exists, but not at this tier"
// answer.
//
// Distinct from missingSymbol on purpose: "no such symbol" and "no symbol you
// would accept" lead an agent to opposite next steps, and answering both with
// the first would send it looking for a spelling mistake that is not there.
func (s *Server) belowFloorOnly(ctx context.Context, req *sdk.CallToolRequest, runID int64, status, name string, minConf model.Confidence, dropped int) (*sdk.CallToolResult, *Response, error) {
	return s.guide(ctx, req, runID, status,
		fmt.Sprintf("No definition of %q at confidence %q or above.", name, minConf),
		fmt.Sprintf("%d definition(s) of this name are indexed below that floor. The symbol exists; "+
			"GraphLume simply cannot defend it at the tier you asked for. Re-run with a lower "+
			"min_confidence to see them.", dropped))
}

// toolDescriptions is the single source for every registered tool's
// description.
//
// These are PROMPTS, not documentation. The model reads them before choosing a
// tool and will not read anything else. Each one states: when to prefer this
// tool over grep, what the result does and does not prove, and what to do
// next. The tests in descriptions_test.go assert those properties hold, and
// assert that every tool this package can register has an entry here — a
// tool with no entry ships with an empty description, which steers the model
// less than a bad one would.
func toolDescriptions() map[string]string {
	return map[string]string{
		"policy": "Check the repository's own policy rules (policy: in .graphlume.yml) against the change between two " +
			"git revisions and the index: how many symbols a change puts at risk, new dependency cycles, " +
			"architecture violations and API contract findings, each with its evidence and confidence. Use it before " +
			"merging, or to see what the repository forbids. It reports a verdict; it changes nothing. A repository " +
			"with no policy block has nothing to check, and the answer says so rather than passing.",

		"arch": "Check the code against the architecture the repository DECLARES in .graphlume.yml: components, the " +
			"dependencies allowed between them, and every crossing and violation with the file and line that " +
			"proves it. Components are declared, never inferred, so a repository that declares none gets no " +
			"findings and the answer says so. Use it to see whether a change breaks a boundary the team set.",

		"deps": "List the dependencies the project declares in its manifests (go.mod, package.json, pom.xml, " +
			"build.gradle, requirements.txt, pyproject.toml, Cargo.toml) and how many indexed files import each. An " +
			"unused dependency is a prompt to check, not a verdict: a package can be loaded by reflection or " +
			"imported under another name. Declared dependencies only, and no vulnerability data; see vulns.",

		"licenses": "Report the licence of each third-party dependency the project declares, from files already on " +
			"this machine: the dependency's own metadata (installed package.json, package-lock.json, a project " +
			"virtualenv's METADATA, the Cargo, Maven and Gradle caches), then licence files in the Go module cache, " +
			"vendor/ and node_modules identified by a built-in classifier. Each row gives an SPDX licence, its source, " +
			"the evidence path and a confidence (exact, high, medium, low); a licence not found locally is unknown " +
			"with the reason, never guessed from a name. Nothing is downloaded and nothing is run.",

		"vulns": "Check the declared dependencies, and the packages their lockfiles record, against OSV-format advisories you supply as files inside the " +
			"repository, and say for each match what the index shows about its use: affected version, and " +
			"whether the code imports the package or references a symbol the advisory names. Nothing is " +
			"downloaded and no advisories are built in; without any, the answer says nothing was checked. A " +
			"version that could not be compared is reported as such, never as unaffected. Missing or stale advisory data is reported as such (advisory_data.status), never as a clean result.",

		"sbom": "Produce the CycloneDX software bill of materials of the dependencies the project declares, each " +
			"with a package URL and the exact version its manifest or lockfile states, or a statement that no " +
			"single version is known. Declared dependencies only: packages that only a lockfile names are not " +
			"listed, and the document says so. The structured result holds the document under report, unless it is over 256 KiB, when it is left out and the answer says so.",

		"events": "List the event bus topics the code publishes to or consumes from (Kafka, RabbitMQ, SQS, SNS, " +
			"Pub/Sub, JMS), each with its producers and consumers: the function, file, line and confidence of every " +
			"site. Use it to see who reads what a service emits before changing a message. Topics are recognised " +
			"from broker client calls in the code; a topic named only in configuration or built at run time is not " +
			"listed, and a topic with no producer here may be published by another service. Filter with topic or broker.",

		"upkeep": "Report what keeps this index current and proven: how far the compiler indexers that turn very likely " +
			"into proven have got, whether git hooks or graphlume watch re-index the code, whether Claude Code is " +
			"registered to call GraphLume here, whether an estate file is configured and readable, and this " +
			"project's running GraphLume processes. Reads files only; changes nothing.",

		"rundiff": "Compare two runs recorded in this index, by content identity rather than by line: definitions " +
			"added, removed, moved or orphaned; relationships added, removed or re-graded; routes whose handler " +
			"changed; tables that gained or lost a reader or writer. Name each run by its id or commit SHA. An index " +
			"usually holds one run, since each re-index replaces the last; the refusal lists the runs it has.",

		"tour": "A reading order for an unfamiliar codebase: the HTTP routes with a bound handler and the main " +
			"functions, each followed by what it calls, breadth first, from relationships the index holds at the " +
			"confidence asked for. Entry points that reach the most come first. Nothing is guessed and no model is " +
			"used; a program with no recognised entry point gets none.",

		"adr": "List the architecture decision records the repository keeps (docs/adr, docs/decisions and the other " +
			"conventional places), or show the ones matching a number or part of a title. An ADR is why a choice " +
			"was made; it is evidence of a decision, not of the current state of the code, which only the graph " +
			"can tell you. Use it before changing something a record says was chosen on purpose.",

		"lessons": "Report what the recorded task lessons say the context keeps missing, and what keeps helping: the " +
			"symbols and files named most often. Lessons are a local memory of outcomes recorded with the " +
			"command line, and this only reads them. An empty report means none are recorded, not that the " +
			"context is complete.",

		"structure": "Folder-level map of the repository: one row per folder with its files, definitions, " +
			"how many relationships leave it and reach it from other folders, how much of its code a test reaches, " +
			"who has recently changed it, and a relative risk grade, plus the relationships between folders by " +
			"confidence tier. Use it to see how a repository is organised and which folders depend on which, before " +
			"choosing where to look; use impact or callers for one symbol. A folder holding a go.mod, package.json, " +
			"pyproject.toml or similar manifest is marked a module. Counts are of the indexed files only, and a " +
			"relationship the index could not bind is not counted, so a folder that shows no inbound calls may still " +
			"have callers.",

		"overview": "Call this to ORIENT in a repository you do not know yet; to start a task, call context " +
			"instead. Reports what the project is, how much of it is indexed, its languages, and how much " +
			"of the code GraphLume could resolve. The resolution figure is the important one: it says " +
			"whether relationship answers for this repo are trustworthy or mostly inferred. Do not guess " +
			"at coverage — this tool states it.",

		"search": "Full-text search across indexed source. Prefer it over your own grep: it returns the paths " +
			"of the matching files, best match first, at a fraction of the context. Use it when you know " +
			"roughly what you are looking for but not where it lives, and to confirm any relationship " +
			"result that came back empty, incomplete or low-confidence. For a vague or plain-English " +
			"query, pass 3-8 identifier names the code likely uses in expand.",

		"symbol": "Locate a symbol's definition by name. Faster and more precise than search when you know the " +
			"identifier. Every definition of the name is listed with its file and line; when there are " +
			"several, pass one row's `path` and `line` to the other tools to choose it. If this returns " +
			"nothing, the symbol may still exist under another name or in an unindexed file — fall back " +
			"to search rather than concluding it is absent.",

		"definition": "Get a symbol's definition with a bounded source excerpt and its immediate relationships. " +
			"Call this after symbol instead of reading the whole file. A truncated excerpt says so; " +
			"whole=true returns the full body.",

		"read_symbol": "Read one symbol whole: every line of its definition, verbatim, from the file as it is on disk, with " +
			"the symbol_hash an edit can name so it is refused if the symbol changed meanwhile. Use it before editing, " +
			"in place of reading the file. When several definitions share the name, pass path and line. A symbol too " +
			"long for one answer is kept, and the answer names the sandbox_id to read the rest with.",

		"memory_search": "Find what earlier agents noted about this code: gotchas, decisions, bug fixes and patterns, each tied to " +
			"a symbol or a file and marked stale once that code changed. query takes words (without it, the newest notes); " +
			"within narrows to a directory or file and kind to one type (note, gotcha, decision, bugfix, pattern). Rows carry the " +
			"start of each note; pass one's number as name for all of it. A note is what an agent wrote, not proved by the index.",

		"sandbox_query": "Read part of an output that was kept because it was too long to show: a command's log or a cut " +
			"answer. sandbox_id names it; without one the kept outputs are listed. kind is summary (the default; grep when query is given), head, tail, " +
			"lines (limit lines from line), grep (lines matching the regular expression in query) or json (the value at " +
			"the path in query, such as packages[0].name; without query, the document's shape). Credentials were removed when it was kept.",

		"explore": "Deep-dive on a symbol in one call: its definition (whole when 80 lines or fewer), covering tests, " +
			"upstream callers (each with a confidence tier: 'exact' is compiler-proven; 'high', 'medium', " +
			"'low' are inferred), downstream callees, blast-radius impact reach and linked HTTP routes. " +
			"An empty callers result is ambiguous and does not prove absence of callers; confirm with " +
			"search.",

		"references": "Find where a symbol is used. Every result carries a confidence tier: 'exact' is " +
			"compiler-proven; 'high', 'medium' and 'low' are inferred and may be wrong. Pass " +
			"min_confidence='high' when a wrong result costs more than a missing one. CRITICAL: an EMPTY " +
			"result is ambiguous — nothing may reference this symbol, or GraphLume could not resolve the " +
			"references that exist. Never conclude a symbol is unused from an empty result; confirm with " +
			"search.",

		"callers": "Find the functions and methods that call a symbol — the callers, not merely the files " +
			"mentioning it. Use before changing a signature or behaviour. Every result carries a " +
			"confidence tier: 'exact' is compiler-proven; 'high', 'medium' and 'low' are inferred and may " +
			"be wrong. Pass min_confidence='high' for only the bindings GraphLume can defend. CRITICAL: " +
			"an EMPTY result is ambiguous and unresolved calls are reported separately, so absence of " +
			"callers here is NOT evidence the symbol is dead. Confirm with search before deleting " +
			"anything.",

		"rename": "Plan a symbol rename. Returns the edit SITES — a file and a line each, with " +
			"no column — split into 'apply' (confidence 'exact': a compiler proved the binding) and " +
			"'review' (GraphLume inferred the binding and may be wrong). You must locate the " +
			"identifier on each line yourself; a line may contain it more than once or as part of a " +
			"longer name. WRITES NOTHING. The plan is never " +
			"complete: references GraphLume could not resolve are absent and are not reported as " +
			"absent, so after applying it, run search for the old name to find bindings that " +
			"were missed entirely.",

		"context": "Call this BEFORE EDITING, before exploring the repository by hand (overview orients; this plans a " +
			"change). Give it the task in plain English and it returns the " +
			"minimum set of files, symbols, tests and database tables the change touches, found by " +
			"walking the call graph rather than by keyword matching. Every item states why it is there, " +
			"and notable near-misses are listed with why they were excluded. Prefer it over grepping, and " +
			"over search and symbol unless you are looking up one known symbol. For a vague or " +
			"plain-English task, pass 3-8 identifier names the code likely uses in expand. " +
			"Items give file and line range, with no source " +
			"unless view is bodies; relationships below medium confidence are left out unless " +
			"min_confidence asks for them.",

		"impact": "Before changing a symbol, find out what depends on it. Separates DIRECT " +
			"callers (a proven call edge) from INDIRECT reach and from dispatch rows the runtime MAY " +
			"execute but no call site proves, and names what it CANNOT see — dynamic dispatch, " +
			"unresolved references, traversal limits. The risk level is 'unknown', never 'low', when " +
			"the callers could not be determined, and the first line says so. The result is a LOWER " +
			"BOUND: treat an empty or short result as 'nothing found', never as proof that changing " +
			"the symbol is safe. Before a signature change, pass enumerate: true for every direct site " +
			"at every confidence, bucketed compiler_proven (exact), review_required (high, medium) and " +
			"low_confidence (low, listed, never dropped), with a count per bucket. Before an edit, mode " +
			"dry_run with planned_symbols and planned_files names the callers to update, routes, tables, " +
			"configuration keys, governing policy rules, sibling worktree conflicts and the minimal test " +
			"command in one answer.",

		"patch": "Dry-run a change before writing it: pass a unified diff (one or more files), or one " +
			"file's path and full new content. Lists the callers that removed or re-signed definitions " +
			"would break, and for Go type-checks the patched packages and their importers in memory and " +
			"names every line that would stop compiling. Nothing is written.",

		"preview_edit": "Preview one file's edit before writing it: pass the file's path and the full content you " +
			"propose. Lists the callers the change would break (removed definitions, changed parameter " +
			"counts) and, for Go, every line that would stop compiling. Nothing is written to disk.",

		"tests": "Find the tests covering a symbol, and which signal found each one — a proven " +
			"call edge is far stronger evidence than a matching filename, and the response names which " +
			"you got. Use before changing behaviour, to know what to run. A symbol reported as " +
			"untested is a positive finding, not silence; when the calls to the symbol could not be " +
			"bound the answer says UNKNOWN instead, and means it.",

		"endpoints": "List the HTTP endpoints this service exposes, with the handler that " +
			"serves each one and where it is declared. Routes are recognised from the framework's own " +
			"syntax — a Spring annotation, a Go router registration, a FastAPI or Flask decorator, an " +
			"Express member call — never from a string that merely looks like a path, which is what " +
			"keeps a log message mentioning 'GET /users' out of the result. Pass method to filter to " +
			"one HTTP verb, query to match part of a path or handler name, within to keep one folder; " +
			"the answer is paged (limit, offset, next_offset) and states the total. An OpenAPI spec's operations no route serves are listed as spec_operation. " +
			"Client-side page routes (vue-router, Angular Router, React Router, React Navigation, Next.js and SvelteKit pages) are listed apart as ui_route, method PAGE, with the component each shows. NOT covered: GraphQL schemas, gRPC service definitions " +
			"and API-gateway configuration — a service defined entirely in those reports no endpoints " +
			"here, which is a coverage limit, not a finding about the code. Prefer this over grepping " +
			"route decorators by hand.",

		"tables": "Report which code reads and which code writes each database table, with " +
			"per-table read/write counts. Pass table to look up one table by name, query to match part " +
			"of a name, or within to count only the code in one folder; the answer is paged (limit, " +
			"offset, next_offset) and states the total. READ and WRITE are " +
			"counted separately: 'what touches this table' is a weaker question than 'what writes it', " +
			"and the second is the one to check before changing a column. A table no migration here " +
			"declares is still reported — that is the normal shape of a service reading a database " +
			"another service owns. Some statements are assembled at run time; the response says how " +
			"many, because whether that exact statement executes as written cannot be established by " +
			"a static read. With table, the answer also lists the table's columns as each schema source states them: " +
			"high for a schema.sql or structure.sql snapshot, a Prisma model or an ORM entity; medium for a " +
			"column a migration creates or adds and low for one it alters, drops or renames away, both with the " +
			"caveat incremental_migrations_not_replayed, since migrations are read one by one and never replayed. " +
			"Prefer this over grepping for SQL string literals or ORM calls: those are " +
			"exactly the queries this scan may also miss, and this tool says so instead of reporting a " +
			"false all-clear.",

		"coverage": "Ask this when a callers, references or impact " +
			"result came back shorter than you expected, BEFORE concluding anything from it. It " +
			"reports how many of this index's references were actually bound to a definition, and " +
			"names the two populations excluded from that rate: the ambiguous ones, where several " +
			"definitions matched and GraphLume refused to guess, and the ones that matched nothing " +
			"here at all, which are mostly library calls. A low figure means every relationship " +
			"answer from this index is a LOWER BOUND drawn from a minority of the evidence — an " +
			"empty result then tells you about the index, not about the code — and the response " +
			"names the command that raises it. Takes no arguments.",

		"config": "Look up one configuration key by name: where it is declared and how many " +
			"places read it, joined into a single mismatch check. Without key it lists every key, a " +
			"page at a time, each with where it is declared, how often it is read and its status " +
			"(undeclared, unread or declared), undeclared first; filter with query and status. The two findings worth acting on are " +
			"a key READ but nowhere DECLARED — the way a service fails at start-up — and a key " +
			"declared and never read, which is either dead configuration or a lookup this scan cannot " +
			"see. VALUES ARE NEVER READ: no field in the response can hold one, so a wrong redaction " +
			"rule cannot leak one either; a key whose name looks like a credential is labelled " +
			"sensitive by name alone. With key it lists every declaration and every reader (site, symbol, " +
			"confidence). Declarations come from .env, YAML, JSON, TOML, .properties, container " +
			"environments, Terraform variables and Helm values; a key assembled at run time is not seen, " +
			"which is a coverage limit, not a finding. Prefer this over grepping for the key string.",

		"outline": "Get a token-efficient structural outline of a source file by pruning " +
			"implementation bodies while preserving all imports, types, interfaces, structs, function " +
			"signatures, and the first line of each comment. Use this instead of reading an entire large file when you only " +
			"need to inspect declarations, API contracts, or symbol signatures. The answer reports the " +
			"reduction it measured.",

		"diff": "Alias of compress_diff, kept for one release so a client that learnt the old name keeps working: " +
			"it compresses a unified git diff in the same way. Call compress_diff in new code.",

		"compress_diff": "Compress unified git diffs into structured, token-efficient representations. " +
			"Strips redundant index hashes and file timestamps, extracts enclosing symbol headers, and " +
			"collapses unchanged context runs to minimize context token usage. Use this when analyzing " +
			"pull requests, patches, or git diffs to preserve context window space.",

		"plan": "Generate an ordered change plan for a symbol: the direct callers the index " +
			"bound, a risk level, the test files found to cover it, and the steps in order. Use it " +
			"before modifying or refactoring existing code. The callers are the ones GraphLume could " +
			"bind: when they could not be determined the risk is 'unknown' and the first line says so.",

		"blindspots": "Audit the repository for code intelligence blindspots and hidden risks. " +
			"Detects unresolved external and internal calls, untested critical functions with high fan-in, " +
			"unmapped HTTP endpoints, orphan database tables, missing config declarations, and unparsed files. " +
			"Use this to audit codebase health and find coverage gaps.",

		"changes": "Find out what a range of commits puts at risk: the symbols the change touched, " +
			"everything those can reach, and the tests among them. Use it to review a branch or a pull " +
			"request before merging, or to check your own work before you push — pass the base branch " +
			"and, optionally, the head. Changed symbols are listed first, then the tests that reach them " +
			"(run those first), then the other code within reach, each with its confidence tier. It " +
			"reads the index as built: if the index is older than the head of the range, symbols added " +
			"since are missing and the response says so. To ask about ONE symbol, use impact. " +
			"Needs a git repository.",

		"owners": "Find who has recent context on the code a change would touch: the people who " +
			"have lately changed the symbols a change to this one can reach, ranked by how much of " +
			"that code they have worked on. Use it to suggest a reviewer for a pull request, or to " +
			"find who to ask before changing unfamiliar code. It reports who CHANGED the code " +
			"recently, read from git history, and not who owns it or must approve it: someone in " +
			"CODEOWNERS may be absent. Names only; email addresses are never returned. Needs a git " +
			"repository.",

		"busfactor": "List the directories where recent work is concentrated in the fewest " +
			"people, most concentrated first. For each it gives the bus factor (the smallest number of " +
			"people whose commits make up at least half of the recent commits there), the share held by " +
			"the largest contributor and how long ago they last changed it. Use it to find code that one " +
			"person carries before planning a handover, a review rota or a risky change, or pass 'path' " +
			"to ask about one part of the repository. It counts who CHANGED the code in the commits " +
			"read, not who understands it. People are the author names git recorded, never merged and " +
			"never with an email address. A shallow clone or a squash-merge workflow distorts the " +
			"figures, and directories with too few commits are counted but not measured: an empty list " +
			"means nothing could be measured, not that knowledge is well spread. Needs a git repository.",
		"estate": "Ask across the repositories of a multi-repository estate, the members named in " +
			"its estate file. action 'links' lists what crosses between members: an outbound HTTP call " +
			"answered by a route another member declares, a database table more than one member " +
			"touches, and a Go call into a module another member defines (functions and methods), " +
			"with the version warnings for each importer and provider. action 'callers' lists who calls " +
			"symbol (member:name, e.g. 'lib:Do') in its own member and in the others; action 'impact' " +
			"walks what depends on it across members to depth hops. Every row names its member and " +
			"carries a confidence; a row that crosses a repository boundary is never exact, because " +
			"route matching is a heuristic and no compiler checked two repositories together. A member " +
			"whose index cannot be read is named in the notes and the others still answer. The answer " +
			"is a lower bound: an empty result means nothing was found, not that nothing crosses.",
		"stats": "Report what this session has used so far: the calls and failures per tool, " +
			"the size of the answers in bytes and estimated tokens, the time spent answering, and " +
			"what the exposed tool definitions cost on every request. Use it when asked what " +
			"GraphLume cost a session. It reports usage and never a saving: token figures are " +
			"estimates (bytes / 4), and nothing here compares against working without GraphLume. " +
			"Counts cover the current session only and leave out this call.",

		"prompt": "Opt-in automatic prompt grounding: enrich a short or ambiguous task prompt with " +
			"candidate symbols (each with its own confidence; only a compiler-proven one is exact), " +
			"verification tests, and uncommitted diff scope from the index " +
			"under strict timeout and token bounds. Off unless the user turned it on " +
			"(prompt_grounding.enabled in the user config, or GRAPHLUME_PROMPT_GROUNDING=1); " +
			"when off, the task comes back unmodified with reason disabled.",

		"handoff": "Generate a deterministic, token-budgeted session handoff capsule from the working " +
			"tree's git diff and the index: the indexed definitions it changed (deleted ones first), " +
			"their direct callers split into compiler-proven (exact) and inferred (high, medium, low: " +
			"leads to verify), the tests to run, changes no indexed definition covers, and every changed " +
			"file. Lines are mapped onto definitions only when the diff is against the revision the index " +
			"was built at, each file on the side the index holds (committed or working-tree content); " +
			"otherwise it says line_mapping_unaligned and lists files only. An empty caller " +
			"or test section is unresolved, not absent. The full lists are in the structured result under handoff.",

		"taint": "Find call paths from an entry point (a handler a route is bound to, or a ServeHTTP " +
			"method) to a dangerous call (command execution such as exec.Command or subprocess.run; SQL " +
			"execution such as db.Exec or cursor.execute) with no sanitizer on the way, following CALLS " +
			"edges only. Sinks are matched by qualified name, never by a substring. A finding is a call " +
			"path, not a proven data flow: treat it as a lead to inspect. Confidence is the weakest edge " +
			"on the path, high at most and never exact. Calls the index could not bind (libraries, " +
			"interfaces, reflection, eval) are not followed and are listed in the notes, so an empty " +
			"result means unresolved, not clean. By default it walks only the entry points that reach " +
			"a changed file (the files named, else the working tree's changes); scope 'full' walks " +
			"every entry point.",

		"skeleton": "Alias of outline, kept for one release so a client that learnt the old name keeps working: " +
			"it returns the same signature-only view of one file. Call outline in new code. Formats it cannot " +
			"prune (Markdown, YAML) come back unchanged; each answer reports its own measured byte reduction.",

		"stacktrace": "Resolve a pasted stack trace (Go panic or goroutine dump, Java or Kotlin exception, " +
			"Python traceback, V8 stack) against the index. Each frame is owned (tied to one indexed file, " +
			"with the definition its line falls in, that definition's declaration and the tests that reach " +
			"it), ambiguous (several indexed files match equally well; unresolved, candidates listed), " +
			"external (standard library or a dependency) or unmatched (no indexed file; not proof it is " +
			"third-party). Container and CI prefixes are stripped by the longest path suffix shared with an " +
			"indexed file; Java and Kotlin frames resolve through package and class. The innermost owned " +
			"frame of the root cause is the primary suspect. Confidence is high at most, never exact. The " +
			"full resolution is in the structured result under stack_trace.",

		"dependency": "Check a third-party API before you call it: whether a package the repository " +
			"imports declares a symbol, and its signature and first doc line, read from the exact version " +
			"the repository pins (go.mod, package.json with its lockfile, pyproject.toml or requirements " +
			"with theirs) out of the module cache, node_modules or the virtualenv. Use it instead of " +
			"recalling an SDK from memory: package as your code imports it, symbol as Name or Type.method. " +
			"Every row is high confidence: a signature read from the pinned source, not proof that a call " +
			"binds to it. Nothing is ever downloaded; only direct, imported dependencies are indexed. A " +
			"package not filled yet comes back INCOMPLETE and is filled in the background; ask again. An " +
			"empty result is not proof a symbol does not exist when the answer says files were skipped.",

		"precheck": "Check proposed file content in memory before writing it, without touching the disk. " +
			"For Go it is a syntax check only (go/parser, verifier go_syntax): undefined names, types and " +
			"imports are NOT checked, so a pass means the file parses, not that it compiles. Every other " +
			"language comes back unverified (passed null, reason unverified_language), which is not a pass. " +
			"Run the project's own compiler or tests for anything more.",

		"scope": "Brief a task before coding: the entry files (read from the task the way context reads it), " +
			"the tests to run (from the tests capability, strongest evidence first), and a stable block naming " +
			"the files not to open in full (generated, vendored, lock or oversized) and the change hotspots " +
			"among the entry files. An empty test list is unresolved, not absent.",

		"callees": "List what a symbol calls: the definitions inside this repository that its body " +
			"invokes, each with the file and line of the call and how the binding was established " +
			"(exact, high, medium or low). Use it to read a function's dependencies without opening " +
			"the file, or to walk down from an entry point. It lists only calls the index could bind " +
			"to a definition HERE: calls into libraries and the standard library never appear, so an " +
			"empty or short result means 'nothing bound inside this repository', not 'calls nothing'. " +
			"For the opposite direction use callers.",

		"implementations": "List a type's hierarchy in both directions: what implements or extends " +
			"it, directly or through other subtypes, and what it implements or extends itself. Use it before changing an interface, an " +
			"abstract method or a base class, when the callers of the declaration are not the whole " +
			"story because the work happens in the types built on it. Each row carries its confidence " +
			"tier; exact means a compiler index proved the relationship. Only DECLARED relationships " +
			"are visible from syntax, so a Go type that satisfies an interface without naming it is " +
			"absent until a compiler index is imported — an empty result means none declared, not " +
			"none exist.",

		"trace": "Find how one symbol reaches another: the shortest chains of calls and " +
			"references from 'from' to 'to', hop by hop, each hop with its file, line and confidence. " +
			"Use it to answer 'how does this request end up writing that table', to confirm a suspected " +
			"dependency before a refactor, or to explain a blast radius entry you did not expect. Only " +
			"the SHORTEST routes are returned, at most three. No route found is not proof of " +
			"independence: one unresolved call or interface dispatch along the way breaks the chain, " +
			"and the response says so.",

		"deadcode": "List definitions that nothing in the index calls or references, graded by " +
			"how far that can be trusted. 'likely' means the definition is known to be unexported, its " +
			"file parsed cleanly, no unbound reference anywhere is spelled like it and its name appears " +
			"nowhere else in the source text; 'possible' means one of those could not be ruled out, and " +
			"the row says which. Export status is known for Go only, so in other languages nothing is " +
			"graded better than 'possible'. Only 'likely' is returned unless you ask. Use it to find cleanup candidates " +
			"or to check whether code you are about to maintain is reachable at all. NEVER delete on " +
			"this evidence alone: reflection, dependency injection, framework registration and other " +
			"repositories all reach code without a reference this index can bind, so search for the " +
			"name first. Tests, entry points and, by default, exported definitions are left out; a " +
			"route handler or event consumer is never 'likely'. Pass include_test_only to also get, " +
			"as a separate section that is never 'likely', definitions whose only callers are tests.",

		"deprecated": "List the definitions their authors marked deprecated (a Go 'Deprecated:' paragraph, " +
			"@Deprecated, JSDoc @deprecated, C# [Obsolete], Rust #[deprecated], Python warnings.deprecated) " +
			"and, under each, the callers the index still holds, graded by confidence tier. Use it to plan a " +
			"migration off an old API or to check that nothing new started using one. A use the index cannot " +
			"bind (reflection, another repository) is not listed, so no caller shown does not mean none exists.",

		"hotspots": "Rank files by how often they change against how much code they hold, from " +
			"recent git history, and list for each the files that are usually committed with it. Use " +
			"it to decide where a refactor pays back, to see where review attention should go, and — " +
			"through 'changes with' — to find files coupled to the one you are editing even though no " +
			"call or import connects them, which is a dependency impact cannot see. The score " +
			"is relative to this repository and this commit window; it orders the list and is not a " +
			"quality measurement. Needs a git repository.",

		"communities": "Group the repository's files into communities: sets of files whose calls and " +
			"references run between each other more than they run outwards. Use it to see how an " +
			"unfamiliar repository divides before reading it, or to find the files that belong with " +
			"the one you are about to change. Each community comes with a label, a stable id, its " +
			"size, how many relationships stay inside it against how many cross its boundary, and its " +
			"most-referenced files; pass path to partition one part of a large repository. A community " +
			"describes how the indexed code refers to itself today and is NOT a declared architecture. " +
			"Only relationships the index bound are counted, so files that work together can be " +
			"reported apart, or in no community at all, when what connects them is a reference the " +
			"index could not bind; the response says how many those are. No communities found is not " +
			"proof the files are unrelated.",

		"graph": "Execute a guarded, read-only SQL query against the repository's code graph. " +
			"Query the committed-run views, which hold the last finished index and never the rows of a run still being written: " +
			"symbols_v (id, file_id, kind, name, fqn, start_line), files_v (id, path, language), " +
			"committed_edges_v (src_id, dst_id, kind, confidence, source, evidence_file, evidence_line), " +
			"references_v (file_id, name, kind, receiver, start_line), file_edges_v and file_symbols_v. " +
			"The bare tables hold every run, a run in progress included; http_routes and data_access (API routes and " +
			"database access) have no committed view and are read as bare tables. " +
			"file_edges_v holds the edges between files already summed, one row per src_file_id, dst_file_id, " +
			"kind and confidence with the count n, and file_symbols_v each file's definition count n; group " +
			"those by path to compare directories, which stays fast on a large index where grouping edges does not. " +
			"Enables custom topological filtering and multi-hop queries without multi-roundtrip MCP calls.",

		// The front door routes a chosen subset of the tools, not all of them:
		// its schema is held to a measured budget (profilebudget_test.go), so
		// the description says which tools are missing and where they are.
		// It opens with the words an agent's tool search matches (who calls,
		// what breaks, blast radius) and ends with one working call per action
		// (frontdoor_examples.go), which is also where the action names are
		// listed: the action argument's schema does not repeat them.
		"graphlume": "Code intelligence: who calls it (callers), what it calls (callees), its definition (symbol), " +
			"blast radius and what breaks if it changes (impact), tests that reach it (tests), full-text search, " +
			"task context and SQL graph queries. Others, such as changes, owners, and hotspots, need full " +
			"(coverage and the reports need standard or full). Examples (action args): " + frontdoorExampleList() + ".",
	}
}

func (s *Server) registerTools() error {
	allowed := toolFilter(s.deps.Config.MCPProfile, s.deps.AllowTools)
	descs := toolDescriptions()

	addTool(s, allowed, &sdk.Tool{
		Name:        "overview",
		Description: descs["overview"],
	}, s.getProjectOverview)

	addTool(s, allowed, &sdk.Tool{
		Name:        "search",
		Description: descs["search"],
	}, s.searchCode)

	addTool(s, allowed, &sdk.Tool{
		Name:        "symbol",
		Description: descs["symbol"],
	}, s.findSymbol)

	addTool(s, allowed, &sdk.Tool{
		Name:        "definition",
		Description: descs["definition"],
	}, s.getDefinition)

	s.registerExplore(allowed)

	addTool(s, allowed, &sdk.Tool{
		Name:        "references",
		Description: descs["references"],
	}, s.findReferences)

	addTool(s, allowed, &sdk.Tool{
		Name:        "callers",
		Description: descs["callers"],
	}, s.findCallers)

	addTool(s, allowed, &sdk.Tool{
		Name:        "rename",
		Description: descs["rename"],
	}, s.planRename)

	// Endpoint, table and config-key discovery need only the Registry, not
	// the call graph, so they register here rather than in
	// registerCapabilities — an index whose references were never resolved
	// should still answer these, exactly as search and symbol do.
	addTool(s, allowed, &sdk.Tool{
		Name:        "endpoints",
		Description: descs["endpoints"],
	}, s.findAPIEndpoints)

	addTool(s, allowed, &sdk.Tool{
		Name:        "tables",
		Description: descs["tables"],
	}, s.findDBAccess)

	addTool(s, allowed, &sdk.Tool{
		Name:        "config",
		Description: descs["config"],
	}, s.getConfigKey)

	// Registered here rather than in registerCapabilities on purpose: it needs
	// no graph, and the index whose references were never resolved is exactly
	// the index it exists to describe. See resolutionCoverage.
	addTool(s, allowed, &sdk.Tool{
		Name:        "coverage",
		Description: descs["coverage"],
	}, s.resolutionCoverage)

	addTool(s, allowed, &sdk.Tool{
		Name:        "outline",
		Description: descs["outline"],
	}, s.getFileOutline)

	addTool(s, allowed, &sdk.Tool{
		Name:        "compress_diff",
		Description: descs["compress_diff"],
	}, s.minimizeDiff)

	// The old name, kept for one release so a client that learnt it keeps
	// working. It is listed by the full profile only, so it costs the smaller
	// profiles no schema.
	addTool(s, allowed, &sdk.Tool{
		Name:        "diff",
		Description: descs["diff"],
	}, s.minimizeDiff)

	return nil
}

// ---------------------------------------------------------------- overview

// callHint is one sentence telling an agent how to reach tool for purpose on
// this server: the tool itself, the front door's action for it, or, when
// neither is registered, the profile that has it. A hint naming a tool the
// agent cannot call sends it to an endpoint that does not exist.
func (s *Server) callHint(tool, purpose string) string {
	switch {
	case s.hasTool(tool):
		return fmt.Sprintf("Call '%s' %s.", tool, purpose)
	case s.hasTool("graphlume") && slices.Contains(frontdoorActions, tool):
		return fmt.Sprintf("Call graphlume {action: %q} %s.", tool, purpose)
	}
	if p := profileWithTool(tool); p != "" {
		return fmt.Sprintf("The %s profile has '%s' %s; this server does not expose it.", p, tool, purpose)
	}
	return ""
}

func (s *Server) getProjectOverview(ctx context.Context, req *sdk.CallToolRequest, _ emptyArgs) (*sdk.CallToolResult, *Response, error) {
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	counts, err := s.deps.Registry.Counts(ctx, runID)
	if err != nil {
		return failFrom(err, "read index counts: %v", err)
	}
	rs, err := s.deps.Registry.ResolutionStats(ctx, runID)
	if err != nil {
		return failFrom(err, "read resolution stats: %v", err)
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("%s — %d files, %d symbols, %d relationships indexed.",
			s.deps.Config.ProjectName, counts.Files, counts.Symbols, counts.Edges),
	}
	if counts.Headings > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d Markdown headings are indexed for search and not counted as symbols.", counts.Headings))
	}

	if eps, err := s.endpointReport(ctx, runID); err == nil && len(eps) > 0 {
		liveCount := 0
		var samples []string
		for _, e := range eps {
			if !capability.IsTestPath(e.FilePath) && !api.IsUIRouteSignature(e.Signature) {
				liveCount++
				if len(samples) < 4 {
					samples = append(samples, e.Signature)
				}
			}
		}
		if liveCount > 0 {
			hint := s.callHint("endpoints", "for full catalog")
			resp.Notes = append(resp.Notes, fmt.Sprintf("Exposed HTTP APIs: %d live endpoints (e.g. %s). %s", liveCount, strings.Join(samples, ", "), hint))
		}
	}

	if tbls, err := s.deps.Registry.TableUsageReport(ctx, runID); err == nil && len(tbls) > 0 {
		var samples []string
		for i, t := range tbls {
			if i < 4 {
				samples = append(samples, t.Table)
			}
		}
		hint := s.callHint("tables", "for the access graph")
		resp.Notes = append(resp.Notes, fmt.Sprintf("Database Footprint: %d tables referenced (e.g. %s). %s", len(tbls), strings.Join(samples, ", "), hint))
	}

	resp.Notes = append(resp.Notes, "Agent Guidance: "+
		s.callHint("impact", "to evaluate refactoring impact")+" "+
		s.callHint("symbol", "to resolve declarations")+" "+
		s.callHint("callers", "to trace upstream callers"))

	// State the resolution rate plainly. An agent that believes the call graph
	// is complete will trust an empty callers result as proof that nothing
	// calls a symbol; telling it the true coverage prevents that mistake.
	// The condition here is not `rs.Total > 0`, which is true the moment
	// any reference is EXTRACTED — long before any is resolved. So an index
	// that had never been resolved would report "0% of 16973 references are bound,
	// 0 point outside, 0 ambiguous" to the agent: impossible arithmetic, and
	// no hint that a step was missing. Pending is the field that distinguishes
	// "resolved and found little" from "never resolved".
	switch {
	case rs.Total == 0:
		// No reference rows at all. The coverage caveat still has to be stated:
		// an agent that reads an empty callers result as proof a symbol is
		// unused will delete it, and "we have no data" is a stronger reason to
		// distrust the result than "we have partial data".
		resp.Notes = append(resp.Notes,
			"No reference data is recorded for this index, so the completeness of the call "+
				"graph is unknown — an empty callers result must NOT be read as proof "+
				"that nothing uses a symbol. Run 'graphlume index' followed by "+
				"'graphlume resolve' to build it.")
	case rs.Pending == rs.Total:
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d reference(s) were extracted but none have been resolved — the call graph has "+
				"not been built. callers and references will return nothing until "+
				"'graphlume resolve' runs.", rs.Total))
	default:
		// Same correction as cli.bindingCaveat, and it matters more here: an
		// agent acts on this number. The denominator is the references that
		// name something this index defines, because one that matched nothing
		// here cannot be bound by better binding; and 'unresolved' is described
		// as what it is rather than asserted to be external.
		by := ""
		if rs.ByCompiler > 0 && rs.Resolved > 0 {
			exactPct := float64(rs.ByCompiler) / float64(rs.Resolved) * 100.0
			by = fmt.Sprintf(" %d of those (%.1f%%) were settled by an imported compiler index (exact proof).",
				rs.ByCompiler, exactPct)
		}
		note := fmt.Sprintf(
			"%.0f%% of the %d references that name something this index defines are bound to a "+
				"definition;%s %d are too ambiguous to choose between. A further %d matched no "+
				"definition here at all, mostly calls into libraries. Caller and reference "+
				"results are a lower bound, not a complete set.",
			rs.BindingRate()*100, rs.Bindable(), by, rs.Ambiguous, rs.Unresolved)
		if rs.Pending > 0 {
			note += fmt.Sprintf(" A further %d reference(s) have been extracted since the last "+
				"resolve and are not in the graph yet.", rs.Pending)
		}
		resp.Notes = append(resp.Notes, note)
	}
	// An EMPTY index is a recoverable condition, not a broken server: a run was
	// committed and it holds nothing. Saying so plainly, with the command that
	// fixes it, keeps the agent using GraphLume for the rest of the session
	// instead of concluding the toolset does not work.
	if counts.Symbols == 0 {
		resp.Notes = append(resp.Notes,
			"This index is committed but EMPTY — no symbols were recorded. Every query will "+
				"return nothing until it is rebuilt: run 'graphlume index' and check that the "+
				"project's languages are supported and its files are not all excluded.")
	}
	if counts.Edges == 0 {
		resp.Notes = append(resp.Notes, "The call graph is empty; relationship queries cannot answer yet.")
	}
	var recovered int64
	if run, err := s.deps.Registry.CurrentRun(ctx); err == nil {
		recovered = run.RecoveredPanics
	}
	if recovered > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"Resilience alert: %d tree-sitter parser panic(s) were recovered while building the current index; parsing continued with partial or skipped trees.",
			recovered))
	}
	resp.Rules = &RuleDocuments{DenyList: s.denyList(ctx), Policy: s.policyRules()}
	resp.Notes = append(resp.Notes, s.ruleNotes(resp.Rules)...)
	return s.reply(ctx, req, resp)
}

// ---------------------------------------------------------------- search

// ---------------------------------------------------------------- symbols

func matchesWithinPath(filePath, within string) bool {
	w := strings.TrimSuffix(cleanWithin(within), "/")
	if w == "" {
		return true
	}
	return filePath == w || strings.HasPrefix(filePath, w+"/")
}

func (s *Server) findSymbol(ctx context.Context, req *sdk.CallToolRequest, args symbolArgs) (*sdk.CallToolResult, *Response, error) {
	var err error
	ctx = withFilter(ctx, args.Within, "")
	if ctx, err = withFieldsArg(ctx, args.fieldsArg); err != nil {
		return failEcho("invalid_argument", "Pass valid fields (kind, symbol, fqn, path, line, evidence, confidence, source, why, excerpt).", "invalid fields"+errEvidenceTail, err.Error())
	}
	listing := strings.TrimSpace(args.Name) == "" &&
		(strings.TrimSpace(args.Within) != "" || strings.TrimSpace(args.Kind) != "")
	if strings.TrimSpace(args.Name) == "" && !listing {
		return failWith("invalid_argument",
			"Pass a non-empty name, or pass within and/or kind to list definitions, then call symbol again.",
			"name must not be empty")
	}
	if args.Offset < 0 {
		return failWith("invalid_argument",
			"Pass a non-negative offset, then call symbol again.",
			"offset must be >= 0")
	}
	if k := strings.TrimSpace(args.Kind); k != "" {
		valid := make([]string, 0, 24)
		ok := false
		for _, ek := range model.EntityKinds() {
			valid = append(valid, string(ek))
			if string(ek) == k {
				ok = true
			}
		}
		if !ok {
			list := strings.Join(valid, ", ")
			return failWith("invalid_argument",
				"Pass kind as one of: "+list+", or leave it out, then call symbol again.",
				"unknown kind %q; valid kinds are %s", k, list)
		}
	}
	minConf, err := parseMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	limit := s.limits.MaxItems
	if limit <= 0 {
		limit = 50
	}
	if listing {
		if m := strings.ToLower(strings.TrimSpace(args.Match)); m != "" && m != "exact" {
			return failWith("invalid_argument",
				"Drop match, or pass a name, then call symbol again.",
				"match applies to a name; this call lists by within and kind")
		}
		return s.listSymbols(ctx, req, args, minConf, runID, status, limit)
	}
	if m := strings.ToLower(strings.TrimSpace(args.Match)); m != "" && m != "exact" {
		if m != "prefix" && m != "fuzzy" {
			return failWith("invalid_argument",
				"Pass match as exact, prefix or fuzzy, then call symbol again.",
				"match must be exact, prefix or fuzzy")
		}
		return s.findSymbolLike(ctx, req, args, m, minConf, runID, status, limit)
	}
	syms, err := s.deps.Registry.FindSymbolsByNamePaged(ctx, runID, args.Name, args.Kind, args.Within, limit+1, args.Offset)
	if err != nil {
		return failFrom(err, "symbol lookup failed: %v", err)
	}
	if len(syms) == 0 && args.Offset == 0 {
		// An owner and a member: Guard.AgainstNull, Guard::AgainstNull, Mailer#deliver.
		cands, _, qerr := s.deps.Registry.SymbolCandidatesQualified(ctx, runID, args.Name, limit+1)
		if qerr != nil {
			return failFrom(qerr, "symbol lookup failed: %v", qerr)
		}
		within := strings.TrimPrefix(strings.TrimSpace(args.Within), "./")
		for _, c := range cands {
			if (args.Kind == "" || c.Kind == args.Kind) && matchesWithinPath(c.FilePath, within) {
				syms = append(syms, c.SymbolHit)
			}
		}
	}
	hasMore := len(syms) > limit
	if hasMore {
		syms = syms[:limit]
	}

	// A definition carries a confidence tier of its own: a compiler-indexed
	// declaration is 'exact', one recovered from a partial parse is not. So the
	// floor selects a real subset here, it does not merely pass through.
	found := len(syms)
	syms, dropped := atLeastConfidence(syms, minConf)
	if found > 0 && len(syms) == 0 {
		return s.belowFloorOnly(ctx, req, runID, status, args.Name, minConf, dropped)
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d definition(s) named %q.", len(syms), args.Name),
	}
	if hasMore {
		next := args.Offset + len(syms)
		resp.Page = uncountedPage(args.Offset, limit, next)
	}
	if note := floorNote(minConf, dropped); note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	for _, sym := range syms {
		resp.Items = append(resp.Items, Item{
			Kind:       sym.Kind,
			Name:       sym.Name,
			FQN:        sym.FQN,
			Path:       sym.FilePath,
			Line:       sym.StartLine,
			Confidence: sym.Confidence,
			Source:     sym.Source,
			Why:        s.rowWhy(ctx, runID, sym),
			Excerpt:    withDoc(sym.Signature, sym.Doc),
		})
	}
	// The documents naming each definition: ADRs, the OpenAPI operations it
	// serves. Only for an answer short enough to be about one thing; a
	// listing by kind or folder is not.
	if len(syms) <= maxSymbolExcerpts && strings.TrimSpace(args.Name) != "" {
		for _, sym := range syms {
			resp.Items = append(resp.Items, s.docItems(ctx, runID, sym, docFloor(args.MinConfidence, minConf))...)
		}
	}
	resp.Notes = append(resp.Notes, s.llmNotes(ctx, runID, syms)...)
	if len(syms) <= maxSymbolExcerpts {
		resp.Notes = append(resp.Notes, s.proofPendingNotes(ctx, runID, syms)...)
	}
	if len(syms) == 0 {
		resp.Notes = append(resp.Notes,
			"Not found. The name must match exactly; use search for partial matches.")
		if args.Offset == 0 {
			// A kind or a folder narrows the lookup, and then the name may be
			// defined outside it: the files are named and nothing more is said.
			if args.Kind != "" || args.Within != "" {
				if where := s.unparsedWhere(ctx, runID, args.Name); where != "" {
					resp.Notes = append(resp.Notes, fmt.Sprintf("The name also occurs in %s, "+
						"which the index holds as text only and reads no definitions from.", where))
				}
			} else if lead, note := s.unparsedNaming(ctx, runID, args.Name); lead != "" {
				resp.Summary = lead
				resp.Notes = append(resp.Notes, note)
			}
			if note := s.localeKeyNote(ctx, args.Name); note != "" {
				resp.Notes = append(resp.Notes, note)
			}
		}
	}
	s.attachRedirects(ctx, runID, resp)
	if strings.EqualFold(strings.TrimSpace(args.Kind), string(model.KindField)) {
		resp.captureReads = []string{config.CaptureFields}
	}
	return s.reply(ctx, req, resp)
}

// findSymbolLike answers symbol with match=prefix or match=fuzzy: definitions
// whose names start with, or resemble, the query, paged by offset. A name found
// this way is a candidate, not the definition the reader asked for by name, so
// the answer says how it was matched.
func (s *Server) findSymbolLike(ctx context.Context, req *sdk.CallToolRequest, args symbolArgs, mode string, minConf model.Confidence, runID int64, status string, limit int) (*sdk.CallToolResult, *Response, error) {
	var syms []registry.SymbolHit
	var more bool
	var err error
	// within narrows in SQL, before the page is cut, so a page is never empty
	// while matches lie further on and next_offset counts the rows read.
	if mode == "prefix" {
		syms, more, err = s.deps.Registry.SymbolsByPrefix(ctx, runID, args.Name, args.Kind, args.Within, limit, args.Offset)
	} else {
		var fz []registry.FuzzyHit
		fz, more, err = s.deps.Registry.FuzzySymbolsPaged(ctx, runID, args.Name, args.Kind, args.Within, limit, args.Offset)
		for _, h := range fz {
			syms = append(syms, h.SymbolHit)
		}
	}
	if err != nil {
		return failFrom(err, "symbol lookup failed: %v", err)
	}
	// The page advances by the rows read, before the confidence floor drops
	// any, so the next page starts where this one's query stopped.
	read := len(syms)
	syms, dropped := atLeastConfidence(syms, minConf)
	if read > 0 && len(syms) == 0 && !more {
		return s.belowFloorOnly(ctx, req, runID, status, args.Name, minConf, dropped)
	}
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d definition(s) with a name matching %q (%s).", len(syms), args.Name, mode),
	}
	if more {
		next := args.Offset + read
		resp.Page = uncountedPage(args.Offset, limit, next)
	}
	if note := floorNote(minConf, dropped); note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	for _, sym := range syms {
		resp.Items = append(resp.Items, Item{
			Kind: sym.Kind, Name: sym.Name, FQN: sym.FQN, Path: sym.FilePath, Line: sym.StartLine,
			Confidence: sym.Confidence, Source: sym.Source, Excerpt: withDoc(sym.Signature, sym.Doc),
		})
	}
	if len(syms) == 0 && dropped == 0 {
		resp.Notes = append(resp.Notes, "No name matched. Names are compared without regard to case; try a shorter start of the name.")
	} else if len(syms) > 0 {
		resp.Notes = append(resp.Notes, "These names match the query by "+mode+"; they are candidates, not the exact name asked for.")
	}
	return s.reply(ctx, req, resp)
}

// listSymbols answers symbol with no name: the definitions under within, of
// kind, in path and line order, paged by offset.
func (s *Server) listSymbols(ctx context.Context, req *sdk.CallToolRequest, args symbolArgs, minConf model.Confidence, runID int64, status string, limit int) (*sdk.CallToolResult, *Response, error) {
	within := strings.TrimPrefix(strings.TrimSpace(args.Within), "./")
	syms, more, err := s.deps.Registry.SymbolsInScope(ctx, runID, strings.TrimSpace(args.Kind), within, limit, args.Offset)
	if err != nil {
		return failFrom(err, "symbol listing failed: %v", err)
	}
	read := len(syms)
	syms, dropped := atLeastConfidence(syms, minConf)
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d definition(s) listed%s.", len(syms), listScope(args.Kind, within)),
	}
	if more {
		resp.Page = uncountedPage(args.Offset, limit, args.Offset+read)
		total, err := s.deps.Registry.CountSymbolsInScope(ctx, runID, strings.TrimSpace(args.Kind), within)
		if err != nil {
			return failFrom(err, "symbol listing failed: %v", err)
		}
		resp.Page.Total, resp.Page.TotalUnknown = total, false
	}
	if note := floorNote(minConf, dropped); note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	for _, sym := range syms {
		resp.Items = append(resp.Items, Item{
			Kind: sym.Kind, Name: sym.Name, FQN: sym.FQN, Path: sym.FilePath, Line: sym.StartLine,
			Confidence: sym.Confidence, Source: sym.Source, Excerpt: sym.Signature,
		})
	}
	if len(syms) == 0 && dropped == 0 {
		resp.Notes = append(resp.Notes,
			"Nothing is indexed there. Check within is a path as the index records it, and kind is one of the entity kinds.")
	}
	return s.reply(ctx, req, resp)
}

// uncountedPage is a page of a listing whose query knows that more rows follow
// and not how many: next is where they start.
func uncountedPage(offset, limit, next int) *Page {
	return &Page{Offset: offset, Limit: limit, TotalUnknown: true, NextOffset: next, readTo: next, noun: "definition(s)", max: limit}
}

// listScope words the narrowing of a listing: " of kind function under billing/".
func listScope(kind, within string) string {
	out := ""
	if k := strings.TrimSpace(kind); k != "" {
		out += " of kind " + k
	}
	if within != "" {
		out += " under " + within
	}
	return out
}

// maxSymbolExcerpts is how many definitions definition shows with source. Each
// costs an excerpt, and a name shared by more than this is one to narrow.
const maxSymbolExcerpts = 5

func (s *Server) getSymbol(ctx context.Context, req *sdk.CallToolRequest, args symbolRefArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Name) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty name, then call definition again.",
			"name must not be empty")
	}
	// definition ADVERTISED min_confidence before it honoured it: symbolRefArgs
	// is shared with references, so the schema promised a filter this
	// handler never applied and an agent that misspelled the tier got a silent
	// success. Decoding it here is what makes the advertised schema true.
	minConf, err := parseMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}
	if args.Line < 0 {
		return failWith("invalid_argument", "Pass line as the line a definition starts on, or omit it.",
			"line must not be negative")
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	name := strings.TrimSpace(args.Name)
	q := symbolQuery{Tool: "definition", Param: "name", PathParam: "path", LineParam: "line",
		Name: name, Path: args.Path, Line: args.Line}

	// Every definition of the name is read, and the path and line are applied
	// to all of them. Reading only the first five and looking for the path
	// among those would give a path naming the sixth an answer with no
	// definition in it.
	all, total, err := s.deps.Registry.SymbolCandidates(ctx, runID, name, maxSelectRows)
	if err != nil {
		return failFrom(err, "symbol lookup failed: %v", err)
	}
	if total == 0 {
		if all, total, err = s.deps.Registry.SymbolCandidatesByFQN(ctx, runID, name, maxSelectRows); err != nil {
			return failFrom(err, "symbol lookup failed: %v", err)
		}
	}
	qualified := false
	if total == 0 {
		// An owner and a member: Guard.AgainstNull, Guard::AgainstNull, Mailer#deliver.
		if all, total, err = s.deps.Registry.SymbolCandidatesQualified(ctx, runID, name, maxSelectRows); err != nil {
			return failFrom(err, "symbol lookup failed: %v", err)
		}
		qualified = total > 0
	}
	if total == 0 {
		return s.missingSymbol(ctx, req, runID, status, name)
	}
	cands := all
	if want := cleanPathHint(args.Path); want != "" {
		if total > len(all) && !qualified {
			if cands, _, err = s.deps.Registry.SymbolCandidatesIn(ctx, runID, name, want, maxSelectRows); err != nil {
				return failFrom(err, "symbol lookup failed: %v", err)
			}
		}
		if cands = matchPath(cands, want); len(cands) == 0 {
			sc, r := s.disambiguate(ctx, req, runID, status, q,
				fmt.Sprintf("no definition of %q is in a file matching path=%q", name, args.Path), all, total)
			return sc, r, nil
		}
	}
	if args.Line > 0 {
		at := matchLine(cands, args.Line)
		if len(at) == 0 {
			sc, r := s.disambiguate(ctx, req, runID, status, q,
				fmt.Sprintf("no definition of %q starts at or contains line %d", name, args.Line), cands, total)
			return sc, r, nil
		}
		cands = at
	}

	hits := make([]registry.SymbolHit, len(cands))
	for i, c := range cands {
		hits[i] = c.SymbolHit
	}
	syms, dropped := atLeastConfidence(hits, minConf)
	if len(syms) == 0 {
		return s.belowFloorOnly(ctx, req, runID, status, name, minConf, dropped)
	}
	shown := syms
	if len(shown) > maxSymbolExcerpts {
		shown = shown[:maxSymbolExcerpts]
	}

	resp := &Response{IndexRevision: runID, IndexStatus: status}
	if len(syms) == 1 {
		resp.Summary = fmt.Sprintf("%s (%s) at %s:%d", syms[0].Name, syms[0].Kind, syms[0].FilePath, syms[0].StartLine)
	} else {
		// Several definitions are several answers. The summary does not name
		// the first as if it were the symbol.
		resp.Summary = fmt.Sprintf("%d definitions are named %q; %d are shown below, each with its source. "+
			"Pass path and line to see one.", len(syms), name, len(shown))
	}
	if note := floorNote(minConf, dropped); note != "" {
		resp.Notes = append(resp.Notes, note)
	}
	// One definition is shown with its body, up to the excerpt limit. Several
	// are several candidates for the one the caller meant, and the first line
	// says to pass a path and line to see one: each is shown by its opening
	// lines, enough to tell them apart, so five namesakes do not cost five
	// bodies (they were 18 KB of the benchmark's 50 KB of definition answers).
	excerptLines := 0
	if len(shown) > 1 {
		excerptLines = namesakeExcerptLines
	}
	for _, sym := range shown {
		resp.Items = append(resp.Items, Item{
			Kind:       sym.Kind,
			Name:       sym.Name,
			FQN:        sym.FQN,
			Path:       sym.FilePath,
			Line:       sym.StartLine,
			Confidence: sym.Confidence,
			Source:     sym.Source,
			Why:        joinWhy("definition", s.rowWhy(ctx, runID, sym)),
			// The tool's own description promises "a bounded source excerpt",
			// and it was returning none — an agent that followed the
			// description read the location, found no source, and opened the
			// file, which is the one outcome this server exists to prevent.
			// Served from the index rather than the filesystem, so what the
			// agent reads is what GraphLume analysed.
			Excerpt: s.symbolExcerptLines(ctx, runID, sym, excerptLines),
		})
		if it, ok := s.markedItem(ctx, runID, sym); ok {
			resp.Items = append(resp.Items, it)
		}
	}
	for _, sym := range shown {
		resp.Items = append(resp.Items, s.docItems(ctx, runID, sym, docFloor(args.MinConfidence, minConf))...)
	}
	ran := map[string]bool{}
	for _, sym := range shown {
		resp.Items = append(resp.Items, s.runsWithItems(ctx, runID, sym, minConf, ran)...)
	}
	resp.Notes = append(resp.Notes, s.llmNotes(ctx, runID, shown)...)
	if rest := len(syms) - len(shown); rest > 0 {
		resp.markTruncated(fmt.Sprintf("%d more definition(s) named %q are not shown; pass path to narrow, "+
			"or symbol to list every one", rest, name))
	}
	s.attachRedirects(ctx, runID, resp)
	return s.replyDeduped(ctx, req, resp, args.freshArg)
}

// symbolExcerpt reads a symbol's own lines out of the index.
//
// Clamped to the response's excerpt budget rather than to the symbol's true
// span: a 900-line class must not arrive as a 900-line excerpt, and Bound would
// cut it anyway — reading it first would just be work thrown away.
//
// A read that fails returns "", not an error. The definition's location is
// still a correct and useful answer, and turning a missing FTS row into an
// isError would teach the agent the toolset is broken over a condition it can
// neither see nor fix. See the isError policy in server.go.
func (s *Server) symbolExcerpt(ctx context.Context, runID int64, sym registry.SymbolHit) string {
	return s.symbolExcerptLines(ctx, runID, sym, 0)
}

// namesakeExcerptLines is how many lines of each definition are shown when
// several share the name asked for.
const namesakeExcerptLines = 8

// symbolExcerptLines is symbolExcerpt held to at most maxLines lines; zero
// means the server's excerpt limit alone. A definition longer than what is
// shown ends with the same truncation mark Bound writes.
func (s *Server) symbolExcerptLines(ctx context.Context, runID int64, sym registry.SymbolHit, maxLines int) string {
	lines := sym.EndLine - sym.StartLine + 1
	if lines < 1 {
		lines = 1
	}
	if s.limits.MaxExcerptLines > 0 {
		lines = min(lines, s.limits.MaxExcerptLines)
	}
	if maxLines > 0 && lines > maxLines {
		text, err := s.deps.Registry.FileExcerpt(ctx, runID, sym.FilePath, sym.StartLine, maxLines)
		if err != nil || text == "" {
			return ""
		}
		return strings.TrimRight(text, "\n") + "\n… (truncated)"
	}
	text, err := s.deps.Registry.FileExcerpt(ctx, runID, sym.FilePath, sym.StartLine, lines)
	if err != nil {
		return ""
	}
	return text
}

// ---------------------------------------------------------------- references

func (s *Server) findReferences(ctx context.Context, req *sdk.CallToolRequest, args siteArgs) (*sdk.CallToolResult, *Response, error) {
	return s.relationshipQuery(ctx, req, args, false)
}

func (s *Server) findCallers(ctx context.Context, req *sdk.CallToolRequest, args siteArgs) (*sdk.CallToolResult, *Response, error) {
	return s.relationshipQuery(ctx, req, args, true)
}

// findWriters answers "who writes this field or variable": the assignment
// sites recorded as WRITES edges. A read is not listed; references has those.
func (s *Server) findWriters(ctx context.Context, req *sdk.CallToolRequest, args siteArgs) (*sdk.CallToolResult, *Response, error) {
	return s.relationshipQueryOf(ctx, req, args, false, "writers", "writer", []string{"WRITES"})
}

// relationshipQuery answers both references and callers.
//
// Shared because the honesty requirement is identical for both, and it is the
// part most easily got wrong: an EMPTY RESULT IS AMBIGUOUS. It may mean nothing
// calls the symbol, or that GraphLume could not resolve the calls that do. An
// agent told "no callers" will happily delete a method. So an empty result
// always carries what the index did with the references spelled like the name.
func (s *Server) relationshipQuery(ctx context.Context, req *sdk.CallToolRequest, args siteArgs, callersOnly bool) (*sdk.CallToolResult, *Response, error) {
	return s.relationshipQueryOf(ctx, req, args, callersOnly, "references", "reference", nil)
}

// relationshipQueryOf is relationshipQuery with the tool name, the noun and
// the edge kinds chosen by the caller; callers overrides them.
func (s *Server) relationshipQueryOf(ctx context.Context, req *sdk.CallToolRequest, args siteArgs, callersOnly bool, tool, label string, kinds []string) (*sdk.CallToolResult, *Response, error) {
	var err error
	ctx = withFilter(ctx, args.Within, "")
	if ctx, err = withFieldsArg(ctx, args.fieldsArg); err != nil {
		return failEcho("invalid_argument", "Pass valid fields (kind, symbol, fqn, path, line, evidence, confidence, source, why, excerpt).", "invalid fields"+errEvidenceTail, err.Error())
	}
	q := symbolQuery{Param: "name", PathParam: "path", LineParam: "line",
		Name: args.Name, Path: args.Path, Line: args.Line, Within: args.Within, ExcludeTests: args.ExcludeTests}
	if callersOnly {
		tool, label = "callers", "caller"
		kinds = []string{"CALLS"}
		// A caller list is about something callable. A class and its
		// same-named constructor, or a function and a variable holding it,
		// are the usual way a callable name is shared.
		q.Prefer, q.PreferWord, q.PreferNoun = callableKinds, "functions and methods", "function or method"
		// What constructs a class is a caller of it in the sense that matters,
		// and the answer counts the constructions separately.
		q.Tolerate = typeKinds
	}
	q.Tool = tool

	if strings.TrimSpace(args.Name) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty name, then call "+tool+" again.",
			"name must not be empty")
	}
	minConf, err := parseMinConfidence(args.MinConfidence)
	if err != nil {
		return failFrom(err, "%v", err)
	}
	page, err := s.pageOf(args.pageArg, label+"(s)", siteListDefaultRows)
	if err != nil {
		return pageFailure(err)
	}

	// The reference lookup itself — symbol selection, the confidence/kind
	// filtered registry query, item construction, coverage — is shared with
	// rename via referencesFor (rename.go) so there is one implementation
	// of it, not two.
	check := checkUses
	switch {
	case callersOnly:
		check = checkCalls
	case len(kinds) > 0:
		check = checkWrites
	}
	lookup, shortCircuit := s.referencesFor(ctx, req, q, minConf, kinds, page, check)
	if shortCircuit != nil {
		return shortCircuit, lookup.Resp, nil
	}
	resp, target, runID := lookup.Resp, lookup.Target, lookup.RunID
	resp.groupSites = true

	// The TOTAL, not the number of rows in this answer: "how many callers" is
	// the question, and the first line must answer it even when the rows are a
	// page of them. Which rows are shown is said by the lead and by Page.
	resp.Summary = fmt.Sprintf("%d %s(s) of %s (%s:%d) are recorded.",
		page.Total, label, target.Name, target.FilePath, target.StartLine)
	if callersOnly {
		// page.Total counts call sites. "How many callers" is a count of
		// functions, and a function that calls three times is one of them: the
		// line said "56 caller(s)" of a method that 18 functions call.
		filter := registry.EdgeFilter{MinConfidence: minConf, Kinds: kinds, Within: args.Within, ExcludeFiles: lookup.ExcludeFiles}
		if callers, cerr := s.deps.Registry.IncomingSourceCount(ctx, runID, target.ID, filter); cerr == nil {
			resp.CallerCounts = &CallerCounts{Callers: callers, CallSites: page.Total}
			if lookup.Constructions == 0 && callers < page.Total {
				resp.Summary = fmt.Sprintf("%d %s(s) of %s (%s:%d) are recorded, at %d call sites.",
					callers, label, target.Name, target.FilePath, target.StartLine, page.Total)
			}
		}
	}

	if callersOnly && page.Total == 0 {
		if twins, err := s.deps.Registry.GoBuildTwins(ctx, runID, target.ID); err == nil && len(twins) > 0 {
			resp.Notes = append(resp.Notes, registry.BuildTwinNote(twins))
		}
	}
	if callersOnly {
		s.lexicalCallers(ctx, resp, runID, target, lookup.ExcludeFiles, args.Within, args.Cursor == "" && args.Offset <= 0)
	}

	// notCalls is informational only — how many further relationships point at
	// this symbol without being calls — so it is a COUNT(*), not a row fetch:
	// fetching rows at the same s.limits.MaxItems cap used above would make
	// the count itself saturate at that cap, understating an arbitrarily
	// large true total as if it were exact (a 20-edge fixture with
	// MaxItems=3 would report "3 further relationship(s)", wrong by an order
	// of magnitude, stated with the same confidence as an accurate count).
	// COUNT(*) has no such cap.
	if callersOnly {
		notCalls, err := s.deps.Registry.IncomingEdgeCount(ctx, runID, target.ID,
			registry.EdgeFilter{MinConfidence: minConf, Within: args.Within, ExcludeFiles: lookup.ExcludeFiles}, []string{"CALLS"})
		if err != nil {
			resp.Notes = append(resp.Notes,
				"could not determine whether other relationship kinds exist")
		} else if notCalls > 0 {
			// When the filter dropped something, say so. "3 callers" alongside
			// a repository where 6 things reference the symbol is accurate but
			// incomplete, and the difference is exactly what a caller wants to
			// know.
			//
			// The count is FILTERED, so it has to say so. IncomingEdgeCount is
			// called with the same min_confidence floor as the fetch above, so
			// at min_confidence="high" a symbol with 3 high and 27 low non-call
			// references reports 3 — a true statement about a filtered set,
			// read as a total. Naming the floor is the whole difference between
			// the two readings.
			filtered := ""
			if minConf != model.ConfidenceLow {
				filtered = fmt.Sprintf(" at confidence %q and above", minConf)
			}
			// A constructor call is recorded against the TYPE, as INSTANTIATES,
			// and this tool reads CALLS only. A class that is only ever
			// constructed therefore has no callers, which is easily read as
			// "nothing uses it". Counted apart so the answer can say it is used.
			constructs, cerr := s.deps.Registry.IncomingEdgeCount(ctx, runID, target.ID,
				registry.EdgeFilter{MinConfidence: minConf, Kinds: []string{"INSTANTIATES"}, Within: args.Within, ExcludeFiles: lookup.ExcludeFiles}, nil)
			others := "imports, implementations or plain references, such as the function passed as a value"
			if cerr == nil && constructs > 0 && lookup.Constructions == 0 {
				others = fmt.Sprintf("%d of them construct it (INSTANTIATES), the rest are imports, "+
					"implementations or plain references", constructs)
				if constructs == notCalls {
					others = fmt.Sprintf("all %d construct it (INSTANTIATES)", constructs)
				}
				resp.Summary += fmt.Sprintf(" %d construct it, which is not a call: references lists them.", constructs)
			}
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"%d further relationship(s)%s point at this symbol without being calls — %s. "+
					"Use references to see them.",
				notCalls, filtered, others))
		}
	}

	if check == checkWrites && !parse.RecordsWrites(target.Language) {
		resp.Notes = append(resp.Notes, fmt.Sprintf("Assignments are not extracted from %s, so no writer is recorded for it: "+
			"what is known of them here comes from a search of the text.", capability.DisplayLanguage(target.Language)))
	}

	resp.Notes = append(resp.Notes, s.declaredNotes(ctx, runID)...)
	if callersOnly || len(kinds) == 0 {
		// Calls bound to one of the target's overloads by choice may be
		// another overload's: the caller list of each is ambiguous.
		s.overloadChoice(ctx, resp, runID, target)
	}

	// Verdict is NOT set here. Server.reply grades every response once, after
	// bounding — see Response.Verdict.
	return s.reply(ctx, req, resp)
}

// ---------------------------------------------------------------- outline & diff

func (s *Server) getFileOutline(ctx context.Context, req *sdk.CallToolRequest, args fileOutlineArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Path) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty path, then call outline again.",
			"path must not be empty")
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	// The path comes from an agent, and an agent's arguments derive from
	// content it read, so it is untrusted: readRepoFile contains it to the
	// repository root (rejects "../", absolute, drive and UNC paths outside the
	// root, and symlink escapes), reads through os.Root so a component swapped
	// for a symlink between check and open cannot escape either, and caps the
	// size at index.max_file_bytes. An absolute path inside the root is
	// rebased, which keeps callers that echo back the paths the index reports
	// working.
	f, err := s.readRepoFile(args.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return failFrom(err, "read file %q: %v", args.Path, err)
		}
		return failEcho("invalid_argument",
			"Pass a path relative to the project root that stays inside it, then call outline again.",
			"path %q is not readable"+errEvidenceTail, err.Error(), args.Path)
	}
	src := f.Src

	// Secret-bearing files are never served, outlined or not. Both the
	// requested name and the resolved target are checked, so a link named
	// notes.txt pointing at .env or secrets/vault.py is caught.
	if f.isSecretBearing() {
		notice := security.SuppressedNotice(args.Path, string(src))
		return s.reply(ctx, req, &Response{
			IndexRevision: runID,
			IndexStatus:   status,
			Summary:       fmt.Sprintf("%s is a credentials file; its contents are never served.", args.Path),
			Items: []Item{{
				Kind:    "file_outline",
				Path:    args.Path,
				Why:     "sensitive path suppressed in full",
				Excerpt: notice,
			}},
		})
	}

	pruned, err := prune.PruneFile(args.Path, src)
	if err != nil {
		return failFrom(err, "prune file %q: %v", args.Path, err)
	}

	pruned, cut := prune.ShortenComments(args.Path, pruned)

	origLen := len(src)
	prunedLen := len(pruned)
	var savedPct float64
	if origLen > 0 {
		savedPct = float64(origLen-prunedLen) / float64(origLen) * 100
		if savedPct < 0 {
			savedPct = 0
		}
	}

	noteReplaced(ctx, replacedSignature, int64(origLen-prunedLen))
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("Pruned outline of %s (%d -> %d bytes, %.1f%% reduction).",
			args.Path, origLen, prunedLen, savedPct),
		Items: []Item{
			{
				Kind:    "file_outline",
				Path:    args.Path,
				Why:     "structural AST pruning (bodies stripped, signatures preserved)",
				Excerpt: f.redacted(string(pruned)),
			},
		},
		wholeExcerpt: true,
	}
	if cut > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%d comment(s) are cut to their first line (…); read_symbol gives a definition with all of its comment.", cut))
	}
	resp.captureReads = []string{config.CaptureFields}
	return s.reply(ctx, req, resp)
}

func (s *Server) minimizeDiff(ctx context.Context, req *sdk.CallToolRequest, args minimizeDiffArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Diff) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty diff, then call diff again.",
			"diff must not be empty")
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	rep, err := diffmini.ParseAndCompress(args.Diff)
	if err != nil {
		return failFrom(err, "parse diff: %v", err)
	}

	formatted := rep.FormatText()
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("Compressed %d file diff(s) (%d -> %d bytes, %.1f%% token reduction, ~%d tokens).",
			len(rep.Files), rep.OriginalBytes, rep.CompressedBytes, rep.SavedTokensPct, rep.EstimatedTokens),
		Items: []Item{
			{
				Kind:    "diff",
				Why:     fmt.Sprintf("minimized diff across %d file(s)", len(rep.Files)),
				Excerpt: formatted,
			},
		},
	}
	return s.reply(ctx, req, resp)
}

// withDoc is a symbol's signature followed, when the index holds one, by the
// first paragraph of its doc comment or docstring as a comment line.
func withDoc(signature, doc string) string {
	if doc == "" {
		return signature
	}
	return signature + "\n// " + doc
}
