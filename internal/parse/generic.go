package parse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/grammarset"
	"github.com/sutrakam/graphlume/internal/langdetect"
	"github.com/sutrakam/graphlume/internal/notebook"
	"github.com/sutrakam/graphlume/pkg/model"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// altRetryHook, when a test sets it, is told of every second parse on the
// other recovery route: the grammar, and whether that parse's tree was kept.
// It is nil in the binary. It exists to measure whether the alternate route
// still fires on real code before it is deleted (retry_measure_test.go).
var altRetryHook atomic.Pointer[func(grammar string, kept bool)]

// DefaultParseCeiling is the wall-clock time after which a single file's parse
// is stopped. It is a LAST-RESORT SAFETY NET, not the parse budget.
//
// The budget is work, not time: gotreesitter stops a parse on its own
// iteration, node, stack-depth and arena-memory limits, every one of which is
// derived from the source length and counted by the parser. Those give the same
// verdict for the same bytes on any machine at any load, which is what keeps
// the index a function of the repository.
//
// A clock cannot do that. A limit of five seconds of wall time would fail
// the same file on a busy machine and parse it on a quiet one: four redis
// files, 19 of 43 Newtonsoft.Json files and a 2,945-byte kernel header were
// measured flipping between runs. So the clock is set far above anything a
// real parse needs (the slowest file measured, 1.9 MB of C#, takes 4 s) and
// exists only so that an input the work limits do not catch cannot hold a
// worker forever. A file it stops is recorded as incomplete and its error text
// says the limit was the clock, because that verdict, unlike the others, can
// differ between machines.
//
// What the work limits do not count is time spent inside one parser step.
// gotreesitter v0.50.1 had such a case: after a file-scope macro call, error
// recovery in an array initialiser took time that grew sevenfold each time the
// array doubled, and a 1.6 KB C file took eight seconds while staying far
// inside every limit. v0.57.0 bounds that path; the ceiling is what remains if
// another is found.
const DefaultParseCeiling = 60 * time.Second

// The wall-clock allowance of one file's parse is not the ceiling for every
// file: it scales with the file's size, and the ceiling is only its upper
// bound. A 120 KB file of text a grammar cannot read would hold a worker for
// the whole 60 s in css, dart, elixir, less, bicep, ada and make (measured:
// every one of them was still parsing at 15 s), and 10,000 nested calls held an
// Erlang worker for over 30 s; a file of ordinary source takes about 2 ms a
// KiB (the slowest measured, 1.9 MB of C#, 4 s). So the allowance is
// budgetBase plus budgetPerKiB a KiB: 4 s for a small file, a hundred times
// what one needs, 7 s for the 120 KB file above, and 51 s for the 1.9 MB C#
// file against its 4.
//
// A file the allowance stops is recorded as partial, with the allowance named
// in its parse note, exactly as one stopped by the ceiling was.
const (
	budgetBase   = 4 * time.Second
	budgetPerKiB = 25 * time.Millisecond
)

// slowGrammarBudgets are the allowances of grammars whose parse time grows
// faster than their input and whose pathological inputs also cost memory in
// proportion. Haskell is the measured case: a `do` block of 500 statements
// (12 KB) parses in 0.7 s and 166 MB, 19 KB in 8 s and 619 MB, and a 30 KB
// one was still going at 15 s with 924 MB allocated, where a file of top-level
// declarations of the same size takes milliseconds. Its allowance is a
// quarter of the default's: three seconds is more than four times what the
// 12 KB block needs, and the memory a stopped parse has allocated is bounded
// with it. Another grammar belongs here when a measurement like that one says
// so.
var slowGrammarBudgets = map[string]struct{ base, perKiB time.Duration }{
	"haskell": {3 * time.Second, 15 * time.Millisecond},
}

// PoolReturnLimit is the largest source a parser may have read and still be
// returned to the pool. See putParser for why.
const PoolReturnLimit = 128 << 10

// DefaultMaxSourceBytes is the largest file handed to a parser, and the largest
// whose text is indexed for search. It equals fs.DefaultMaxFileSize, so there
// is one size limit and not two.
//
// A 256 KiB limit, chosen when a megabyte of source cost several hundred
// megabytes of parser arena, would silently drop the centre of real
// programs: in redis, server.c, server.h, module.c, redis-cli.c, t_stream.c,
// t_hash.c and cluster_legacy.c are all between 256 KiB and 700 KiB, and all
// hand-written.
//
// Measured with gotreesitter v0.57.0, one file per process, peak resident
// memory of the whole process:
//
//	  693 KB  C     redis src/module.c         0.3 s   ~130 MB allocated
//	1,647 KB  C     five redis sources joined  0.9 s    170 MB
//	2,080 KB  C     module.c three times       0.9 s    298 MB
//	1,897 KB  C#    a 316 KB test file, x6     4.2 s    269 MB
//
// So a file at the limit costs about 300 MB while it is parsed. The pipeline
// admits large files against a memory budget (see pipeline.admissionWeight), so
// that cost is paid for one or two files at a time, not for every worker.
//
// Raise or lower it per repository with index.max_file_bytes in .graphlume.yml.
// A file over the limit is recorded as skipped with reason too_large, counted,
// and named by `graphlume index` and `graphlume status`.
const DefaultMaxSourceBytes = 2 << 20

// MaxSourceBytes is the default limit under an alias, kept because the
// CGO backend and callers outside this package compile against it.
const MaxSourceBytes = DefaultMaxSourceBytes

// genericParser extracts symbols for any of the 202 registered grammars using
// tree-sitter tags queries.
//
// This is the Tier-1 path: it yields definitions, references and positions for
// every supported language with no per-language Go code. Tier-2 resolution
// (binding a reference to a definition) lives in the resolve layer.
type genericParser struct {
	entry     grammars.LangEntry
	lang      *ts.Language
	tagsQuery string

	// importQuery is compiled once and shared. gotreesitter documents Query as
	// safe for concurrent Execute (only cursors are per-goroutine), so unlike
	// Tagger it does not need pooling. Nil when the language has no query.
	importQuery *ts.Query

	// paramCountQuery and argCountQuery carry A4's two halves: how many
	// parameters a definition declares, and how many arguments a call passes.
	// Nil when the language has no query — the resolver then has no arity
	// evidence for it and ranks exactly as it did before, which is the whole
	// point of making this additive.
	paramCountQuery *ts.Query
	argCountQuery   *ts.Query

	// arity says how to turn this language's list nodes into a count. Zero
	// value with hasArity false when the language has none; the two queries
	// above are then never run, because a captured list nobody knows how to
	// count is not evidence.
	arity    arityDialect
	hasArity bool

	// tagsQ is the compiled definitions-and-references query. One per language,
	// shared: gotreesitter documents Query as safe for concurrent Execute.
	tagsQ *ts.Query

	// cfg carries the limits this parser enforces.
	cfg parserConfig

	// Parsers are pooled because gotreesitter's Parser is documented unsafe for
	// concurrent use and building one is not free.
	//
	// A channel, not sync.Pool, because this pool must be DRAINABLE. Each
	// Parser owns a node arena that grows to fit the largest input it has seen
	// and never shrinks, and profiling a 10,896-file run showed 3 GB of live
	// arenas held by pooled parsers alone. sync.Pool offers no way to evict on
	// demand: only the GC decides, and it will not, because the pool holds
	// strong references. Draining is the only way to give that memory back
	// mid-run.
	pool chan *ts.Parser

	// initErr is recorded rather than returned at construction so a single
	// broken grammar degrades that language instead of failing the run.
	// initReason says which kind of gap it is: a grammar with no definition
	// query (text only, by design) or one that failed to load or compile.
	initErr    error
	initReason model.ParseReason

	// alt is this language's parser on the other error-recovery route, built
	// on first need; see alternate. isAlternate marks that parser itself, so
	// it never builds one of its own.
	altOnce     sync.Once
	alt         atomic.Pointer[genericParser]
	isAlternate bool

	// warmOnce runs the grammar's one-time table build off the clock; see
	// warm.
	warmOnce sync.Once
}

// ParserOption configures a parser.
type ParserOption func(*parserConfig)

type parserConfig struct {
	// ceiling is the wall-clock safety net. See DefaultParseCeiling.
	ceiling time.Duration

	// maxSourceBytes is the largest source parsed or text-indexed.
	maxSourceBytes int

	// iterationLimit, when positive, replaces the parser's source-derived
	// iteration limit. Zero keeps the library default.
	iterationLimit int

	// reading, when positive, replaces the time the passes over a parsed tree
	// may take. See readingBudget.
	reading time.Duration
}

// WithParseCeiling overrides the wall-clock safety net. A value <= 0 restores
// the default rather than removing the ceiling: an unbounded parse is the
// failure this option exists beside.
func WithParseCeiling(d time.Duration) ParserOption {
	return func(c *parserConfig) {
		if d <= 0 {
			d = DefaultParseCeiling
		}
		c.ceiling = d
	}
}

// WithMaxSourceBytes overrides the size limit. A value <= 0 restores the
// default rather than disabling the limit.
func WithMaxSourceBytes(n int) ParserOption {
	return func(c *parserConfig) {
		if n <= 0 {
			n = DefaultMaxSourceBytes
		}
		c.maxSourceBytes = n
	}
}

// WithIterationLimit replaces the parser's iteration limit, which is otherwise
// derived from the source length (30 iterations per byte, 10,000 at least).
//
// The limit counts parser steps, so the verdict it gives is the same on every
// machine. It exists for tests, which need a small file to exceed its budget on
// purpose, and for an operator who wants a tighter deterministic bound than the
// library's.
func WithIterationLimit(n int) ParserOption {
	return func(c *parserConfig) {
		if n < 0 {
			n = 0
		}
		c.iterationLimit = n
	}
}

var defaultParserConfig = parserConfig{
	ceiling:        DefaultParseCeiling,
	maxSourceBytes: DefaultMaxSourceBytes,
}

// registry implements Registry over the embedded grammar set.
type registry struct {
	cfg parserConfig

	mu      sync.RWMutex
	parsers map[string]*genericParser
}

// NewRegistry builds a Registry covering every embedded grammar.
//
// Grammars are loaded lazily: decompressing 206 parse tables up front would
// cost far more memory and startup time than a typical repository needs, since
// most repos use a handful of languages.
func NewRegistry(opts ...ParserOption) Registry {
	cfg := defaultParserConfig
	for _, o := range opts {
		o(&cfg)
	}
	return &registry{cfg: cfg, parsers: make(map[string]*genericParser)}
}

func (r *registry) ForFile(path string) Parser {
	return r.plainFor(langdetect.FromName(path))
}

// ForLanguage is the parser the indexing pipeline asks for. Languages whose
// files can be view templates come back wrapped so a template's expressions are
// read too (templateparser.go); ForFile hands back the bare parser, which the
// callers that need its tree rely on.
func (r *registry) ForLanguage(language string) Parser {
	p := r.plainFor(language)
	if p != nil && embeddingLanguages[language] {
		p = &embeddedParser{Parser: p, registry: r}
	}
	if p != nil && templateLanguages[language] {
		return &templateParser{Parser: p}
	}
	return p
}

