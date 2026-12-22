//go:build cgo_parser

package parse

// The escape hatch: symbol extraction on the official C tree-sitter runtime.
//
// Built only with `-tags cgo_parser`, and requires a C toolchain. Everything in
// this file is absent from the default build, which is why the zero-CGO promise
// survives its existence. If you have arrived here because gotreesitter has let
// you down, read BACKENDS.md first — it says what this backend does and does
// not cover.
//
// GRAMMAR SCOPE
//
// Four languages: go, java, python, typescript. Not 206. Each additional
// grammar is a separate C dependency that must be compiled on every build, and
// the point of this backend is to be a credible fallback for the languages the
// differential test can actually hold it to, not to duplicate the pure-Go
// grammar set.
//
// LICENSING: github.com/tree-sitter/go-tree-sitter and the four grammar
// packages are MIT, published by the tree-sitter organisation itself. The tags
// queries below are derived from each grammar's queries/tags.scm in those same
// MIT repositories.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/pkg/model"

	cts "github.com/tree-sitter/go-tree-sitter"
	tsgo "github.com/tree-sitter/tree-sitter-go/bindings/go"
	tsjava "github.com/tree-sitter/tree-sitter-java/bindings/go"
	tspython "github.com/tree-sitter/tree-sitter-python/bindings/go"
	tstypescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// ActiveBackendName is the runtime this binary parses with.
const ActiveBackendName = "cgo"

// ActiveBackend returns the backend this binary was built with.
//
// Under `-tags cgo_parser` that is the C runtime. It falls back to the pure-Go
// backend only if the C runtime cannot be initialised at all, because a build
// that asked for CGO and silently got something else would be worse than a
// clear failure — and a build that asked for CGO and got nothing would be
// worse still.
func ActiveBackend() Backend {
	b, err := CGOBackend()
	if err != nil {
		return PureGoBackend()
	}
	return b
}

// CGOBackend returns the official C tree-sitter runtime.
func CGOBackend() (Backend, error) { return newCGOBackend() }

// cgoFallback is the C runtime, built once, that withBackendFallback hands a
// file the pure-Go runtime failed on or ran out of budget for. Nil when the C
// runtime cannot be initialised.
var cgoFallback = sync.OnceValue(func() Backend {
	b, err := CGOBackend()
	if err != nil {
		return nil
	}
	return b
})

// fallbackBackend is the runtime a failed or over-budget pure-Go parse is
// handed to. A variable so tests can inject one.
var fallbackBackend = func() Backend { return cgoFallback() }

// cgoLanguage pairs a compiled-in grammar with the queries GraphLume runs
// against it. refs and imports may be nil when the C grammar rejected that
// query: the language still yields symbols, and Facts reports no references or
// no imports for it (the differential test's recall gates then fail loudly).
type cgoLanguage struct {
	name    string
	lang    *cts.Language
	query   *cts.Query
	refs    *cts.Query
	imports *cts.Query
}

type cgoBackend struct {
	langs map[string]*cgoLanguage

	// Query cursors are cheap but not concurrency-safe, and neither is a
	// Parser. Both are pooled per-goroutine rather than locked, because
	// indexing runs one parse per worker and a global lock would serialise the
	// whole pipeline behind the C runtime.
	pool sync.Pool
}