func (r *registry) plainFor(language string) Parser {
	if language == "" {
		return nil
	}
	if language == langdetect.PlainText {
		return textParser{limit: r.cfg.sourceLimit()}
	}
	entry := grammarset.DetectLanguageByName(language)
	if entry == nil {
		return nil
	}

	// A single-file component is an envelope around a script written in
	// another language; its own grammar leaves that script opaque. Route it to
	// the parser for what the script actually is — see sfc.go.
	if isSFC(entry.Name) {
		return &sfcParser{language: entry.Name, registry: r}
	}

	r.mu.RLock()
	p, ok := r.parsers[entry.Name]
	r.mu.RUnlock()
	if ok {
		return p
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.parsers[entry.Name]; ok {
		return p
	}
	p = newGenericParser(*entry, r.cfg)
	r.parsers[entry.Name] = p
	return p
}

// isSFC reports whether a language is a single-file-component envelope whose
// declarations live in an embedded script block.
func isSFC(language string) bool {
	return language == "vue" || language == "svelte" || language == "astro"
}

// AllowanceReporter is a Registry that can say how long it lets one parse
// run on the wall clock.
type AllowanceReporter interface {
	// ParseAllowance is the wall-clock allowance a parse of srcLen bytes of
	// language is given: the value Result.ClockLimit carries when the clock
	// stops that parse.
	ParseAllowance(language string, srcLen int) time.Duration
}

// ParseAllowance is reg's allowance for a parse of srcLen bytes of language,
// and false when reg does not report one.
func ParseAllowance(reg Registry, language string, srcLen int) (time.Duration, bool) {
	a, ok := reg.(AllowanceReporter)
	if !ok {
		return 0, false
	}
	return a.ParseAllowance(language, srcLen), true
}

// ParseAllowance implements AllowanceReporter: the size-scaled allowance (see
// budgetBase) under the configured ceiling.
func (r *registry) ParseAllowance(language string, srcLen int) time.Duration {
	if entry := grammarset.DetectLanguageByName(language); entry != nil {
		language = entry.Name
	}
	return r.cfg.budget(language, srcLen)
}

func (r *registry) Languages() []string {
	all := grammarset.AllLanguages()
	out := make([]string, 0, len(all))
	for _, e := range all {
		out = append(out, e.Name)
	}
	sort.Strings(out)
	return out
}

func newGenericParser(entry grammars.LangEntry, cfg parserConfig) *genericParser {
	return buildGenericParser(entry, cfg, entry.Language())
}

// buildGenericParser builds a parser over a given Language value. The registry
// passes the grammar's shared one; alternate passes a private copy.
func buildGenericParser(entry grammars.LangEntry, cfg parserConfig, lang *ts.Language) *genericParser {
	p := &genericParser{entry: entry, cfg: cfg}

	if lang == nil {
		p.initReason = model.ParseReasonGrammarUnavailable
		p.initErr = fmt.Errorf("grammar %q failed to load; text is indexed for search, no symbols are extracted", entry.Name)
		return p
	}
	p.lang = lang

	// Inferred query first, then GraphLume's supplement. Additive by design:
	// a future release that improves inference cannot regress us, and a
	// duplicate capture is handled by de-duplication downstream.
	query := definitionQueryText(entry)
	if !strings.Contains(query, definitionCapturePrefix) {
		// Not a fault. More than half of the embedded grammars ship no
		// definition query (or, for Angular templates, one that can only
		// record a call), so their files have a syntax tree nobody can ask
		// anything of. The file is still worth finding by its text.
		p.initReason = model.ParseReasonTextOnly
		p.initErr = fmt.Errorf("no definition query for %q; text is indexed for search, no symbols are extracted", entry.Name)
		return p
	}

	// Supertype references ride along in the same tags query, because a Tagger
	// takes exactly one. They are appended LAST so they can be removed again:
	// a query naming a node type the grammar does not have is rejected
	// outright, and a rejected tags query costs the language every symbol, not
	// just the edges. Grammars get renamed nodes across releases, so the
	// inheritance patterns degrade on their own rather than taking a language
	// down with them.
	withoutInheritance := query
	if inh := InheritanceQuery(entry.Name); inh != "" {
		query = query + "\n" + inh
	}

	// Fail fast if the combined query is invalid, so a bad supplement surfaces
	// at construction rather than silently yielding zero symbols per file.
	tagsQ, err := newQuery(query, lang)
	if err != nil {
		if query == withoutInheritance {
			p.initReason = model.ParseReasonGrammarUnavailable
			p.initErr = fmt.Errorf("tags query for %q rejected: %w", entry.Name, err)
			return p
		}
		// Retry without the supertype patterns: losing EXTENDS/IMPLEMENTS
		// edges for this language is a recall cost; losing its symbols is a
		// correctness cliff.
		var err2 error
		if tagsQ, err2 = newQuery(withoutInheritance, lang); err2 != nil {
			p.initReason = model.ParseReasonGrammarUnavailable
			p.initErr = fmt.Errorf("tags query for %q rejected: %w", entry.Name, err2)
			return p
		}
		query = withoutInheritance
	}
	p.tagsQuery = query
	p.tagsQ = tagsQ

	// A broken import query degrades imports for this language; it must not
	// cost us symbols, so the error is swallowed deliberately and the parser
	// continues without import extraction.
	if iq := ImportQuery(entry.Name); iq != "" {
		if q, err := newQuery(iq, lang); err == nil {
			p.importQuery = q
		}
	}

	// A4 — arity. Compiled only when the language ALSO has counting rules: a
	// query that captures a parameter list this package cannot count would
	// produce an arity of zero for every declaration, which is a confident
	// wrong answer rather than a missing one. Same degradation policy as the
	// queries above — a grammar that rejects one costs arity evidence for that
	// language and nothing else.
	if d, ok := arityDialectFor(entry.Name); ok {
		p.arity, p.hasArity = d, true
		if pq := ParamCountQuery(entry.Name); pq != "" {
			if q, err := newQuery(pq, lang); err == nil {
				p.paramCountQuery = q
			}
		}
		if aq := ArgCountQuery(entry.Name); aq != "" {
			if q, err := newQuery(aq, lang); err == nil {
				p.argCountQuery = q
			}
		}
	}

	// Capacity tracks parallelism: more parsers than parsing goroutines would
	// only park grown arenas.
	p.pool = make(chan *ts.Parser, runtime.NumCPU())
	return p
}

// hasChildren reports whether a tree's root has something for a query to
// match. gotreesitter v0.59 answers some unreadable files with a root ERROR
// whose children are all anonymous tokens (50,000 `{` in a Go file), and its
// query cursor then spends tens of seconds walking them to find nothing: no
// pattern names a definition, an import or a call by punctuation alone.
func hasChildren(tree *ts.Tree) bool {
	root := tree.RootNode()
	if root == nil || root.ChildCount() == 0 {
		return false
	}
	return !root.IsError() || root.NamedChildCount() > 0
}

// maxQueryDepth is the nesting depth of a syntax tree beyond which its
// definition query is not run.
//
// Executing a query checks each candidate node's ancestors, so its time grows
// with the square of the depth, and unlike the parse it has no clock to stop
// it. 10,000 nested calls in one Erlang file (30 KB, parsed in well under a
// second) took 28 s inside the query: 25 s of it comparing ancestor types. The
// cost is about 0.25 microseconds times the depth squared, so 10,000 levels is
// a few seconds. Large real-world header files with thousands of sequential declarations
// (e.g. OpenGL glext.h, qgl.h) can nest several thousand levels in tree-sitter grammars.
// A file past 10,000 is recorded as partial, with the reason in its parse note, and indexed for text search.
// A variable only so tests can lower it.
var maxQueryDepth = 10000

// deeper reports whether the tree under root has more than limit levels.
func deeper(root *ts.Node, limit int) bool {
	if root == nil {
		return false
	}
	type level struct {
		n     *ts.Node
		depth int
	}
	stack := []level{{root, 1}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if top.depth > limit {
			return true
		}
		for _, c := range top.n.Children() {
			if c == nil {
				continue
			}
			if top.depth+1 > limit {
				// A leaf is a level too; only its own children need no visit.
				return true
			}
			if c.ChildCount() > 0 {
				stack = append(stack, level{c, top.depth + 1})
			}
		}
	}
	return false
}

// warm runs one unbounded parse of empty source, once per parser, before any
// parse that is on a clock.
//
// The first parse in a grammar builds the parser's tables. For Kotlin that is
// about 0.4 s in a normal build and 2.6 s under the race detector, where the
// parse of a 100-byte file takes a millisecond. Charged to whichever file came
// first, it ran that file into its wall-clock allowance on a loaded machine:
// the parse stopped at byte 0 and the file was indexed with no symbols (seen
// as two Kotlin files with none of their classes, under a loaded race run).
// The cost does not depend on any file, so it is paid here, outside every
// allowance; a second worker that wants the same grammar waits for it rather
// than racing the clock with it.
func (p *genericParser) warm() {
	p.warmOnce.Do(func() {
		if p.lang == nil {
			return
		}
		ps := p.getParser()
		if ps == nil {
			return
		}
		defer func() {
			// A grammar that cannot parse even nothing loses only the warm-up:
			// the parse that follows meets the same fault behind its own barrier.
			if r := recover(); r != nil {
				RecoveredPanics.Add(1)
			}
		}()
		ps.SetCancellationFlag(nil)
		ps.SetTimeoutMicros(0)
		tree, err := ps.Parse(nil)
		tree.Release() // nil-safe
		if err == nil {
			p.putParser(ps, 0)
		}
	})
}

// getParser takes a pooled Parser or builds one.
func (p *genericParser) getParser() *ts.Parser {
	select {
	case ps := <-p.pool:
		return ps
	default:
		ps := ts.NewParser(p.lang)
		if keepsPreCoreEngine[p.entry.Name] {
			ps.SetAdmissionCandidateRoute(false)
		}
		return ps
	}
}

// ranOutOfBudget reports whether a stopped parse used up a limit, as opposed
// to the runtime ending a parse that made no progress, which it also reports
// as an iteration-limit stop but long before the limit (see
// TestFSharpMemberConstraintCallStallsTheParser). Only the first is read again.
func ranOutOfBudget(rt ts.ParseRuntime) bool {
	if rt.StopReason == ts.ParseStopIterationLimit {
		return rt.IterationLimit > 0 && rt.Iterations >= rt.IterationLimit
	}
	return true
}

// keepsPreCoreEngine names the grammars that stay on gotreesitter's pre-v0.58
// engine. From v0.58.0, 34 grammars parse through ccore, which matches the C
// runtime tree for tree, including the ERROR nodes C leaves where the grammar
// cannot read the text. For most languages that is the better answer. For
// Groovy it is not: the grammar is weak enough that the C-faithful tree
// loses definitions the older engine's recovery still reached (interface and
// trait declarations, abstract and interface methods, and functions in
// build.gradle; see TestLanguageConformance/groovy). Re-measure the Groovy
// conformance fixtures and remove an entry once the core keeps up.
//
// gotreesitter v0.59 puts further grammars on that route. For most of them the
// tree is as good or better (Agda, Authzed, F#, Julia, Pascal, Perl and Swift
// files that failed now read cleanly). For these six their conformance
// fixtures read worse or differently, so they stay where v0.58 had them:
//
//   - bash: the lines `A=1 B=2`, `PATH=x`, a blank one and `alias la=ls` are
//     read as one command, losing the variables and making the alias a
//     function; bitbake's shell tasks the same;
//   - haxe: an enum, a typedef that extends a type and an abstract's methods
//     are lost;
//   - make: a file the old route read cleanly gets syntax errors (spaces.mk);
//   - powershell: a class with an attribute starts on its own line rather
//     than the attribute's, as every other range of the language does;
//   - scss: the mixins, functions and rules after a keyword argument
//     (`$space: rgb`) are lost.
var keepsPreCoreEngine = map[string]bool{
	"groovy": true, "bash": true, "bitbake": true, "haxe": true, "make": true, "powershell": true, "scss": true,
}

// putParser returns a Parser, unless it has grown too large to be worth keeping.
func (p *genericParser) putParser(ps *ts.Parser, parsedBytes int) {
	if ps == nil || parsedBytes > PoolReturnLimit {
		// Dropped rather than pooled: its arena is sized to a large file and
		// pooling it would pin that memory for the life of the process.
		return
	}
	select {
	case p.pool <- ps:
	default:
		// Pool full; let this one go.
	}
}

// DrainPool discards every pooled Parser, releasing the arenas they own.
//
// Called periodically during indexing. Costs a parser construction on the next
// parse per language, which is negligible against the memory it returns.
func (p *genericParser) DrainPool() {
	if alt := p.alt.Load(); alt != nil {
		alt.DrainPool()
	}
	if p.pool == nil {
		return
	}
	for {
		select {
		case <-p.pool:
		default:
			return
		}
	}
}

func (p *genericParser) Language() string { return p.entry.Name }

// normalizeLoneCR turns a carriage return that is not part of "\r\n" into a
// line feed, byte for byte, so a classic-Mac file reads as lines to a grammar
// that only knows "\n" and "\r\n". Same length, so every offset and range
// stays valid. The input is copied only when there is something to change.
func normalizeLoneCR(src []byte) []byte {
	var out []byte
	for i, c := range src {
		if c != '\r' || (i+1 < len(src) && src[i+1] == '\n') {
			continue
		}
		if out == nil {
			out = append([]byte(nil), src...)
		}
		out[i] = '\n'
	}
	if out == nil {
		return src
	}
	return out
}

// Parse reads one file with the pure-Go runtime and, in a cgo_parser build,
// hands a file that runtime failed on or ran out of budget for to the C
// runtime (see withBackendFallback). A clean parse is never replaced.
func (p *genericParser) Parse(ctx context.Context, path string, src []byte) (*Result, error) {
	parse := p.parseFile
	if indentFromLineOne[p.entry.Name] && bytes.HasPrefix(src, utf8Mark) {
		parse = p.parseShiftedBOM
	}
	res, err := parse(ctx, path, src)
	if err != nil || res == nil {
		return res, err
	}
	return withBackendFallback(ctx, res, path, src, p.cfg.wallClockCeiling(), p.cfg.sourceLimit())
}

// parseFile is the pure-Go runtime's reading of one file, with no fallback.
// A Python file with a run of 256 comment lines or more is read with the run
// blanked (see blankCommentRuns); if that reading fails, the file is read
// again as it is.
func (p *genericParser) parseFile(ctx context.Context, path string, src []byte) (*Result, error) {
	if p.entry.Name == "python" && len(src) > 0 && !notebook.Is(path) {
		if blanked, ok := blankCommentRuns(src); ok {
			res, err := p.parseFileAsIs(ctx, path, blanked)
			if err != nil || res == nil || res.Status == StatusFailed {
				return p.parseFileAsIs(ctx, path, src)
			}
			return res, nil
		}
	}
	if out, columns, ok := rewriteLines(p.entry.Name, path, src, p.cfg.sourceLimit()); ok {
		res, err := p.parseFileAsIs(ctx, path, out)
		moveColumns(res, columns)
		return res, err
	}
	return p.parseFileAsIs(ctx, path, src)
}

func (p *genericParser) parseFileAsIs(ctx context.Context, path string, src []byte) (out *Result, outErr error) {
	res := &Result{Language: p.entry.Name, Status: StatusOK}

	if len(src) == 0 {
		skip(res, model.ParseReasonEmpty, "")
		return res, nil
	}
	if p.entry.Name == "python" && notebook.Is(path) {
		// The notebook's code cells, on the lines the notebook has them; the
		// outputs and markdown are not code and are left out (so a notebook
		// is measured against the size limit by its code, not its plots).
		py, ok := notebook.ToPython(src)
		if !ok {
			skip(res, model.ParseReasonTextOnly, "a notebook with no code cells, or not saved one source line per JSON line as Jupyter saves it")
			return res, nil
		}
		src = py
	}
	// Size before grammar: a file whose text is all that can be indexed obeys
	// the same limit as one that would be parsed.
	if limit := p.cfg.sourceLimit(); len(src) > limit {
		skip(res, model.ParseReasonTooLarge, tooLargeDetail(int64(len(src)), int64(limit)))
		return res, nil
	}
	// A byte order mark is not text of any language: blank it in place (same
	// length, so offsets hold) before any grammar reads it.
	src = langdetect.BlankBOM(src)
	src = normalizeLoneCR(src)
	written := src
	if norm := sourceNormalizers[p.entry.Name]; norm != nil {
		// A same-length rewrite of text the grammar cannot read, made before
		// the first parse; see mask_fsharp.go and mask_written.go.
		src = norm(src)
	}
	if p.initErr != nil {
		// A grammar that yields no definitions degrades THAT LANGUAGE, not the
		// run. The gap is recorded on the result so it is visible in the
		// index; returning it would abort indexing over one grammar.
		skip(res, p.initReason, p.initErr.Error())
		return res, nil //nolint:nilerr // deliberate: the gap is recorded on the result, see above
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// From here on "by" is the parser whose tree this is: p, or p's alternate
	// when the second recovery route was the one that read the file. Its
	// queries are the ones compiled against the tree's own Language.
	// readTree is the plain parse and its tags, under the given wall-clock
	// allowance. done is true when res is final (a failure) or ctx was
	// cancelled, and cerr then says which.
	readTree := func(micros uint64) (by *genericParser, tree *ts.Tree, stop stopInfo, tags []ts.Tag, implementers map[uint32]string, done bool, cerr error) {
		by, tree, stop, err := p.parseTreeWithin(ctx, src, micros)
		if cerr := ctx.Err(); cerr != nil {
			// Cancellation stops the parser mid-file and leaves a tree of
			// whatever it had read. That tree is the caller's cancellation,
			// not a fact about the file, so nothing from it is reported.
			//
			// Every tree this function does not hand back is released here,
			// on each early return: Release gives the tree's arena back to the
			// library's pool for the next parse, where dropping it leaves a
			// buffer sized to this file for the collector to find later. Nil
			// and already-released trees are no-ops, and nothing read from a
			// dropped tree survives it.
			tree.Release()
			return nil, nil, stop, nil, nil, true, cerr
		}
		if err != nil {
			// A failed parse is data about this file, not a run-level failure.
			// Spec §13 requires a parser failure to be isolated to the
			// affected file. The error is recorded ON the result so the gap
			// stays visible; returning it here would abort the whole indexing
			// run over one file.
			res.Status = StatusFailed
			res.Reason = model.ParseReasonUnspecified
			res.Err = err
			tree.Release()
			return nil, nil, stop, nil, nil, true, nil //nolint:nilerr // deliberate: recorded on the result, see above
		}
		if stop.heapCeilingStopped() {
			// The process-heap ceiling stopped the parse. What was read is a
			// prefix cut where the process happened to be, so nothing is
			// extracted from it; the file stays searchable by its text. The
			// ceiling measures the whole process heap, so the stop depends on
			// the run, not the bytes: it is out of budget (never cached, tried
			// again next run), not a text-only file.
			res.Status = StatusPartial
			res.Reason = model.ParseReasonBudgetExceeded
			res.Err = errors.New(model.FormatParseError(res.Reason, fmt.Sprintf(
				"the parse hit the process heap ceiling (%s MiB, %s) at byte %d of %d (%s); text is indexed for search, no symbols are extracted",
				os.Getenv(heapCeilingEnv), heapCeilingEnv, stop.parsedBytes, len(src), model.ParseNoteRunDependent)))
			tree.Release()
			return nil, nil, stop, nil, nil, true, nil
		}
		if deeper(tree.RootNode(), maxQueryDepth) {
			// The definition query is quadratic in nesting depth, and has no
			// clock; see maxQueryDepth. What was read is not queried.
			res.Status = StatusPartial
			res.Reason = model.ParseReasonBudgetExceeded
			res.Err = errors.New(model.FormatParseError(res.Reason, fmt.Sprintf(
				"the syntax tree nests more than %d levels deep, past what the definition query reads in bounded time; "+
					"no definitions or references are extracted from this file", maxQueryDepth)))
			tree.Release()
			return nil, nil, stop, nil, nil, true, nil
		}
		tags, implementers, err = by.tagTree(tree, src)
		if err != nil {
			res.Status = StatusFailed
			res.Reason = model.ParseReasonUnspecified
			res.Err = err
			tree.Release()
			return nil, nil, stop, nil, nil, true, nil //nolint:nilerr // deliberate: a failed query is this file's result, not the run's
		}
		return by, tree, stop, tags, implementers, false, nil
	}

	// The first parse of a file in a language the masks apply to gets a
	// shorter wall-clock allowance than the ceiling; see probeMicros.
	probe := p.cfg.probeMicros(p.entry.Name, len(src))
	ceil := p.cfg.budgetMicros(p.entry.Name, len(src))
	// From here on "by" is the parser whose tree this is: p, or p's alternate
	// when the second recovery route was the one that read the file. Its
	// queries are the ones compiled against the tree's own Language.
	by, tree, stop, tags, implementers, done, cerr := readTree(probe)
	if done {
		return doneResult(res, cerr)
	}
	// Every step below reads a tree built from a file this project did not
	// write. Most have a barrier of their own; one that has none, or code
	// between them, must still cost this file and not the indexing run, so
	// the whole extraction has one here: the panic is counted, the file is
	// recorded failed with the panic as its error, and the trees still held
	// go back to the pool (Release is a no-op on nil or a released tree).
	var mp *maskedParse
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		RecoveredPanics.Add(1)
		tree.Release()
		if mp != nil {
			mp.tree.Release()
		}
		out, outErr = &Result{
			Language: p.entry.Name,
			Status:   StatusFailed,
			Reason:   model.ParseReasonUnspecified,
			Err:      fmt.Errorf("extraction panicked: %v", r),
		}, nil
	}()
	// C, C++, Objective-C and C#: a declaration written behind a macro the
	// grammar does not know, or cut apart by a conditional-compilation group,
	// is retried once with the macros masked and the groups resolved, and the
	// retry is kept only if the guard in cmacro.go says it is better. A nil
	// answer is every file with nothing to mask and every file that parsed
	// cleanly. The two masks share that one retry.
	origSrc := src
	mp = by.retryMaskedWithin(ctx, tree, stop, src, tags, probe)
	outran := probe < ceil && stop.early && stop.reason == ts.ParseStopTimeout
	if mp == nil && outran && ctx.Err() == nil {
		// The first parse ran out of its shorter allowance and no mask
		// rescued it: it gets the whole ceiling, as every file does. The
		// short parse's tree is replaced whatever the long one returns, so
		// its arena goes back first, ready for the parse that replaces it.
		tree.Release()
		if by, tree, stop, tags, implementers, done, cerr = readTree(ceil); done {
			return doneResult(res, cerr)
		}
	}
	if mp != nil && outran && mp.unclean() && ctx.Err() == nil {
		// The mask was taken because the plain parse ran out of a wall-clock
		// allowance, and what it bought still has errors. On a slow or loaded
		// machine that is a file the plain parse would have read cleanly a
		// moment later (seen under the race detector: a C# file recorded ok on
		// one run and partial with four error nodes on the next). So the plain
		// parse gets a second, longer allowance, and if it finishes inside it
		// the decision is made as it is on a fast machine: against a complete
		// plain parse, by the same guard. A parse that does not finish inside
		// it is one the parser does not finish, and the masked reading stands.
		second := min(ceil, probe*probeSecondLook)
		by2, tree2, stop2, tags2, implementers2, done2, cerr2 := readTree(second)
		if done2 {
			// Neither the plain tree nor the masked one is read again.
			tree.Release()
			mp.tree.Release()
			return doneResult(res, cerr2)
		}
		if !stop2.early || stop2.reason != ts.ParseStopTimeout {
			// The complete plain parse replaces both earlier readings: the
			// short plain tree, and the masked tree that was judged against
			// it (a fresh retry is judged against this one below).
			tree.Release()
			mp.tree.Release()
			by, tree, stop, tags, implementers = by2, tree2, stop2, tags2, implementers2
			mp = by.retryMaskedWithin(ctx, tree, stop, src, tags, ceil)
		} else {
			// The longer parse did not finish either: the masked reading
			// stands and this tree is not read.
			tree2.Release()
		}
	}
	if mp != nil {
		// The plain tree is replaced; its arena goes back before the rest of the
		// file is read from the masked one.
		tree.Release()
		tree, stop, src, tags, implementers = mp.tree, mp.stop, mp.src, mp.tags, mp.implementers
		res.MacrosMasked = mp.count
		res.BranchesBlanked = mp.branches
		res.ConstructsMasked = mp.constructs
	}
	if cerr := ctx.Err(); cerr != nil {
		tree.Release()
		return nil, cerr
	}
	if readsWritten[by.entry.Name] && mp == nil {
		// The tree stands; everything read by its offsets is the file's own text.
		src, origSrc = written, written
		restoreWritten(by.entry.Name, written, tags)
	}
	reading, stopReading := p.cfg.startReading(ctx, tree.RootNode(), by.entry.Name, len(src))
	defer stopReading()
	if adjust := tagAdjusters[by.entry.Name]; adjust != nil {
		tags = adjust(src, tags)
	}
	if add := sourceTagAdders[by.entry.Name]; add != nil {
		tags = add(tree.RootNode(), by.lang, origSrc, tags)
	}
	if read := textTagReaders[by.entry.Name]; read != nil {
		tags = read(ctx, origSrc)
	}
	hosted := unmarkHostedTags(tags)
	res.Imports = fixImports(by.entry.Name, path, by.extractImports(tree, src))

	// Python's scope-dependent facts: what each call was made on, each nested
	// definition's qualified name, and the names its imports bring in. Nil for
	// every other language, and for a Python tree the walk could not finish.
	// See pyscope.go.
	py := by.analyzeScopes(tree, src)
	if py != nil {
		res.Imports = mergeMemberImports(res.Imports, py.members)
	}

	// Every other language: what each call was made on and what each nested
	// definition belongs to, read from the tag ranges and one walk of the
	// tree. Before the tree is dropped below — this is the last consumer of
	// it, and running after the drop is how the first receiver extraction
	// silently extracted nothing at all. See shape.go.
	var shapes *shapeFacts
	// The generic parameters the file declares, read before the tree is
	// dropped: an argument named like one is a type variable (typeargs.go).
	typeParams := typeParameterNames(tree.RootNode(), by.lang, src, by.entry.Name)
	if py == nil {
		shapes = by.analyzeShapes(tree, src, tags)
		by.applyStatedTypes(reading, tree, src, tags, shapes)
		// The names an import binds are written with the path the statement wrote,
		// so a language that rewrites its paths (langreg.go) rewrites these too.
		// No language that has bindings and a rewrite had both before Solidity.
		res.Imports = mergeMemberImports(res.Imports, fixBindings(by.entry.Name, path, by.importedBindings(tree, src)))
		res.Imports = mergeMemberImports(res.Imports, by.nestedRequires(shapes, src))
	}

	// A language that needs a fact about a definition that no query can state
	// (what an assignment is the definition OF, which object a prototype
	// method belongs to) reads it here, from the same tree, for the same
	// reason. Nil for every language without a refiner. See lang_javascript.go.
	if by.entry.Name == "rust" {
		tags = appendRustMacroTags(tree.RootNode(), by.lang, src, tags)
	}
	fixes := by.refineDefinitions(tree, src, path, tags)

	// A4 — arity, read from the same tree, for the same reason imports and
	// receivers are: it is the last chance before the tree is dropped.
	// A Swift call's and declaration's argument labels come from the same
	// matches, by the position of the name (lang_swift_labels.go).
	swiftLabels := swiftLabelReader(by.entry.Name, by.lang, src)
	// A Rust call's argument types come from them too (lang_rust_args.go).
	rustArgs := newRustArgumentReader(by.entry.Name, by.lang, src)
	onCall := swiftLabels.call
	if rustArgs != nil {
		onCall = rustArgs.callVisitor()
	}
	argCounts := by.extractCounts(by.argCountQuery, "args", tree, src, onCall)
	paramCounts := by.extractCounts(by.paramCountQuery, "params", tree, src, swiftLabels.declaration)

	// The type each function declares it returns, read from the same tree for
	// the same reason. See returns.go.
	returnTypes := by.definitionReturnTypes(tree, src, tags)
	by.scriptInstanceTypes(tree, src, tags, &returnTypes)
	defFlags := by.definitionFlags(tree, src, origSrc, tags)
	buildFlags := 0
	if by.entry.Name == "go" {
		buildFlags = goBuildFlags(path, origSrc)
	}
	// A Python test's parameters are uses of the fixtures of their names.
	pytest := by.pytestFacts(tree, src)
	if pytest != nil {
		if defFlags == nil {
			defFlags = make(map[uint32]int, len(pytest.defs))
		}
		for at, f := range pytest.defs {
			defFlags[at] |= f
		}
	}
	callBlocks := by.rubyCallBlocks(tree, tags)

	// Constructor delegation (`this(...)`, `super(...)`, `: base(...)`) has no
	// name to tag and is built from the tree. See delegation.go.
	delegations := by.constructorDelegations(tree, src)
	delegations = append(delegations, by.fieldWrites(tree, src)...)

	// Each clause head's arity, for the languages that write a function as
	// several clauses. See clausemerge.go.
	clauseKeys := by.clauseArities(tree, src, tags)

	if reading.Err() != nil && ctx.Err() == nil {
		stopReading()
		tree.Release()
		readingStopped(res, p.cfg.readingBudget(by.entry.Name, len(src)))
		return res, nil
	}

	// The verdict on the parse itself, also read from the tree.
	p.describeParse(res, tree, stop, src)
	if res.Status == StatusOK && (res.BranchesBlanked > 0 || res.ConstructsMasked > 0) {
		// A clean masked parse has no error to carry the note, and a reader
		// asking why a definition is missing must be able to see that a
		// branch was blanked or a construct masked. The status stays ok: the file was read.
		res.Err = errors.New(strings.TrimPrefix(res.maskNote(), "; "))
	}

	// Definitions in what is still ERROR after any mask, read by line shape;
	// see fallback.go. The candidates are checked against the symbols below.
	var shapeCands []shapeCandidate
	if res.Reason == model.ParseReasonSyntaxErrors {
		shapeCands = by.lineShapeCandidates(tree, src)
	}

	// Drop the tree as soon as the last consumer is done with it.
	//
	// A tree-sitter tree is one to two orders of magnitude larger than its
	// source. Holding one for even a moment longer than needed multiplies
	// across every parsing goroutine. Release hands its arena back to the
	// library's pool for the next parse rather than leaving it to the
	// collector; everything kept from the tree above is plain values (tags,
	// strings, positions), none of them a node, so nothing reads it after.
	stopReading()
	tree.Release()
	tree = nil
	_ = tree

	// callStarts maps the start byte of a call's name to where its reference
	// is recorded, for the calls a receiver's value came from (shape.go).
	var callStarts map[uint32]model.Position
	if shapes != nil && shapes.producers {
		callStarts = make(map[uint32]model.Position, len(tags))
		for _, tag := range tags {
			if isCallTag(tag.Kind) {
				callStarts[tag.NameRange.StartByte] = toRange(tag.Range).Start
				if shapes.calls[tag.NameRange.StartByte].chain {
					callStarts[tag.NameRange.StartByte] = toRange(tag.NameRange).Start
				}
			}
		}
	}

	// objectDropped remembers where a call's object has already been dropped;
	// see the reference case below.
	var objectDropped map[pySite]bool

	// nested and links join a reference to the definition of its name nested in
	// the function or block it is written in; see linkNested.
	var links []nestedLink
	var nested map[uint32]nestedDefinition
	if shapes != nil && len(shapes.links) > 0 {
		nested = make(map[uint32]nestedDefinition, len(tags))
	}

	// docLines is src split by line, built when the first definition needs it.
	var docLines [][]byte
	var requalified []requalifiedOwner

	// Groovy's grammar reads a method written with modifiers and no return type
	// (`private helper(x) { x }`) and a constructor as a CALL, and the definition
	// query takes the same identifier as the method's name. A method does not call
	// itself from the line that declares it, so a call tag on a name that a
	// definition tag names is the declaration read twice.
	var declaredAt map[uint32]struct{}
	if p.entry.Name == "groovy" {
		declaredAt = make(map[uint32]struct{}, 16)
		for _, tag := range tags {
			if strings.HasPrefix(tag.Kind, "definition") {
				declaredAt[tag.NameRange.StartByte] = struct{}{}
			}
		}
	}

	for i, tag := range tags {
		if declaredAt != nil && isCallTag(tag.Kind) {
			if _, declared := declaredAt[tag.NameRange.StartByte]; declared {
				continue
			}
		}
		switch {
		case strings.HasPrefix(tag.Kind, "definition"):
			// A tag from a host's own patterns (a component file's script) is
			// judged by that host's rules, not by the script language's
			// refiner, which would drop what a plain script does not define.
			fix, fixed := fixes[tag.NameRange.StartByte]
			if fixed && !hosted[i] {
				if fix.drop {
					continue
				}
				if fix.name != "" {
					tag.Name = fix.name
				}
				if fix.kind != "" {
					tag.Kind = fix.kind
				}
			}
			if isAnonymousName(tag.Name) || isKeywordName(p.entry.Name, tag.Name) {
				continue
			}
			sym := p.toSymbol(tag)
			sym.Range = directiveRange(sym.Range, tag.Range, src)
			if hasSignature(sym.Kind) {
				sym.Signature = declarationSignature(src, int(tag.NameRange.StartByte))
				if p.entry.Name == "objc" && sym.Kind == model.KindMethod {
					sym.Signature = withObjCSwiftName(sym.Signature, src, tag.Range.StartByte, tag.Range.EndByte)
				}
				if labels := swiftLabels.declared[tag.NameRange.StartByte]; labels != "" {
					sym.Signature = model.WithSwiftLabels(sym.Signature, sym.Name, labels, swiftLabels.types[tag.NameRange.StartByte])
				}
				if sel := swiftLabels.selectors[tag.NameRange.StartByte]; sel != "" {
					sym.Signature = model.WithSwiftSelector(sym.Signature, sel)
				}
				if docLines == nil {
					docLines = bytes.Split(src, []byte("\n"))
				}
				sym.Doc = leadingDoc(p.entry.Name, docLines, sym.Range.Start.Line, int(tag.NameRange.StartPoint.Row)+1)
			}
			// Keyed by the line of the NAME, not of the range: an annotation or an
			// attribute above the declaration starts the range a line or more earlier
			// than the name the arity query captured.
			sym.ParamCount = paramCounts[callSite{line: int(tag.NameRange.StartPoint.Row) + 1, name: sym.Name}]
			sym.ReturnType = returnTypes[tag.NameRange.StartByte]
			f := defFlags[tag.NameRange.StartByte] | buildFlags
			if fixed && !hosted[i] {
				f |= fix.flags
			}
			sym.Private, sym.Trait = f&model.SymbolFlagPrivate != 0, f&model.SymbolFlagTrait != 0
			sym.Singleton, sym.Conditional, sym.RefImpl = f&model.SymbolFlagSingleton != 0, f&model.SymbolFlagConditional != 0, f&model.SymbolFlagRefImpl != 0
			sym.Fixture = f&model.SymbolFlagFixture != 0
			sym.Callable = f&model.SymbolFlagCallable != 0
			sym.Alias = f&model.SymbolFlagAlias != 0
			sym.AddsMethod = f&model.SymbolFlagAddsMethod != 0
			sym.OptIn = f&model.SymbolFlagOptIn != 0
			if docLines == nil {
				docLines = bytes.Split(src, []byte("\n"))
			}
			sym.Deprecated = isDeprecated(p.entry.Name, docLines, sym.Range.Start.Line, int(tag.NameRange.StartPoint.Row)+1)
			if py != nil {
				// A nested definition is qualified by what encloses it, so that
				// two classes' `save` are two names. Module-level definitions
				// are absent from the map and keep the default.
				if q, ok := py.qualNames[callSite{line: sym.Range.Start.Line, name: sym.Name}]; ok {
					sym.FQN = model.DefaultFQN(path, q)
				}
			} else if shapes != nil {
				// The same for every other language: `Context.Set`,
				// `outer.<locals>.inner`.
				if q, ok := shapes.quals[tag.NameRange.StartByte]; ok {
					sym.FQN = model.DefaultFQN(path, q)
				}
			}
			if fixed && fix.owner != "" {
				was := sym.FQN
				if was == "" {
					was = model.DefaultFQN(path, sym.Name)
				}
				within := ""
				if shapes != nil {
					within = shapes.within[tag.NameRange.StartByte]
				}
				sym.FQN = model.DefaultFQN(path, within+fix.owner+"."+sym.Name)
				if was != sym.FQN {
					requalified = append(requalified, requalifiedOwner{was, sym.FQN, sym.Range})
				}
			}
			bodyEnd := int(tag.Range.EndByte)
			if fixed && !hosted[i] && fix.endLine > 0 {
				sym.Range.End = model.Position{Line: fix.endLine, Col: fix.endCol}
				bodyEnd = offsetOf(src, sym.Range.End)
			}
			if hasSignature(sym.Kind) {
				definitionHashes(src, &sym, int(tag.Range.StartByte), int(tag.NameRange.StartByte), bodyEnd)
			}
			if nested != nil {
				nested[tag.NameRange.StartByte] = nestedDefinition{at: sym.Range.Start, kind: sym.Kind}
			}
			if tag.Kind == macroDefinitionTag {
				// A macro_rules! is a function by kind and a macro by name:
				// `src/error.rs:print_error!`. See macroFQNMarker.
				if sym.FQN == "" {
					sym.FQN = model.DefaultFQN(path, sym.Name)
				}
				sym.FQN += macroFQNMarker
			}
			res.Symbols = append(res.Symbols, sym)
		case strings.HasPrefix(tag.Kind, "reference"):
			if tag.Name == "" && isSupertypeRef(tag.Kind) {
				// An `extends ,` the grammar recovered into a clause with no
				// name: there is no supertype to point an edge at.
				continue
			}
			bareCall := tag.Kind == rubyBareKind || tag.Kind == elixirBareCaptureKind
			switch tag.Kind {
			case rubyBareKind:
				tag.Kind = "reference.call"
			case elixirBareCaptureKind:
				tag.Kind = elixirCaptureKind
			}
			r := Reference{
				Name:  tag.Name,
				Kind:  tag.Kind,
				Range: toRange(tag.Range),
			}
			if shapes != nil && isCallTag(tag.Kind) && shapes.calls[tag.NameRange.StartByte].chain {
				// A call on the result of a call is recorded where its own name
				// is: the range of the whole expression starts where the chain
				// does, which every call in the chain shares (chain.go).
				r.Range.Start = toRange(tag.NameRange).Start
			}
			// Matched by position: the receiver query captures @name at the
			// same identifier the tags query reported, so the two agree on
			// where the call is without either having to know about the other.
			//
			// Supertype references are excluded because a receiver is a
			// property of a CALL — the object a method was invoked on — and a
			// supertype has none. The match is keyed by line and name, so
			// `class Foo extends Bar` sharing a line with a `Bar(...)` call
			// would otherwise attach a receiver the resolver would then use to
			// narrow candidates for a relation that has no receiver at all.
			if !isSupertypeRef(tag.Kind) {
				site := callSite{line: r.Range.Start.Line, name: r.Name}
				if py != nil {
					// The scope walk saw every call in the file and keyed each
					// by the position the tags query reports, so its answer
					// replaces the line-keyed one outright: an empty receiver
					// here means the source wrote a bare name.
					at := pySite{line: r.Range.Start.Line, col: r.Range.Start.Col, name: r.Name}
					if py.notCalls[at] {
						// The object of a method call, tagged as a call, where
						// the object is a local value. Not a call and not a
						// use of anything the index holds.
						//
						// `run.run()` is the one shape where the object and
						// the method share a name, so TWO references arrive
						// at this position with this name and only one of
						// them is the object. Exactly one is dropped; the
						// other is the call, and keeps its receiver below.
						_, alsoCalled := py.receivers[at]
						if !alsoCalled || !objectDropped[at] {
							if objectDropped == nil {
								objectDropped = make(map[pySite]bool, 4)
							}
							objectDropped[at] = true
							res.Qualifiers++
							continue
						}
					}
					r.Receiver = py.receivers[at]
					r.ReceiverKind = py.receiverKind(at)
					if from, ok := py.producers[at]; ok {
						r.Value = model.Position{Line: from.line, Col: from.col}
					}
					if py.indirect[at] {
						r.Kind += IndirectCallSuffix
					}
					if isCallTag(tag.Kind) {
						r.Header = py.headers[at]
					}
				} else if shapes != nil && isCallTag(tag.Kind) {
					shape, ok := shapes.calls[tag.NameRange.StartByte]
					switch {
					case !ok:
						// The walk did not reach it; the shape is unknown and
						// is recorded as that.
						r.Receiver, r.ReceiverKind = model.OpaqueReceiver, model.ReceiverExpr
					case shape.notCall:
						// The receiver or qualifier of a call, tagged as a
						// call: `reader` in `reader.peek()`. Not a call.
						res.Qualifiers++
						continue
					default:
						r.Receiver, r.ReceiverKind = shape.receiver, shape.kind
						r.TypeArgs = shape.typeArgs
						if shape.member {
							r.Kind += DestructuredCallSuffix
						}
						if shape.indirect {
							r.Kind += IndirectCallSuffix
						}
						if shape.from != 0 {
							// The call the receiver's value came from, by the
							// position its own reference is recorded at.
							r.Value = callStarts[shape.from]
							r.Reassigns = shape.reassigns
						}
					}
				}
				// Matched the same way and excluded for the same reason: a
				// supertype clause is not a call and has no argument list, so
				// `class Foo extends Bar` sharing a line with a `Bar(...)` call
				// must not inherit that call's argument count.
				r.ArgCount = argCounts[site]
				r.Block = callBlocks[tag.NameRange.StartByte]
				if p.entry.Name == "c_sharp" && r.Receiver != "" {
					r.ReceiverGeneric = receiverEndsInTypeArgs(src, int(tag.NameRange.StartByte))
				}
			}
			if p.entry.Name == "c_sharp" && strings.HasSuffix(tag.Kind, ".call.new") && r.TypeArgs == "" {
				// `new Options<int>()`: the arguments follow the name. A `new`
				// with none written names a non-generic type (the language
				// never infers a class's arguments), which the resolver reads
				// from this field staying empty on a creation.
				r.TypeArgs = typeArgumentsAfter(src, int(tag.NameRange.StartByte)+len(tag.Name))
			}
			if isSupertypeRef(tag.Kind) && typeArgLanguages[p.entry.Name] {
				// `implements Repo<Order>`: the arguments follow the name.
				r.TypeArgs = typeArgumentsAfter(src, int(tag.NameRange.StartByte)+len(tag.Name))
			}
			if t, ok := implementers[tag.NameRange.StartByte]; ok && isSupertypeRef(tag.Kind) {
				r.Receiver, r.ReceiverKind = t, model.ReceiverImplementer
			} else if isSupertypeRef(tag.Kind) {
				// The qualifier the supertype is written with, if any. See
				// supertypeQualifier.
				r.Receiver = supertypeQualifier(p.entry.Name, src, tag.NameRange.StartByte)
			}
			if bareCall {
				r.Receiver, r.ReceiverKind = "", model.ReceiverBare
			}
			r.TypeArgs = maskTypeParameters(r.TypeArgs, typeParams)
			if labels := swiftLabels.called[tag.NameRange.StartByte]; labels != "" && isCallTag(tag.Kind) {
				r.TypeArgs = labels
			}
			if rustArgs != nil && isCallTag(tag.Kind) {
				r.TypeArgs = rustArgs.called[tag.NameRange.StartByte]
			}
			if shapes != nil {
				if l, ok := shapes.links[tag.NameRange.StartByte]; ok {
					r.Outside = l.outside
					if l.def != 0 || l.owner != 0 {
						links = append(links, nestedLink{ref: len(res.References), localLink: l})
					}
				}
			}
			res.References = append(res.References, r)
		}
	}
	linkNested(res.References, links, nested)

	res.References = append(res.References, delegations...)
	if pytest != nil {
		res.References = append(res.References, pytest.refs...)
	}
	requalifyLocals(res.Symbols, requalified)
	res.Symbols = mergeClauses(dedupeSymbols(res.Symbols), clauseKeys)
	if len(res.Symbols) > 0 {
		if docLines == nil {
			docLines = bytes.Split(src, []byte("\n"))
		}
		attachRationale(p.entry.Name, docLines, res.Symbols)
	}
	if len(shapeCands) > 0 {
		res.Symbols, res.RecoveredByShape = addRecovered(res.Symbols, shapeCands, src)
		if res.RecoveredByShape > 0 && res.Err != nil {
			res.Err = errors.New(res.Err.Error() + recoveredNote(res.RecoveredByShape))
		}
	}

	// The status was decided by describeParse and is NOT revisited here.
	// "Parsed cleanly and declared nothing" is a complete, correct reading of
	// a file of constants, a package comment or a migration; recording it as
	// partial would make a healthy repository degraded and leave
	// the word meaning two unrelated things.
	if cerr := ctx.Err(); cerr != nil {
		// The stated-type scan stops when ctx is done and keeps what it had
		// read, so a result finished after a cancellation or a deadline may
		// lack facts with nothing on it to say so. It is the caller's
		// cancellation, as it is everywhere above, not a reading of the file.
		return nil, cerr
	}
	return res, nil
}

// requalifiedOwner is a definition a refinement gave an owner to: what it was
// called before, what it is called now, and where it is.
type requalifiedOwner struct {
	was, now string
	at       model.Range
}

// requalifyLocals names what a definition holds after the definition's own new
// name. The functions inside `const svc = { list() { const g = () => 1 } }` are
// `svc.list.<locals>.g`, or a call of g written in svc.list would not see it.
func requalifyLocals(symbols []model.Symbol, owners []requalifiedOwner) {
	for _, o := range owners {
		prefix := o.was + "." + pyLocals + "."
		for i := range symbols {
			s := &symbols[i]
			if rest, ok := strings.CutPrefix(s.FQN, prefix); ok &&
				s.Range.Start.Line >= o.at.Start.Line && s.Range.End.Line <= o.at.End.Line {
				s.FQN = o.now + "." + pyLocals + "." + rest
			}
		}
	}
}

// doneResult is what Parse returns when the first parse ended it: the
// context's error and no result when it was cancelled, else the result that
// records the failure.
func doneResult(res *Result, cerr error) (*Result, error) {
	if cerr != nil {
		return nil, cerr
	}
	return res, nil
}

// skip records that no tree was attempted, and why.
func skip(res *Result, reason model.ParseReason, detail string) {
	res.Status = StatusSkipped
	res.Reason = reason
	res.Err = errors.New(model.FormatParseError(reason, detail))
}

// tooLargeDetail is the text stored for a file over the size limit. Shared
// with the pipeline, which writes the same reason for a file discovery refused
// to read, so the two cannot describe one limit in two ways.
func tooLargeDetail(size, limit int64) string {
	return fmt.Sprintf("%d bytes, over the %d byte limit (index.max_file_bytes)", size, limit)
}

// TooLargeError is the files.parse_error text for a file of size bytes that is
// over limit.
func TooLargeError(size, limit int64) string {
	return model.FormatParseError(model.ParseReasonTooLarge, tooLargeDetail(size, limit))
}

func (c parserConfig) sourceLimit() int {
	if c.maxSourceBytes <= 0 {
		return DefaultMaxSourceBytes
	}
	return c.maxSourceBytes
}

func (c parserConfig) wallClockCeiling() time.Duration {
	if c.ceiling <= 0 {
		return DefaultParseCeiling
	}
	return c.ceiling
}

// budget is how long one parse of srcLen bytes of language may run: the
// size-scaled allowance (see budgetBase), never more than the ceiling. A
// ceiling the caller set below the default is the allowance, which is what a
// test wants of a one-millisecond one; one set above it is honoured as
// written, since an operator who raised it meant every file to have it. Under
// the race detector the size-scaled allowance is stretched by probeScale, as
// the first-parse one is, still never past the ceiling.
func (c parserConfig) budget(language string, srcLen int) time.Duration {
	ceiling := c.wallClockCeiling()
	if ceiling != DefaultParseCeiling {
		return ceiling
	}
	base, perKiB := budgetBase, budgetPerKiB
	if slow, ok := slowGrammarBudgets[language]; ok {
		base, perKiB = slow.base, slow.perKiB
	}
	return min(ceiling, (base+time.Duration(srcLen>>10)*perKiB)*probeScale)
}

// budgetMicros is budget in the unit the parser takes it in, never zero.
func (c parserConfig) budgetMicros(language string, srcLen int) uint64 {
	us := c.budget(language, srcLen).Microseconds()
	if us < 1 {
		return 1
	}
	return uint64(us)
}

// The first parse of a file in a language the masks apply to is given
// probeBase plus probePerKiB for each KiB of source, when that is less than
// the ceiling.
const (
	probeBase   = 2 * time.Second
	probePerKiB = 10 * time.Millisecond
)

// probeSecondLook is how many times the first allowance the plain parse is
// given when it ran out of the first one and the masked reading that replaced
// it still has errors. It bounds what a file the parser never finishes costs
// (the 60 s ceiling is not paid again: a five-line C++ file that stalls costs
// 2 s for the first parse and 4 s for this one) and is what keeps a verdict
// the same on a machine up to three times slower than the one the allowance
// was measured on.
const probeSecondLook = 2

// probeMicros is the wall-clock allowance of the first parse of a file, in
// microseconds.
//
// WHY LESS THAN THE CEILING. In google/benchmark, test/benchmark_test.cc held
// one worker for the whole 60 s ceiling and was recorded as incomplete. The
// time was not in the work limits' reach: it was one dispatch of the library's
// third full-parse retry pass, entered at iteration 2,299 of a limit of
// 295,950, which neither returns nor counts. The first two passes die with no
// live stack at a macro between a return type and a name
// (`int BENCHMARK_NOINLINE Factorial(int n) {`), the third recovers past it
// and stalls at `std::complex<double>>` 8,000 bytes later. The first pass takes
// 80 ms; with the macro blanked the whole file parses in 107 ms. A cut of the
// file to five lines (see TestAStalledParseIsRescuedByTheMask) stalls the same
// way. So a file in a masked language that outruns this allowance is offered
// to the masks, whose retry takes milliseconds, before it is given the rest of
// the ceiling.
//
// WHAT IT DOES NOT CHANGE. A file that finishes inside the allowance gets the
// result it got before. A file that does not finish and is not rescued is
// parsed again with the whole ceiling, so no file is stopped sooner than it
// was; what a file near the allowance pays is a second parse. The allowance
// is generous against what was measured here (redis src/module.c, 693 KB of
// C, takes 0.3 s in the table above and is allowed 9 s; the first pass of
// benchmark_test.cc takes 80 ms and is allowed 2 s), but it is a wall-clock
// figure, and a file that ran out of it on a slow machine and not on a fast
// one would get the masked reading on the first and the plain one on the
// second. One was seen, under the race detector with every package's tests
// running at once, and the second look in Parse (probeSecondLook) is the
// answer to it: a masked reading that still has errors is not kept on the
// strength of the short allowance alone.
func (c parserConfig) probeMicros(language string, srcLen int) uint64 {
	full := c.budgetMicros(language, srcLen)
	if !maskedLanguages[language] && !condLanguages[language] || language == "fsharp" {
		// F# reads conditional compilation through the same mask but keeps
		// the whole ceiling for its first parse: with a short allowance the
		// parser returned a finished tree with no definitions in it for a
		// file it reads in about 2.5 s (Fable's tests/Rust DateTimeTests.fs,
		// 15 definitions with the ceiling, none with 2.27 s), without
		// reporting a stop.
		return full
	}
	us := (probeBase + time.Duration(srcLen>>10)*probePerKiB).Microseconds() * probeScale
	if us < 1 {
		us = 1
	}
	return min(full, uint64(us))
}

// stopInfo is what the parser reported about a parse that ended before the end
// of the input. The zero value means it ran to completion.
type stopInfo struct {
	early       bool
	reason      ts.ParseStopReason
	memSource   string // which memory guard, when reason is the memory budget
	parsedBytes int
	iterations  int
	iterLimit   int
	nodes       int
	nodeLimit   int
}

// parseTree parses src, and when the parser stops short of the end, tries once
// more by its other recovery route and keeps whichever attempt read further.
// It returns the parser whose queries match the tree, which is p or p's
// alternate.
//
// WHY A SECOND ATTEMPT. gotreesitter has two ways of recovering from input its
// grammar does not accept: a port of the C runtime's cost-based recovery, on by
// default for the grammars certified for it, and the older resynchronising
// recovery it replaced. They fail on different files. With v0.57.0 the first
// one gives up outright ("invariant_violation") on eleven of redis's 1,025 C
// files, at a `#define` inside an array initialiser, 1,870 bytes into the
// 115 KB of src/bitops.c; the second reads every one of them to the end. And it
// was the first that took quadratic time in v0.50.1 where the second did not.
// So a parse the default route abandons is retried on the other, and a file is
// recorded as incomplete only when both stop early.
//
// A parse stopped by the wall-clock ceiling is NOT retried. The ceiling exists
// to bound the time one file can take, and a second attempt would double it.
func (p *genericParser) parseTree(ctx context.Context, src []byte) (*genericParser, *ts.Tree, stopInfo, error) {
	return p.parseTreeWithin(ctx, src, p.cfg.budgetMicros(p.entry.Name, len(src)))
}

// parseTreeWithin is parseTree with the wall-clock allowance given in
// microseconds. See probeMicros for why a first parse may be given less than
// the ceiling.
func (p *genericParser) parseTreeWithin(ctx context.Context, src []byte, micros uint64) (*genericParser, *ts.Tree, stopInfo, error) {
	by, tree, stop, err := p.parseTreeRoutes(ctx, src, micros)
	return by, tree, stop.settled(len(src)), err
}

// settled turns a stop that did not leave anything unread into no stop.
//
// The parser reports `accepted_prefix` when it accepted a tree before the end
// of the input and left the rest outside the root. If it had read every token
// to the end of the file, no budget ran out and nothing is unread: it is a file
// the grammar could not make sense of at its tail, and that is a syntax error
// (the tree carries the error flag and error nodes), not an incomplete parse.
// Two 17-byte files of rack, `### TestFile ###`, were recorded as incomplete
// this way, with 2 of 10,000 iterations used, and that alone made the index
// degraded. It is applied after the other recovery route has had its chance:
// a route that reads the file as a tree is better than one that gives up.
func (s stopInfo) settled(srcLen int) stopInfo {
	if s.early && s.reason == ts.ParseStopAcceptedPrefix && s.parsedBytes >= srcLen {
		return stopInfo{}
	}
	return s
}

// parseTreeRoutes is parseTree's two attempts, before the verdict is settled.
func (p *genericParser) parseTreeRoutes(ctx context.Context, src []byte, micros uint64) (*genericParser, *ts.Tree, stopInfo, error) {
	tree, stop, err := p.parseOnceWithin(ctx, src, micros)
	if err != nil || !stop.early || !stop.retryable() || ctx.Err() != nil {
		return p, tree, stop, err
	}
	alt := p.alternate()
	if alt == nil {
		return p, tree, stop, nil
	}

	tree2, stop2, err2 := alt.parseOnceWithin(ctx, src, micros)
	if h := altRetryHook.Load(); h != nil {
		(*h)(p.entry.Name, err2 == nil && tree2 != nil && (!stop2.early || stop2.parsedBytes > stop.parsedBytes))
	}
	if err2 != nil || tree2 == nil {
		// The second route failed outright. The first attempt's partial tree
		// is still the best reading there is.
		tree2.Release()
		return p, tree, stop, nil //nolint:nilerr // deliberate: the first attempt's result stands
	}
	// The route that loses is never read: its arena goes back to the pool.
	if !stop2.early || stop2.parsedBytes > stop.parsedBytes {
		tree.Release()
		return alt, tree2, stop2, nil
	}
	tree2.Release()
	return p, tree, stop, nil
}

// retryable reports whether a stopped parse is worth a second attempt on the
// other recovery route.
func (s stopInfo) retryable() bool {
	switch s.reason {
	case ts.ParseStopTimeout, ts.ParseStopCancelled:
		return false
	}
	return true
}

// alternate returns the parser for this language's other recovery route, or
// nil when the language has only one.
//
// HOW THE ROUTE IS SELECTED. gotreesitter chooses the recovery route per
// Language value, from two exported fields: the cost-based port runs when the
// grammar is CRecoveryCostCompetitionCapable and
// CRecoveryCostCompetitionEnabledByDefault. So the alternate is a SECOND
// Language value for the same grammar, loaded from the same embedded blob, with
// the second field cleared before anything parses with it. Nothing global is
// touched: the registry's own Language, and every parse on the default route,
// are unaffected. (The library also reads a GOT_C_RECOVERY environment
// variable, but it caches what it derives from it per Language on first use, so
// flipping it at run time changes nothing reliably. This does not use it.)
//
// The alternate has its own queries, compiled against its own Language, and its
// own parser pool. It is built on first need, so a repository none of whose
// files stop early never pays for it.
func (p *genericParser) alternate() *genericParser {
	if p.isAlternate || p.lang == nil || !p.lang.CRecoveryCostCompetitionCapable ||
		!p.lang.CRecoveryCostCompetitionEnabledByDefault {
		return nil
	}
	p.altOnce.Do(func() {
		blob := grammarset.BlobByName(p.entry.Name)
		if len(blob) == 0 {
			return
		}
		lang, err := grammars.LoadLanguage(p.entry.Name, blob)
		if err != nil || lang == nil {
			return
		}
		lang.CRecoveryCostCompetitionEnabledByDefault = false
		alt := buildGenericParser(p.entry, p.cfg, lang)
		if alt.initErr != nil {
			return
		}
		alt.isAlternate = true
		p.alt.Store(alt)
	})
	return p.alt.Load()
}

// parseOnce runs one parse, in the calling goroutine, under three guards.
//
// IN THE CALLING GOROUTINE is the point. Starting a goroutine, waiting
// five seconds and returning would leave the parse running, and gotreesitter might seem
// to have no cancellation hook. It has two, and both are used here, so a parse
// that is stopped actually stops and nothing outlives this call. Abandoned
// parses are why a pool of four workers was measured using 6.8 cores and tens
// of gigabytes on the Linux kernel: each kept its core and its arena while the
// worker that started it moved on.
//
//  1. Work limits. The parser counts its own iterations, nodes, stack depth and
//     arena bytes against limits derived from the source length, and stops
//     itself when one is reached. These are deterministic.
//  2. A cancellation flag, set when ctx is cancelled. The parser polls it.
//  3. A wall-clock ceiling (Parser.SetTimeoutMicros), polled the same way. A
//     last resort; see DefaultParseCeiling.
//
// All three stop the parser from inside its own loop, between steps. The
// parser returns the tree it had built so far, and the caller extracts what it
// can from it.
//
// WHAT IS NOT BOUNDED: the time of a single parser step, and the queries that
// run over the finished tree. The flag and the clock are polled about once per
// thousand steps, so a step that itself runs long delays the stop; and query
// execution has its own per-pattern work budget in the library but no clock.
// Both are bounded in practice by the size limit on the source.
func (p *genericParser) parseOnce(ctx context.Context, src []byte) (tree *ts.Tree, stop stopInfo, err error) {
	return p.parseOnceWithin(ctx, src, p.cfg.budgetMicros(p.entry.Name, len(src)))
}

// parseOnceCalls counts every tree-sitter parse started by parseOnceWithin.
// Tests read it to assert how many parses a file costs (one when nothing needs
// masking, two at most when the masks apply); nothing else does.
var parseOnceCalls atomic.Uint64

// parseOnceWithin is parseOnce with the wall-clock allowance given in
// microseconds (never zero, which the parser reads as no limit).
func (p *genericParser) parseOnceWithin(ctx context.Context, src []byte, micros uint64) (tree *ts.Tree, stop stopInfo, err error) {
	return p.parseOnceFrom(ctx, src, micros, nil, true)
}

// parseOnceFrom is parseOnceWithin, reparsing incrementally from old when old
// is not nil. old must already carry the edit that turns its source into src
// (Tree.Edit); the caller keeps ownership of it and releases it once.
//
// bounded false parses with no cancellation flag and no clock. Only for a
// source a bounded parse has already read to the end, or an incremental
// reparse from such a tree; see opentrees.go for why the controls are left off.
func (p *genericParser) parseOnceFrom(ctx context.Context, src []byte, micros uint64, old *ts.Tree, bounded bool) (tree *ts.Tree, stop stopInfo, err error) {
	parseOnceCalls.Add(1)
	p.warm()
	ps := p.getParser()
	if ps == nil {
		return nil, stop, fmt.Errorf("parser unavailable for %q", p.entry.Name)
	}
	if micros == 0 {
		micros = p.cfg.budgetMicros(p.entry.Name, len(src))
	}

	// A fresh flag per parse, never one stored on the pooled parser: the
	// cancellation callback below may run a moment after this call decides to
	// return, and it must not be able to cancel whatever parse the parser is
	// handed next.
	var cancelFlag uint32
	if bounded {
		ps.SetCancellationFlag(&cancelFlag)
		ps.SetTimeoutMicros(micros)
	} else {
		ps.SetCancellationFlag(nil)
		ps.SetTimeoutMicros(0)
	}
	if p.cfg.iterationLimit > 0 {
		ps.SetParseWorkLimits(ts.ParseWorkLimits{IterationLimit: p.cfg.iterationLimit})
	}

	fired := make(chan struct{})
	unregister := context.AfterFunc(ctx, func() {
		atomic.StoreUint32(&cancelFlag, 1)
		close(fired)
	})

	reusable := false
	defer func() {
		if !unregister() {
			// The callback has started. Wait for it, so that no goroutine
			// this call caused is still running when it returns.
			<-fired
		}
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
			// The parser's internal state is unknown after a panic, so it is
			// dropped and not returned to the pool.
			tree, stop, err = nil, stopInfo{}, fmt.Errorf("parser panicked: %v", r)
			return
		}
		if reusable {
			ps.SetCancellationFlag(nil)
			p.putParser(ps, len(src))
		}
	}()

	if old != nil {
		tree, err = ps.ParseIncremental(src, old)
	} else {
		tree, err = ps.Parse(src)
		// The runtime's default (certified) route answers a parse it stopped
		// on a limit with an empty ERROR tree, where its legacy engine keeps
		// the part it read. The contract here is the second: definitions
		// before the stop are kept. So a stopped parse that kept nothing is
		// read once more on the legacy route, under the same limits, unless
		// the caller cancelled it.
		if err == nil && tree != nil && tree.ParseStoppedEarly() && ctx.Err() == nil &&
			!keepsPreCoreEngine[p.entry.Name] && ranOutOfBudget(tree.ParseRuntime()) &&
			(tree.RootNode() == nil || tree.RootNode().ChildCount() == 0) {
			tree.Release()
			ps.SetAdmissionCandidateRoute(false)
			tree, err = ps.Parse(src)
			ps.ClearAdmissionCandidateRoute()
		}
	}
	if err != nil {
		tree.Release() // nil-safe; a tree that came with an error is never read
		return nil, stop, fmt.Errorf("parser error: %w", err)
	}
	if tree == nil || tree.RootNode() == nil {
		reason := ts.ParseStopNone
		if tree != nil {
			reason = tree.ParseStopReason()
			tree.Release()
		}
		return nil, stop, fmt.Errorf("parser produced no tree (stop reason %q)", reason)
	}

	if tree.ParseStoppedEarly() {
		rt := tree.ParseRuntime()
		stop = stopInfo{
			early:       true,
			reason:      rt.StopReason,
			memSource:   rt.MemoryBudgetStopSource,
			parsedBytes: int(rt.LastTokenEndByte),
			iterations:  rt.Iterations,
			iterLimit:   rt.IterationLimit,
			nodes:       rt.NodesAllocated,
			nodeLimit:   rt.NodeLimit,
		}
		if stop.parsedBytes > len(src) {
			stop.parsedBytes = len(src)
		}
		// A parser that was stopped mid-file is not pooled. It is cheap to
		// rebuild and its arena is sized to a file that was by definition
		// unusual.
		return tree, stop, nil
	}

	reusable = true
	return tree, stop, nil
}