// cgoTagsQueries are the tags queries run against the official grammars.
//
// Each is derived from the grammar repository's own queries/tags.scm, with two
// deliberate departures. Both are documented here because they are exactly the
// kind of silent difference that would make a differential score meaningless.
//
//  1. The `(comment)* @doc ... (#strip! ...) (#set-adjacent! ...)` wrappers are
//     removed. GraphLume does not extract docstrings, and those predicates are
//     tags-CLI conventions that the query engine has no reason to honour.
//     Keeping them would change nothing about the symbols and risk a query
//     compile error.
//
//  2. Where upstream tags.scm is thinner than GraphLume's shipped coverage, the
//     missing categories are added against the official grammar's node names —
//     Java enums, records, constructors and fields; TypeScript classes and
//     methods that upstream leaves to the inherited JavaScript query; Python
//     decorated functions. This is the same coverage INTENT as
//     queries.go/supplements, expressed in a different grammar's vocabulary.
//
// Point 2 is a limitation of the differential test as much as a feature of this
// backend: matching the intent is what makes the comparison measure the two
// RUNTIMES rather than two unrelated query authors. It does not prove that
// gotreesitter's query INFERENCE agrees with upstream tags.scm — it does not,
// and BACKENDS.md says so.
var cgoTagsQueries = map[string]string{
	// Upstream Go tags.scm captures var/const specs as a bare @name with no
	// @definition capture, which yields a symbol with no kind. A kindless
	// symbol is not usable, so the kinds GraphLume's own Go supplement assigns
	// are applied here. They are anchored at source_file as queries.go's are:
	// a const or var inside a function is a local, and unanchored this backend
	// indexed every one of them as a package-level definition.
	// The four type patterns must match queries.go exactly. They are what
	// distinguish a struct from an interface from a named type from a real
	// alias; collapsing them to one (type_spec ...) rule made every Go type an
	// alias on both backends at once, which is precisely the kind of shared
	// blind spot the differential test cannot see.
	"go": `
(function_declaration name: (identifier) @name) @definition.function
(method_declaration name: (field_identifier) @name) @definition.method
(type_spec name: (type_identifier) @name type: (struct_type)) @definition.class
(type_spec name: (type_identifier) @name type: (interface_type)) @definition.interface
(type_spec name: (type_identifier) @name) @definition.type
(type_alias name: (type_identifier) @name) @definition.type_alias
(struct_type (field_declaration_list (field_declaration name: (field_identifier) @name) @definition.field))
(source_file (const_declaration (const_spec name: (identifier) @name) @definition.constant))
(source_file (var_declaration (var_spec name: (identifier) @name) @definition.variable))
(source_file (var_declaration (var_spec_list (var_spec name: (identifier) @name) @definition.variable)))
(interface_type (method_elem name: (field_identifier) @name) @definition.method)
`,

	// Upstream Java tags.scm covers only classes, methods and interfaces.
	// Enums, records, constructors and fields are how most Java structure is
	// actually expressed, and GraphLume's pure-Go supplement captures them.
	"java": `
(class_declaration name: (identifier) @name) @definition.class
(interface_declaration name: (identifier) @name) @definition.interface
(enum_declaration name: (identifier) @name) @definition.enum
(enum_constant name: (identifier) @name) @definition.constant
(record_declaration name: (identifier) @name) @definition.class
(annotation_type_declaration name: (identifier) @name) @definition.interface
(method_declaration name: (identifier) @name) @definition.method
(constructor_declaration name: (identifier) @name) @definition.method
(field_declaration declarator: (variable_declarator name: (identifier) @name)) @definition.field
`,

	// The module-scope assignment pattern from upstream tags.scm is kept even
	// though gotreesitter's inference has no equivalent. Dropping it to
	// flatter the score would hide a real coverage difference; the differential
	// report lists it instead.
	//
	// There is no decorated_definition rule, for the reason queries.go gives:
	// the function_definition rule already matches the def inside it, so a
	// second rule made two symbols of every decorated function, one at the
	// decorator and one at the `def`.
	//
	// A def of a class body is a method, as memberkind.go makes it on the
	// pure-Go side.
	"python": `
(class_definition name: (identifier) @name) @definition.class
(function_definition name: (identifier) @name) @definition.function
(class_definition body: (block (function_definition name: (identifier) @name) @definition.method))
(class_definition body: (block (decorated_definition definition: (function_definition name: (identifier) @name) @definition.method)))
(module (expression_statement (assignment left: (identifier) @name) @definition.constant))
`,

	// tree-sitter-typescript's tags.scm holds only the TypeScript-specific
	// patterns; the tags CLI composes it with tree-sitter-javascript's, which
	// is where class_declaration, function_declaration and method_definition
	// live. That composition is not available through the Go bindings, so the
	// inherited patterns are written out here against the TypeScript grammar.
	//
	// The lexical_declaration and variable_declaration rules are queries.go's:
	// `const Button = () => {}` and `var helper = function () {}` are the
	// dominant component and helper forms, and without them this backend saw
	// none of them. The value alternation keeps every other const out. The enum
	// member rules are symbol_kinds.go's.
	"typescript": `
(class_declaration name: (type_identifier) @name) @definition.class
(abstract_class_declaration name: (type_identifier) @name) @definition.class
(interface_declaration name: (type_identifier) @name) @definition.interface
(type_alias_declaration name: (type_identifier) @name) @definition.type_alias
(enum_declaration name: (identifier) @name) @definition.enum
(enum_body (property_identifier) @name @definition.constant)
(enum_assignment name: (property_identifier) @name) @definition.constant
(function_declaration name: (identifier) @name) @definition.function
(function_signature name: (identifier) @name) @definition.function
(generator_function_declaration name: (identifier) @name) @definition.function
(method_definition name: (property_identifier) @name) @definition.method
(method_signature name: (property_identifier) @name) @definition.method
(abstract_method_signature name: (property_identifier) @name) @definition.method
(public_field_definition name: (property_identifier) @name) @definition.field
(internal_module name: [(identifier) (nested_identifier)] @name) @definition.module
(program (export_statement (lexical_declaration kind: "const" (variable_declarator name: (identifier) @name value: [(string) (number) (true) (false) (null) (template_string)])) @definition.constant))
(program (lexical_declaration kind: "const" (variable_declarator name: (identifier) @name value: [(string) (number) (true) (false) (null) (template_string)])) @definition.constant)
(lexical_declaration
  (variable_declarator
    name: (identifier) @name
    value: [(arrow_function) (function_expression)])) @definition.function
(variable_declaration
  (variable_declarator
    name: (identifier) @name
    value: [(arrow_function) (function_expression)])) @definition.function
`,
}

// cgoReferenceQueries are the call-reference queries run against the official
// grammars, derived from the reference patterns of each grammar's upstream
// queries/tags.scm.
//
// Only the CALLED name is captured (the field_identifier, property_identifier or
// method identifier), never the object it is called on. That is how the pure-Go
// path's rule that a receiver is not a call (`reader` in `reader.peek()`) is
// matched here without a tree walk: the receiver is simply never captured.
//
// The Go composite literals are queries.go's, and the decorators written
// without a call are lang_decorator_refs.go's.
var cgoReferenceQueries = map[string]string{
	"go": `
(call_expression function: (identifier) @name) @reference.call
(call_expression function: (parenthesized_expression (identifier) @name)) @reference.call
(call_expression function: (selector_expression field: (field_identifier) @name)) @reference.call
(call_expression function: (parenthesized_expression (selector_expression field: (field_identifier) @name))) @reference.call
(composite_literal type: (type_identifier) @name @reference.call.new)
(composite_literal type: (qualified_type name: (type_identifier) @name) @reference.call.new)
(composite_literal type: (generic_type type: (type_identifier) @name) @reference.call.new)
(composite_literal type: (generic_type type: (qualified_type name: (type_identifier) @name)) @reference.call.new)
`,
	"java": `
(method_invocation name: (identifier) @name) @reference.call
(object_creation_expression type: (type_identifier) @name) @reference.call
`,
	"python": `
(call function: (identifier) @name) @reference.call
(call function: (attribute attribute: (identifier) @name)) @reference.call
(decorator (identifier) @name @reference.call)
(decorator (attribute attribute: (identifier) @name) @reference.call)
`,
	"typescript": `
(call_expression function: (identifier) @name) @reference.call
(call_expression function: (member_expression property: (property_identifier) @name)) @reference.call
(new_expression constructor: (identifier) @name) @reference.call
(decorator (identifier) @name @reference.call)
(decorator (member_expression property: (property_identifier) @name) @reference.call)
`,
}

// cgoGrammars maps a GraphLume language name to the compiled-in grammar.
//
// The names are GraphLume's (matching gotreesitter's registry), not the C
// packages', so that a caller never has to know which backend it is talking to.
func cgoGrammars() map[string]func() *cts.Language {
	return map[string]func() *cts.Language{
		"go":         func() *cts.Language { return cts.NewLanguage(tsgo.Language()) },
		"java":       func() *cts.Language { return cts.NewLanguage(tsjava.Language()) },
		"python":     func() *cts.Language { return cts.NewLanguage(tspython.Language()) },
		"typescript": func() *cts.Language { return cts.NewLanguage(tstypescript.LanguageTypescript()) },
	}
}