// tagTree runs the definitions-and-references query over a parsed tree.
//
// Behind a panic barrier for the same reason parsing is: the tree was built
// from a file this project did not write, and a query walking a malformed tree
// must cost that file's result, never the indexing run.
//
// implementers maps the start byte of a supertype reference's name to the type
// that declares it, for the one construct whose declaring type is not a symbol
// on the reference's line: Rust's `impl Trait for Type`. See implementer.go.
func (p *genericParser) tagTree(tree *ts.Tree, src []byte) (tags []ts.Tag, implementers map[uint32]string, err error) {
	defer func() {
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
			tags, implementers, err = nil, nil, fmt.Errorf("tags query panicked: %v", r)
		}
	}()

	var matches []ts.QueryMatch
	if hasChildren(tree) {
		matches = p.tagsQ.Execute(tree)
	}
	tags = make([]ts.Tag, 0, len(matches))
	for _, m := range matches {
		var tag ts.Tag
		var implementer string
		var impl *ts.Node
		for _, c := range m.Captures {
			switch {
			case c.Name == "implementer":
				implementer = c.Node.Text(src)
			case c.Name == "impl":
				impl = c.Node
			case c.Name == "name":
				tag.Name = cleanName(p.entry.Name, c.Node.Text(src))
				tag.NameRange = c.Node.Range()
			case strings.HasPrefix(c.Name, "definition.") || strings.HasPrefix(c.Name, "reference."):
				tag.Kind = c.Name
				tag.Range = c.Node.Range()
			}
		}
		if tag.Kind == "" {
			continue
		}
		if tag.Name == "" {
			// A pattern with no @name names the whole tagged node, which is
			// what gotreesitter's own Tagger does.
			if int(tag.Range.EndByte) <= len(src) && tag.Range.StartByte <= tag.Range.EndByte {
				tag.Name = string(src[tag.Range.StartByte:tag.Range.EndByte])
			}
			tag.NameRange = tag.Range
		}
		if p.entry.Name == "objc" && strings.HasPrefix(tag.Kind, "definition.") && isKeywordName("objc", tag.Name) {
			// `if (x) {` read as a function in a region the parser could not
			// read. Dropped here and not only when symbols are made, so that a
			// conditional mask whose parse still holds one is not refused for
			// it (maskGuard): the plain parse holds it too.
			continue
		}
		if implementer != "" {
			if isImplTypeParameter(p.lang, impl, implementer, src) {
				// `impl<T: Bound> Trait for T` names no single type.
				continue
			}
			if implementers == nil {
				implementers = map[uint32]string{}
			}
			implementers[tag.NameRange.StartByte] = implementer
		}
		tags = append(tags, tag)
	}
	if add := treeTagAdders[p.entry.Name]; add != nil {
		tags = add(tree.RootNode(), p.lang, src, tags)
	}
	if add := treeSupertypeAdders[p.entry.Name]; add != nil {
		more, by := add(tree.RootNode(), p.lang, src)
		tags = append(tags, more...)
		for at, t := range by {
			if implementers == nil {
				implementers = map[uint32]string{}
			}
			implementers[at] = t
		}
	}
	return tags, implementers, nil
}