func newCGOBackend() (Backend, error) {
	b := &cgoBackend{langs: make(map[string]*cgoLanguage)}
	b.pool = sync.Pool{New: func() any { return cts.NewParser() }}

	var failures []string
	for name, load := range cgoGrammars() {
		lang := load()
		if lang == nil {
			failures = append(failures, name+": grammar returned nil")
			continue
		}

		// SetLanguage is the ABI check. A grammar generated for an older
		// tree-sitter ABI than this runtime supports fails here rather than
		// producing a silently empty tree, so a mismatched grammar version
		// degrades that language instead of the whole backend.
		probe := cts.NewParser()
		err := probe.SetLanguage(lang)
		probe.Close()
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", name, err))
			continue
		}

		q, qerr := cts.NewQuery(lang, cgoTagsQueries[name])
		if qerr != nil {
			failures = append(failures, fmt.Sprintf("%s: tags query rejected: %v", name, qerr))
			continue
		}
		cl := &cgoLanguage{name: name, lang: lang, query: q}
		if src := cgoReferenceQueries[name]; src != "" {
			if rq, rerr := cts.NewQuery(lang, src); rerr != nil {
				failures = append(failures, fmt.Sprintf("%s: reference query rejected: %v", name, rerr))
			} else {
				cl.refs = rq
			}
		}
		if src := importQueries[name]; src != "" {
			if iq, ierr := cts.NewQuery(lang, src); ierr != nil {
				failures = append(failures, fmt.Sprintf("%s: import query rejected: %v", name, ierr))
			} else {
				cl.imports = iq
			}
		}
		b.langs[name] = cl
	}

	if len(b.langs) == 0 {
		return nil, fmt.Errorf("cgo backend loaded no grammars: %s", strings.Join(failures, "; "))
	}
	return b, nil
}

func (b *cgoBackend) Name() string { return "cgo" }

func (b *cgoBackend) Supports(lang string) bool {
	_, ok := b.langs[lang]
	return ok
}

func (b *cgoBackend) Languages() []string {
	out := make([]string, 0, len(b.langs))
	for k := range b.langs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (b *cgoBackend) Symbols(ctx context.Context, lang string, src []byte) (syms []TaggedSymbol, err error) {
	// Same threat model as the pure-Go path: GraphLume indexes repositories it
	// did not write, and a hostile file must cost one file's result. A panic
	// crossing the CGO boundary is if anything more likely than in pure Go, so
	// the barrier is not optional.
	defer func() {
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
			syms, err = nil, fmt.Errorf("cgo parser panicked: %v", r)
		}
	}()

	tree, cl, release, err := b.parseTree(ctx, lang, src, MaxSourceBytes)
	if err != nil || tree == nil {
		return nil, err
	}
	defer release()

	out, err := runTags(ctx, cl.query, tree.RootNode(), src, "definition.")
	if err != nil {
		return nil, err
	}
	sortSymbols(out)
	return dedupeTagged(out), nil
}

// Facts reads symbols, call references and imports from one parse of src, and
// applies the same filter the pure-Go backend applies.
func (b *cgoBackend) Facts(ctx context.Context, lang string, src []byte) (*Facts, error) {
	return b.factsWithin(ctx, lang, src, MaxSourceBytes)
}

// factsWithin is Facts with the size limit given: withBackendFallback passes
// the registry's configured limit, so a file the pure-Go runtime was allowed
// to read is not refused here for being over the default.
func (b *cgoBackend) factsWithin(ctx context.Context, lang string, src []byte, maxBytes int) (f *Facts, err error) {
	defer func() {
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
			f, err = nil, fmt.Errorf("cgo parser panicked: %v", r)
		}
	}()

	tree, cl, release, err := b.parseTree(ctx, lang, src, maxBytes)
	if err != nil {
		return nil, err
	}
	if tree == nil {
		return filterFacts(lang, &Facts{}), nil
	}
	defer release()

	root := tree.RootNode()
	defs, err := runTags(ctx, cl.query, root, src, "definition.")
	if err != nil {
		return nil, err
	}
	f = &Facts{Symbols: defs}
	if cl.refs != nil {
		refs, err := runTags(ctx, cl.refs, root, src, "reference.")
		if err != nil {
			return nil, err
		}
		for _, t := range refs {
			f.References = append(f.References, Reference{Name: t.Name, Kind: t.RawKind, Range: t.Range})
		}
	}
	if cl.imports != nil {
		if f.Imports, err = runImports(ctx, cl.imports, root, src); err != nil {
			return nil, err
		}
	}
	return filterFacts(lang, f), nil
}