// describeParse sets the result's status from what the parser reported.
//
// Three outcomes, each a statement about the parse and none about what was
// extracted:
//
//   - the parser stopped before the end of the file: partial, with how far it
//     got and which limit stopped it;
//   - it reached the end and reported error or missing nodes: partial, with
//     how many and where the first one is;
//   - it reached the end with neither: ok.
func (p *genericParser) describeParse(res *Result, tree *ts.Tree, stop stopInfo, src []byte) {
	if stop.early {
		res.Status = StatusPartial
		res.ParsedBytes = stop.parsedBytes
		res.Reason = model.ParseReasonBudgetExceeded
		if !stop.isBudget() {
			res.Reason = model.ParseReasonStoppedEarly
		}
		line := 1 + bytes.Count(src[:stop.parsedBytes], []byte{'\n'})
		res.Err = errors.New(model.FormatParseError(res.Reason, fmt.Sprintf(
			"parser stopped at byte %d of %d (line %d) on %s; definitions after that point are missing",
			stop.parsedBytes, len(src), line, stop.describe(p.cfg.budget(p.entry.Name, len(src))))))
		if stop.reason == ts.ParseStopTimeout {
			res.ClockLimit = p.cfg.budget(p.entry.Name, len(src))
		}
		return
	}

	root := tree.RootNode()
	if root == nil || !root.HasError() {
		return
	}
	errNodes, missing, firstLine := countSyntaxErrors(root)
	if errNodes == 0 && missing == 0 {
		// HasError without a node to show for it. Reported as it is and not
		// rounded down to "clean": the parser said the tree has an error. The
		// innermost node that carries the flag is where.
		firstLine = int(innermostError(root).StartPoint().Row) + 1
	}
	res.Status = StatusPartial
	res.Reason = model.ParseReasonSyntaxErrors
	res.ErrorNodes, res.MissingTokens, res.FirstErrorLine = errNodes, missing, firstLine
	res.Err = errors.New(model.FormatParseError(res.Reason, syntaxErrorDetail(errNodes, missing, firstLine, "")+res.maskNote()))
}

// syntaxErrorDetail says what the parser could not read: how many error nodes
// and missing tokens and where the first is. A tree can be flagged with
// neither, and "0 error nodes and 0 missing tokens" would read as no error.
func syntaxErrorDetail(errNodes, missing, line int, where string) string {
	if errNodes == 0 && missing == 0 {
		return fmt.Sprintf("the parser recovered from an error%s near line %d that it left no error node for; definitions there may be missing", where, line)
	}
	return fmt.Sprintf("%s and %s%s, first at line %d; definitions inside the regions the parser could not read may be missing",
		plural(errNodes, "error node"), plural(missing, "missing token"), where, line)
}

// innermostError is the deepest node under root that the parser flagged.
func innermostError(root *ts.Node) *ts.Node {
	n := root
	for {
		var next *ts.Node
		for _, c := range n.Children() {
			if c != nil && c.HasError() {
				next = c
				break
			}
		}
		if next == nil {
			return n
		}
		n = next
	}
}

// isBudget reports whether the stop was one of the limits that bound a parse,
// as opposed to the parser giving up for a reason of its own.
func (s stopInfo) isBudget() bool {
	switch s.reason {
	case ts.ParseStopIterationLimit, ts.ParseStopNodeLimit, ts.ParseStopStackDepthLimit,
		ts.ParseStopMemoryBudget, ts.ParseStopTimeout:
		return true
	}
	return false
}