// parseTree is the preamble Symbols and Facts share: grammar lookup, size cap
// (maxBytes, or MaxSourceBytes when it is not positive),
// cancellation check, a pooled parser, and one parse. A nil tree with a nil
// error means empty source. release closes the tree and returns the parser to
// the pool; callers own the panic barrier.
func (b *cgoBackend) parseTree(ctx context.Context, lang string, src []byte, maxBytes int) (*cts.Tree, *cgoLanguage, func(), error) {
	cl, ok := b.langs[lang]
	if !ok {
		return nil, nil, nil, fmt.Errorf("cgo backend has no grammar for %q", lang)
	}
	if len(src) == 0 {
		return nil, cl, nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = MaxSourceBytes
	}
	if len(src) > maxBytes {
		return nil, nil, nil, fmt.Errorf("source is %d bytes, over the %d limit", len(src), maxBytes)
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, nil, nil, cerr
	}

	pp, _ := b.pool.Get().(*cgoPooledParser)
	if pp == nil {
		pp = &cgoPooledParser{p: cts.NewParser()}
	}
	p := pp.p
	if pp.lang != cl.lang {
		if serr := p.SetLanguage(cl.lang); serr != nil {
			p.Close()
			return nil, nil, nil, fmt.Errorf("cgo backend: %w", serr)
		}
		pp.lang = cl.lang
	}
	// Returned to the pool unconditionally: unlike gotreesitter's Tagger, a
	// tree-sitter Parser does not retain the node arena of the largest input it
	// has seen, so there is no equivalent of the PoolReturnLimit rule here.

	// The parse is bounded by ctx's deadline through the parser's own
	// timeout. Not ParseCtx: on cancellation it writes through the parser's
	// cancellation-flag pointer, which is nil unless one was set, and its
	// watcher can fire after the parser is back in the pool. Not
	// ParseWithOptions: the binding never releases its callback's payload.
	// A cancellation without a deadline is seen only before the parse.
	var timeout uint64
	if dl, ok := ctx.Deadline(); ok {
		timeout = uint64(max(time.Until(dl).Microseconds(), 1))
	}
	// SetTimeoutMicros is deprecated in favour of ParseWithOptions with a
	// progress callback. That call stores its options with go-pointer's Save
	// and never calls Unref, so every parse would leak a C allocation and a
	// map entry holding the callback (go-tree-sitter v0.25.0, parser.go).
	// The deprecated call sets the same timeout with nothing kept.
	p.SetTimeoutMicros(timeout) //nolint:staticcheck // SA1019: the replacement leaks per parse; see above
	tree := p.Parse(src, nil)
	if tree == nil {
		// A halted parse keeps its state for a resumed one; this parser's
		// next file must start from scratch.
		p.Reset()
		b.pool.Put(pp)
		if err := queryDone(ctx); err != nil {
			return nil, nil, nil, fmt.Errorf("cgo backend parse of %s: %w", lang, err)
		}
		return nil, nil, nil, fmt.Errorf("cgo backend produced no tree for %s", lang)
	}
	if tree.RootNode() == nil {
		tree.Close()
		b.pool.Put(pp)
		return nil, nil, nil, fmt.Errorf("cgo backend produced no root node for %s", lang)
	}
	return tree, cl, func() { tree.Close(); b.pool.Put(pp) }, nil
}

type cgoPooledParser struct {
	p    *cts.Parser
	lang *cts.Language
}

// boundCursor ties a query cursor to ctx's deadline: the parser's timeout bounds only the
// parse, and a query over a deeply nested tree has no clock of its own. A
// cursor that runs out of time stops early, as if it had no more matches, so
// queryDone is what tells the two apart. SetTimeoutMicros is used rather than
// MatchesWithOptions' progress callback, whose payload the binding never
// releases.
func boundCursor(ctx context.Context, cursor *cts.QueryCursor) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		cursor.SetTimeoutMicros(uint64(max(time.Until(dl).Microseconds(), 1)))
	}
	return nil
}