// describe names the limit that stopped the parse, in words a person can act
// on, and says so when the limit is one that depends on the machine.
func (s stopInfo) describe(ceiling time.Duration) string {
	switch s.reason {
	case ts.ParseStopIterationLimit:
		return fmt.Sprintf("its iteration limit (%d of %d)", s.iterations, s.iterLimit)
	case ts.ParseStopNodeLimit:
		return fmt.Sprintf("its node limit (%d of %d)", s.nodes, s.nodeLimit)
	case ts.ParseStopStackDepthLimit:
		return "its stack depth limit"
	case ts.ParseStopMemoryBudget:
		if s.memSource == "hard_ceiling" || strings.HasPrefix(s.memSource, "runtime") {
			return "the process memory ceiling (a safety net that depends on what else the process held; " + model.ParseNoteRunDependent + ")"
		}
		return "its memory budget"
	case ts.ParseStopTimeout:
		return fmt.Sprintf("the %s wall-clock ceiling for a file of this size (a safety net that depends on machine speed; %s)", ceiling, model.ParseNoteRunDependent)
	default:
		return fmt.Sprintf("parser stop reason %q", s.reason)
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// countSyntaxErrors counts the ERROR and MISSING nodes under root and finds the
// line of the earliest.
//
// Only subtrees the parser flagged are entered, so a clean tree costs one
// check and a tree with one error costs a walk down to it. An explicit stack,
// not recursion: a file of fifty thousand unbalanced braces produces a tree
// that deep.
func countSyntaxErrors(root *ts.Node) (errNodes, missing, firstLine int) {
	stack := []*ts.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		switch {
		case n.IsMissing():
			missing++
		case n.IsError():
			errNodes++
		}
		if n.IsMissing() || n.IsError() {
			if line := int(n.StartPoint().Row) + 1; firstLine == 0 || line < firstLine {
				firstLine = line
			}
		}
		if n.IsMissing() || !n.HasError() {
			continue
		}
		kids := n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			if c := kids[i]; c != nil && (c.HasError() || c.IsError() || c.IsMissing()) {
				stack = append(stack, c)
			}
		}
	}
	return errNodes, missing, firstLine
}