// queryDone reports why a query's matches ended early, or nil when they ran
// to the end.
func queryDone(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("stopped: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok && !time.Now().Before(dl) {
		return fmt.Errorf("stopped: %w", context.DeadlineExceeded)
	}
	return nil
}

// runTags runs a tags-style query and returns one TaggedSymbol per match that
// carries both a @name and a capture starting with prefix ("definition." or
// "reference."). The span is that kind capture's whole node, matching
// gotreesitter's Tag.Range for definitions and references alike.
var cgoCursorPool = sync.Pool{
	New: func() any { return cts.NewQueryCursor() },
}

func runTags(ctx context.Context, q *cts.Query, root *cts.Node, src []byte, prefix string) ([]TaggedSymbol, error) {
	cursor := cgoCursorPool.Get().(*cts.QueryCursor)
	defer func() {
		cursor.SetTimeoutMicros(0)
		cgoCursorPool.Put(cursor)
	}()
	if err := boundCursor(ctx, cursor); err != nil {
		return nil, err
	}

	names := q.CaptureNames()
	out := make([]TaggedSymbol, 0, 32)

	matches := cursor.Matches(q, root, src)
	for m := matches.Next(); m != nil; m = matches.Next() {
		var (
			name    string
			rawKind string
			span    model.Range
			haveTag bool
		)
		for i := range m.Captures {
			c := &m.Captures[i]
			if int(c.Index) >= len(names) {
				continue
			}
			capture := names[c.Index]
			switch {
			case capture == "name":
				name = c.Node.Utf8Text(src)
			case strings.HasPrefix(capture, prefix):
				rawKind = capture
				span = ctsRange(&c.Node)
				haveTag = true
			}
		}
		if name == "" {
			continue
		}
		if !haveTag {
			// A @name with no kind capture carries no kind. The pure-Go path
			// drops these too (its switch only accepts definition.* and
			// reference.*), so dropping them keeps the two sides comparable.
			continue
		}
		out = append(out, TaggedSymbol{
			Name:    name,
			Kind:    kindFromTag(rawKind),
			RawKind: rawKind,
			Range:   span,
		})
	}
	if err := queryDone(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// runImports mirrors extractImports: @path is unquoted and carries the node's
// span, @alias names it, and a row without a path is dropped. Sorting and
// deduplication are left to filterFacts.
func runImports(ctx context.Context, q *cts.Query, root *cts.Node, src []byte) ([]Import, error) {
	cursor := cgoCursorPool.Get().(*cts.QueryCursor)
	defer func() {
		cursor.SetTimeoutMicros(0)
		cgoCursorPool.Put(cursor)
	}()
	if err := boundCursor(ctx, cursor); err != nil {
		return nil, err
	}

	names := q.CaptureNames()
	var out []Import
	matches := cursor.Matches(q, root, src)
	for m := matches.Next(); m != nil; m = matches.Next() {
		var imp Import
		for i := range m.Captures {
			c := &m.Captures[i]
			if int(c.Index) >= len(names) {
				continue
			}
			switch names[c.Index] {
			case "path":
				imp.Path = unquote(c.Node.Utf8Text(src))
				imp.Range = ctsRange(&c.Node)
			case "alias":
				imp.Alias = unquote(c.Node.Utf8Text(src))
			}
		}
		if imp.Path != "" {
			out = append(out, imp)
		}
	}
	if err := queryDone(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// ctsRange converts a C-runtime node span to GraphLume's 1-based line, 0-based
// column convention — the same conversion toRange applies on the pure-Go side.
// The span is the whole definition node, not the name, matching gotreesitter's
// Tag.Range so that positions are compared like with like.
func ctsRange(n *cts.Node) model.Range {
	s, e := n.StartPosition(), n.EndPosition()
	return model.Range{
		Start: model.Position{Line: int(s.Row) + 1, Col: int(s.Column)},
		End:   model.Position{Line: int(e.Row) + 1, Col: int(e.Column)},
	}
}