// extractImports runs the language's import query against an already-parsed
// tree. Returns nil when the language has no query or the tree is unusable —
// missing imports weaken resolution confidence but must never fail a file.
// callSite keys a method call by the line it is on and the method's name.
//
// NOT by column. The tags query reports every reference in `b.build()` at the
// start of the expression — both `b` and `build` come back at the same column —
// while a receiver query captures the method identifier at its own column. The
// two never agree, so position matching silently found nothing.
//
// Line plus name is what both agree on. Two calls to the SAME method on ONE
// line with different counts would be ambiguous, so those are dropped rather
// than guessed: see extractCounts.
//
// Receivers are not matched this way any more. shape.go reads them from the
// tag's own two ranges, which identify the call exactly.
type callSite struct {
	line int
	name string
}

// extractCounts maps a call site or declaration to the size of its argument or
// parameter list.
//
// One function for both halves of A4, because they are the same operation over
// different captures: find the identifier the tags query already reported, find
// the list node beside it, count the list. listCapture names which capture
// holds the list — "args" or "params".
//
// Keyed by callSite for the reason extractReceivers is: a name repeats many
// times in a file and only the position identifies which occurrence this is,
// and the two queries agree on the LINE but never on the column.
//
// A conflict — the same name on the same line with two different counts, as in
// `f(1) + f(2, 3)` — yields NO count rather than a guess. That is the same
// choice extractReceivers makes about two receivers on one line, and it matters
// more here: a wrong arity is evidence pointing at the wrong candidate, while a
// missing one leaves the resolver exactly where it was.
//
// visit, where not nil, is called with the name and list nodes of each match.
func (p *genericParser) extractCounts(
	q *ts.Query,
	listCapture string,
	tree *ts.Tree,
	src []byte,
	visit func(name, list *ts.Node),
) map[callSite]model.Arity {
	if q == nil || tree == nil || !p.hasArity {
		return nil
	}
	out := make(map[callSite]model.Arity, 64)
	conflict := make(map[callSite]bool, 8)
	defer func() {
		// Query execution over a malformed tree is an untrusted-input path;
		// contain it exactly as tagging, imports and receivers do.
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
		}
	}()

	if !hasChildren(tree) {
		return out
	}
	for _, m := range q.Execute(tree) {
		var name string
		var line int
		var list, nameNode *ts.Node
		for _, c := range m.Captures {
			switch c.Name {
			case "name":
				name, nameNode = c.Text(src), c.Node
				if n := c.Node; n != nil {
					line = int(n.StartPoint().Row) + 1
				}
			case listCapture:
				list = c.Node
			}
		}
		if name == "" || line == 0 || list == nil {
			continue
		}
		if visit != nil {
			visit(nameNode, list)
		}
		if p.entry.Name == "objc" {
			if list.Type(p.lang) == "message_expression" {
				// A message's reference is recorded where the send begins, at its
				// bracket, and a long send puts its selector on the next line.
				line = int(list.StartPoint().Row) + 1
			}
			// The tag is named by the whole selector (objcSelectorNames).
			if sel, ok := objcSelector(list, p.lang, src); ok {
				name = sel
			}
		}
		n := p.arity.count(list, p.lang, src)
		if listCapture == "params" {
			n = p.arity.countParams(list, p.lang, src)
		}
		k := callSite{line: line, name: name}
		if prev, seen := out[k]; seen && prev != n {
			conflict[k] = true
			continue
		}
		out[k] = n
	}
	for k := range conflict {
		delete(out, k)
	}
	return out
}

// count turns a parameter or argument list node into an arity.
//
// Returns model.ArityUnknown for anything it does not fully understand, which
// is the disposition the whole feature rests on. The alternatives are both
// worse: counting a node type nobody classified would report a number derived
// from a shape that was never checked, and refusing the language outright would
// discard the arities it does get right.
//
// Extra nodes — comments, and anything else the grammar attaches out of band —
// are skipped rather than counted. A comment between two arguments is not a
// third argument.
func (d arityDialect) count(list *ts.Node, lang *ts.Language, src []byte) model.Arity {
	if list == nil {
		return model.ArityUnknown
	}
	if d.custom != nil {
		n, ok := d.custom(list, lang, src)
		if !ok {
			return model.ArityUnknown
		}
		return model.KnownArity(n)
	}
	total, ok := d.countItems(list, lang, src, 0)
	if !ok {
		return model.ArityUnknown
	}
	return model.KnownArity(total)
}

// countItems sums the items of a list. ok is false when the list holds
// anything the dialect cannot count exactly: that makes the whole count
// unknown, never a guess.
func (d arityDialect) countItems(list *ts.Node, lang *ts.Language, src []byte, depth int) (total int, ok bool) {
	min, max, unbounded, ok := d.countRange(list, lang, src, depth, false)
	if !ok || unbounded || min != max {
		return 0, false
	}
	return min, true
}

// countParams turns a parameter list into an arity: an exact count, or, where
// the dialect knows its defaults and variable tails (the range fields of
// arityDialect), the range of argument counts a call may pass.
func (d arityDialect) countParams(list *ts.Node, lang *ts.Language, src []byte) model.Arity {
	if list == nil {
		return model.ArityUnknown
	}
	if d.customParams != nil {
		min, max, ok := d.customParams(list, lang, src)
		if !ok {
			return model.ArityUnknown
		}
		return model.RangeArity(min, max)
	}
	if d.custom != nil {
		return d.count(list, lang, src)
	}
	min, max, unbounded, ok := d.countRange(list, lang, src, 0, true)
	if !ok {
		return model.ArityUnknown
	}
	if unbounded {
		return model.RangeArity(min, model.ArityUnbounded)
	}
	return model.RangeArity(min, max)
}

// countRange counts a list as the fewest and most arguments it takes. Outside
// a parameter list (params false), or for a dialect with no range fields,
// anything optional or variable makes it unknown, as countItems always did.
func (d arityDialect) countRange(list *ts.Node, lang *ts.Language, src []byte, depth int, params bool) (min, max int, unbounded, ok bool) {
	if depth > 3 {
		return 0, 0, false, false
	}
	if d.voidList != nil && d.voidList(list, lang, src) {
		return 0, 0, false, true
	}
	// lastRequired is set while the item counted last is a required parameter
	// a default-value sibling may still make optional.
	lastRequired := false
	skipName := false
	for _, c := range list.Children() {
		if c == nil || c.IsExtra() {
			continue
		}
		typ := c.Type(lang)
		if !c.IsNamed() {
			// An anonymous token can still make the list open-ended: C's `...`.
			if d.variadic[typ] {
				if !params || !d.paramsAsRange {
					return 0, 0, false, false
				}
				unbounded = true
			}
			continue
		}
		if skipName {
			// The parameter a tail marker stands before: counted by the
			// marker, as "and any number more".
			skipName = false
			continue
		}
		closed := d.items != nil && (len(d.closedIn) == 0 || d.closedIn[list.Type(lang)])
		wasRequired := lastRequired
		lastRequired = false
		switch {
		case params && d.paramsAsRange && d.tail != nil && d.tail(c, lang, src):
			unbounded, skipName = true, true
		case params && d.optional != nil && d.optional(c, lang, src):
			max++
		case params && d.optionalTypes[typ]:
			max++
		case d.opaque != nil && d.opaque(c, lang, src):
			return 0, 0, false, false
		case d.skip[typ]:
			lastRequired = wasRequired
			continue
		case d.flatten[typ]:
			n, ok := d.countItems(c, lang, src, depth+1)
			if !ok {
				return 0, 0, false, false
			}
			min += n
			max += n
		case d.isVariadic(c, lang):
			// Open-ended on one side: a call's spread cannot be counted, and a
			// parameter list's variable tail is "this many or more" only where
			// the dialect says so.
			if !params || !d.paramsAsRange {
				return 0, 0, false, false
			}
			unbounded = true
		case d.group[typ]:
			n := namedFieldCount(c, lang)
			min += n
			max += n
		case closed && !d.items[typ]:
			if params && d.defaultSibling && wasRequired {
				// `b: Int = 1`: the value after a parameter is its default.
				min--
				continue
			}
			// A closed dialect: a node it never classified (a default value
			// written beside its parameter, a `params` array the grammar
			// leaves bare) makes the list unknown.
			return 0, 0, false, false
		default:
			min++
			max++
			lastRequired = true
		}
	}
	return min, max, unbounded, true
}

// isVariadic reports whether node or any of its immediate named children is a
// variadic parameter or argument (such as Go's variadic_parameter_declaration,
// Java's spread_parameter, or TypeScript's rest_pattern wrapped in required_parameter).
func (d arityDialect) isVariadic(n *ts.Node, lang *ts.Language) bool {
	if n == nil {
		return false
	}
	if d.variadic[n.Type(lang)] {
		return true
	}
	for _, c := range n.Children() {
		if c != nil && c.IsNamed() && d.variadic[c.Type(lang)] {
			return true
		}
	}
	return false
}

// namedFieldCount counts how many parameters one group node declares.
//
// Go writes `a, b int` as ONE parameter_declaration carrying two children with
// the `name:` field, so counting nodes reports 1 for an arity of 2. A group
// that names NOTHING still declares one parameter — `func h(int, string)` is
// two parameter_declarations, each with a type and no name — so the floor is
// one rather than zero.
func namedFieldCount(group *ts.Node, lang *ts.Language) int {
	n := 0
	for i := 0; i < group.ChildCount(); i++ {
		c := group.Child(i)
		if c == nil || !c.IsNamed() || c.IsExtra() {
			continue
		}
		if group.FieldNameForChild(i, lang) == "name" {
			n++
		}
	}
	if n == 0 {
		return 1
	}
	return n
}

func (p *genericParser) extractImports(tree *ts.Tree, src []byte) []Import {
	if p.importQuery == nil || tree == nil {
		return nil
	}

	var out []Import
	defer func() {
		// Query execution over a malformed tree is another untrusted-input
		// path; contain it the same way as tagging.
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
		}
	}()

	if !hasChildren(tree) {
		return nil
	}
	var pattern []int // the pattern of each row of out, for the sort below
	for _, m := range p.importQuery.Execute(tree) {
		var imp Import
		for _, c := range m.Captures {
			text := unquote(c.Text(src))
			switch c.Name {
			case "path":
				imp.Path = text
				if n := c.Node; n != nil {
					imp.Range = model.Range{
						Start: model.Position{Line: int(n.StartPoint().Row) + 1, Col: int(n.StartPoint().Column)},
						End:   model.Position{Line: int(n.EndPoint().Row) + 1, Col: int(n.EndPoint().Column)},
					}
					imp.Scopes = importScope(p.entry.Name, p.lang, n)
				}
			case "alias":
				imp.Alias = text
			case "directive":
				imp.Directive = text
			case "clause":
				imp.Clause = c.Text(src)
			}
		}
		if imp.Path != "" {
			out = append(out, imp)
			pattern = append(pattern, m.PatternIndex)
		}
	}

	// By path, and the rows of one path in the order of the patterns that
	// made them: gotreesitter v0.59 returns the matches of one node in another
	// order than v0.58 did, and which row of a path comes first decides what
	// the deduplication below keeps (Dart's `import 'c.dart' as c show k`).
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		i, j := idx[a], idx[b]
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return pattern[i] < pattern[j]
	})
	sorted := make([]Import, len(out))
	for k, i := range idx {
		sorted[k] = out[i]
	}
	out = sorted
	if keepsEveryDirective[p.entry.Name] {
		return dedupeDirectives(out)
	}
	return dedupeImports(out)
}

// mergeMemberImports appends the members a file imported by name to the
// modules it imported, dropping exact repeats.
//
// The two lists do not compete: `from shop.models import Account` yields the
// module row the import query already produced AND a member row, and both are
// kept. The module row is what the import tier measures a candidate's file
// against; the member row is what says WHICH name that module was imported for.
func mergeMemberImports(imports, members []Import) []Import {
	if len(members) == 0 {
		return imports
	}
	type key struct{ path, alias string }
	seen := make(map[key]int, len(imports)+len(members))
	for i, imp := range imports {
		seen[key{imp.Path, imp.Alias}] = i
	}
	for _, m := range members {
		k := key{m.Path, m.Alias}
		if at, dup := seen[k]; dup {
			imports[at].Scopes = joinScopes(imports[at].Scopes, m.Scopes)
			continue
		}
		seen[k] = len(imports)
		imports = append(imports, m)
	}
	sort.SliceStable(imports, func(i, j int) bool {
		if imports[i].Path != imports[j].Path {
			return imports[i].Path < imports[j].Path
		}
		return imports[i].Alias < imports[j].Alias
	})
	return imports
}

// unquote strips the quoting that string-literal captures carry, so
// `"github.com/pay/repo"` becomes github.com/pay/repo.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') ||
			(s[0] == '\'' && s[len(s)-1] == '\'') ||
			(s[0] == '`' && s[len(s)-1] == '`') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// dedupeImports collapses duplicates produced by overlapping patterns (e.g. the
// Go aliased and unaliased import_spec rules both matching one line), keeping
// whichever entry carries an alias.
//
// Rows of one path that hold in different parts of the file are different
// statements, not one matched twice: each is kept under its own alias, and
// two under one alias are one row that holds in both places.
func dedupeImports(in []Import) []Import {
	if len(in) < 2 {
		return in
	}
	out := in[:0]
	first := 0 // where the rows of the current path begin in out
	for i, imp := range in {
		if i == 0 || imp.Path != out[len(out)-1].Path {
			first = len(out)
			out = append(out, imp)
			continue
		}
		merged := false
		for j := first; j < len(out) && !merged; j++ {
			switch have := &out[j]; {
			case sameScopes(have.Scopes, imp.Scopes):
				if have.Alias == "" && imp.Alias != "" {
					*have = imp
				}
				merged = true
			case have.Alias == imp.Alias:
				have.Scopes = joinScopes(have.Scopes, imp.Scopes)
				merged = true
			}
		}
		if !merged {
			out = append(out, imp)
		}
	}
	return out
}

func (p *genericParser) toSymbol(tag ts.Tag) model.Symbol {
	return model.Symbol{
		Kind:  kindFromTag(tag.Kind),
		Name:  tag.Name,
		Range: toRange(tag.Range),
		// Tier-1 extraction is syntactic: the symbol genuinely exists at this
		// location, but its fully-qualified identity is not yet known, so it
		// is not exact. The resolve layer upgrades this.
		Confidence: model.ConfidenceHigh,
		Source:     model.SourceSourceCode,
		Exported:   isExported(tag.Name),
	}
}

// kindSpecificity ranks entity kinds so deduplication keeps the most
// informative one when a declaration is tagged more than once.
//
// KindFunction is the fallback that kindFromTag returns for anything it does
// not recognise, so it must rank LOWEST: a symbol tagged both "function" and
// something specific was really the specific thing, with "function" arriving
// from a generic pattern that also matched.
//
// KindInterface and KindTypeAlias outrank KindClass for the same reason one
// rung up. A general "this is a type" pattern matches interfaces and aliases as
// well as structs — Go's (type_spec ...) does exactly that — so a declaration
// arrives tagged both ways and the more specific claim has to win. Ranking them
// equal would leave the outcome to tag emission order, which is to say to
// chance, and an interface labelled `class` half the time is worse than one
// labelled wrongly all the time: it is not reproducible.
func kindSpecificity(k model.EntityKind) int {
	switch k {
	case model.KindInterface, model.KindTypeAlias:
		return 5
	case model.KindMethod, model.KindClass:
		return 4
	case model.KindConstant, model.KindField:
		return 3
	case model.KindVariable, model.KindPackage, model.KindHeading:
		return 2
	case model.KindFunction:
		return 1 // the catch-all; never let it displace a specific kind
	default:
		return 0
	}
}

// kindFromTag maps a tree-sitter tag kind to a domain entity kind.
//
// THE MAPPING IS DICTATED BY THE COMPILER-BACKED PATH, not chosen here. SCIP
// ingestion (internal/resolve/scip/kinds.go) maps Struct, Enum, Union and Type
// to KindClass, and reserves KindTypeAlias for TypeAlias and AssociatedType.
// This path must agree, because a heuristic edge is UPGRADED IN PLACE to an
// exact one when a SCIP index arrives: if the two disagreed on kind, the
// upgrade would silently change what a symbol is, and the SCIP cross-check that
// measures heuristic precision would report differences that are really just
// two vocabularies.
//
// "type" therefore means class, not alias. Alias would make
// every Go struct and interface a type_alias — no Go symbol would be a class,
// so the context engine's containerKinds gate (class/interface) would match nothing
// in Go and no method would be attributed to the type that owns it.
func kindFromTag(tagKind string) model.EntityKind {
	k := strings.TrimSuffix(strings.TrimPrefix(tagKind, "definition."), cDeclTagSuffix)
	switch k {
	case "class", "struct", "type", "typedef", "enum", "union":
		return model.KindClass
	case "interface", "trait", "protocol":
		return model.KindInterface
	case "method", "constructor":
		return model.KindMethod
	case "function", "function.macro":
		return model.KindFunction
	case "field", "property", "member":
		return model.KindField
	case "constant", "const":
		return model.KindConstant
	case "variable", "var":
		return model.KindVariable
	case "type_alias", "alias":
		// A genuine alias — Go's `type X = Y`, TypeScript's
		// `type X = ...` — which introduces no new type. Distinct from the
		// cases above, and the distinction is the whole point: a query that
		// cannot tell `type X = Y` from `type X struct{}` states something
		// false about the code either way round.
		return model.KindTypeAlias
	case "module", "package", "namespace":
		return model.KindPackage
	case "heading":
		return model.KindHeading
	default:
		// Unknown kinds become functions rather than being dropped: a symbol
		// with an imprecise kind is far more useful to an agent than a
		// missing one.
		return model.KindFunction
	}
}

// isSupertypeRef reports whether a reference kind names a supertype relation
// rather than a use of a name in an expression.
//
// The substrings are the SAME ones internal/resolve/infer.edgeKindFor tests to
// choose an edge kind, deliberately: this predicate and that mapping have to
// agree about which references are inheritance, and stating the test twice in
// two vocabularies is how they would drift apart. See inheritanceQueries.
func isSupertypeRef(refKind string) bool {
	return strings.Contains(refKind, "extend") ||
		strings.Contains(refKind, "inherit") ||
		strings.Contains(refKind, "implementation")
}

// isExported approximates visibility without language-specific rules.
//
// A leading uppercase letter means exported in Go and is conventional for
// public types in Java, C# and TypeScript; a leading underscore means private
// by convention in Python and JavaScript. The resolve layer replaces this with
// real visibility for languages that have a Tier-2 resolver, which is why the
// symbol's Confidence stays below exact.
func isExported(name string) bool {
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, "_") {
		return false
	}
	r := []rune(name)[0]
	return r >= 'A' && r <= 'Z'
}

// isAnonymousName reports whether a captured name declares nothing findable.
//
// Go's blank identifier is the case that shows up: `var _ = x`, `_, err := f()`
// and `func (_ T) M()` are all definitions to a tags query, and a real service
// contributed 46 symbols named `_` to its index. Nobody searches for `_`, no
// reference can bind to it — the language guarantees that — and `graphlume
// symbol _` answering with 46 results is noise in a table whose value is that
// every row means something.
//
// Deliberately narrow: only the blank identifier itself. A short name like `i`
// or `db` is a real declaration that a reader may well look up.
func isAnonymousName(name string) bool {
	return name == "_"
}

func toRange(r ts.Range) model.Range {
	return model.Range{
		Start: model.Position{Line: int(r.StartPoint.Row) + 1, Col: int(r.StartPoint.Column)},
		End:   model.Position{Line: int(r.EndPoint.Row) + 1, Col: int(r.EndPoint.Column)},
	}
}

// directiveRange ends a preprocessor definition's range on its own last line.
// The grammar puts a directive's closing newline inside its node, so a
// `#define` ended at column 0 of the next line and covered that line: a
// directive or a call there was attributed to the macro. Any other range is
// returned as it is.
func directiveRange(r model.Range, node ts.Range, src []byte) model.Range {
	start, end := int(node.StartByte), int(node.EndByte)
	if start >= end || end > len(src) || src[start] != '#' || src[end-1] != '\n' ||
		r.End.Col != 0 || r.End.Line <= r.Start.Line {
		return r
	}
	text := bytes.TrimSuffix(src[start:end-1], []byte("\r"))
	r.End.Line--
	r.End.Col = len(text) - (bytes.LastIndexByte(text, '\n') + 1)
	if r.End.Line == r.Start.Line {
		r.End.Col += r.Start.Col
	}
	return r
}

// dedupeSymbols removes duplicates produced by overlapping inferred and
// supplemental patterns. Sorting first keeps output deterministic, which the
// registry digest depends on.
func dedupeSymbols(in []model.Symbol) []model.Symbol {
	if len(in) < 2 {
		return in
	}
	sort.SliceStable(in, func(i, j int) bool {
		a, b := in[i], in[j]
		if a.Range.Start.Line != b.Range.Start.Line {
			return a.Range.Start.Line < b.Range.Start.Line
		}
		if a.Range.Start.Col != b.Range.Start.Col {
			return a.Range.Start.Col < b.Range.Start.Col
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		// Specificity, not alphabetical order. Overlapping inferred and
		// supplemental patterns can tag one declaration twice — a Java
		// constructor arrives as both "function" and "method" — and sorting by
		// name would keep "function" purely because f < m. The differential
		// test against the C runtime caught exactly that, so ranking is
		// explicit here.
		return kindSpecificity(a.Kind) > kindSpecificity(b.Kind)
	})

	out := in[:0]
	var prev model.Symbol
	for i, s := range in {
		if i > 0 && s.Name == prev.Name &&
			s.Range.Start.Line == prev.Range.Start.Line &&
			s.Range.Start.Col == prev.Range.Start.Col {
			continue
		}
		out = append(out, s)
		prev = s
	}
	return out
}
