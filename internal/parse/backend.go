package parse

// The parser-runtime seam.
//
// WHY THIS EXISTS
//
// GraphLume's default parser runtime is github.com/odvcencio/gotreesitter: a
// pure-Go tree-sitter implementation. That choice buys something valuable —
// `go install graphlume` works on any machine with a Go toolchain, and five
// release targets cross-compile from a single runner with CGO_ENABLED=0. The
// project is not willing to give that up.
//
// It is also the largest single-point dependency risk in the codebase. The
// module was first published on 2026-02-20, and 3,426 of its roughly 3,500
// commits come from one author. Every one of the 202 languages GraphLume claims
// to support degrades at once if that module stalls, and profiling showed its
// GLR parser allocating gigabytes of node arena on real corpora (the numbers
// are in the MaxSourceBytes comment in generic.go).
//
// The architecture's answer was always "put the parser behind an interface and
// keep the official C runtime available as a compile-time swap". This file is
// that interface. Until differential_test.go existed the escape hatch was
// theoretical: nobody had ever shown the two runtimes agree about what is in a
// file, and an untested fallback is not a fallback.
//
// WHY THE SEAM IS THIS NARROW
//
// A Backend takes a language name and source bytes and returns tagged symbols,
// and through Facts the references and imports it read as well: a reference's
// name, tag kind and range, an import's path, alias and range. It still carries
// no receivers, arity, flags or FQNs; those come from genericParser's own
// queries and have no counterpart a second runtime could be checked against.
// It does not see paths, timeouts, pooling, confidence, provenance or status —
// those are policy that belongs to exactly one place, genericParser, and
// duplicating them per backend would mean two implementations of GraphLume's
// invariants that can drift apart. Every field the seam does not carry is a
// field the two backends cannot disagree about.

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/sutrakam/graphlume/internal/grammarset"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TaggedSymbol is one definition a backend found, before GraphLume attaches
// confidence and provenance.
//
// Kind is the only kind field the two backends are compared on, because it is
// the only one GraphLume stores. RawKind is diagnostic detail: a backend that
// still holds the tree-sitter capture name reports it so a failing differential
// run can say WHY two kinds diverged, but genericParser collapses tag kinds
// internally and can only reconstruct it, so it is not a comparable field.
type TaggedSymbol struct {
	Name    string
	Kind    model.EntityKind
	RawKind string
	Range   model.Range
}

// Backend is a parser runtime capable of extracting symbols.
//
// Implementations must be safe for concurrent use, and must never panic: both
// runtimes are handed source from repositories GraphLume did not write, so a
// hostile file has to degrade to an error for that file alone.
type Backend interface {
	// Name identifies the runtime in diagnostics and test output, e.g.
	// "purego" or "cgo".
	Name() string

	// Supports reports whether this backend has a grammar for lang. The
	// pure-Go backend covers all 202 embedded grammars; the CGO backend
	// covers only the languages whose grammar packages are compiled in.
	Supports(lang string) bool

	// Languages lists what Supports would accept, sorted.
	Languages() []string

	// Symbols extracts definitions from src. An unsupported language is an
	// error, not an empty result — silently returning nothing would let a
	// missing grammar look like an empty file.
	Symbols(ctx context.Context, lang string, src []byte) ([]TaggedSymbol, error)

	// Facts extracts definitions, references and imports from src, filtered
	// by filterFacts. An unsupported language is an error, as for Symbols.
	Facts(ctx context.Context, lang string, src []byte) (*Facts, error)
}

// Facts is everything a backend read from one file.
//
// References carry Name, Kind ("reference.call", ...) and Range only; Imports
// carry Path, Alias and Range only. Every other field is genericParser policy.
type Facts struct {
	Symbols    []TaggedSymbol
	References []Reference
	Imports    []Import
}

// filterFacts applies the drops genericParser applies, so that either runtime's
// reading of a file is held to the same rules: a symbol named by a blank
// identifier or a keyword, a reference with no name or a keyword name, and an
// import with no path are dropped; imports are sorted by path and de-duplicated
// as genericParser de-duplicates them; symbols are sorted and de-duplicated.
func filterFacts(lang string, f *Facts) *Facts {
	if f == nil {
		return nil
	}
	out := &Facts{}
	for _, s := range f.Symbols {
		// An empty name is dropped as well: no tag genericParser keeps has one,
		// and a symbol without a name cannot be looked up or bound to.
		if s.Name == "" || isAnonymousName(s.Name) || isKeywordName(lang, s.Name) {
			continue
		}
		out.Symbols = append(out.Symbols, s)
	}
	sortSymbols(out.Symbols)
	out.Symbols = dedupeTagged(out.Symbols)
	for _, r := range f.References {
		if r.Name == "" || isKeywordName(lang, r.Name) {
			continue
		}
		out.References = append(out.References, r)
	}
	for _, i := range f.Imports {
		if i.Path != "" {
			out.Imports = append(out.Imports, i)
		}
	}
	sort.SliceStable(out.Imports, func(a, b int) bool { return out.Imports[a].Path < out.Imports[b].Path })
	if keepsEveryDirective[lang] {
		out.Imports = dedupeDirectives(out.Imports)
	} else {
		out.Imports = dedupeImports(out.Imports)
	}
	return out
}

// pureGoBackend is the default runtime, expressed through the same seam as the
// alternative so the differential test compares like with like.
//
// It deliberately routes through genericParser rather than calling gotreesitter
// directly. The pure-Go side of the comparison must be the code that actually
// ships — including the query supplements and the de-duplication — or the test
// would be measuring something no user ever runs.
type pureGoBackend struct {
	mu      sync.Mutex
	parsers map[string]*genericParser
}

// PureGoBackend returns the gotreesitter-backed runtime. Always available: the
// module is a plain Go dependency, so there is no build tag guarding it and the
// differential test can reach it from either build.
func PureGoBackend() Backend {
	return &pureGoBackend{parsers: make(map[string]*genericParser)}
}

func (b *pureGoBackend) Name() string { return "purego" }

func (b *pureGoBackend) Supports(lang string) bool {
	return grammarset.DetectLanguageByName(lang) != nil
}

func (b *pureGoBackend) Languages() []string {
	all := grammarset.AllLanguages()
	out := make([]string, 0, len(all))
	for _, e := range all {
		out = append(out, e.Name)
	}
	sort.Strings(out)
	return out
}

func (b *pureGoBackend) Symbols(ctx context.Context, lang string, src []byte) ([]TaggedSymbol, error) {
	p, err := b.parserFor(lang)
	if err != nil {
		return nil, err
	}

	// The path argument is only a label for diagnostics; genericParser selects
	// its grammar from the entry it was built with, not from the extension.
	res, err := p.parseFile(ctx, lang, src)
	if err != nil {
		return nil, err
	}
	if res.Status == StatusFailed {
		return nil, fmt.Errorf("purego backend failed on %s: %w", lang, res.Err)
	}

	return taggedFrom(res), nil
}

// taggedFrom maps genericParser's symbols onto the seam's TaggedSymbol.
func taggedFrom(res *Result) []TaggedSymbol {
	out := make([]TaggedSymbol, 0, len(res.Symbols))
	for _, s := range res.Symbols {
		out = append(out, TaggedSymbol{
			Name: s.Name,
			Kind: s.Kind,
			// genericParser has already collapsed the tree-sitter tag kind into
			// a model kind and does not keep the original, so the raw kind is
			// reconstructed from the mapping rather than invented.
			RawKind: "definition." + string(s.Kind),
			Range:   s.Range,
		})
	}
	return out
}

func (b *pureGoBackend) Facts(ctx context.Context, lang string, src []byte) (*Facts, error) {
	p, err := b.parserFor(lang)
	if err != nil {
		return nil, err
	}
	res, err := p.parseFile(ctx, lang, src)
	if err != nil {
		return nil, err
	}
	if res.Status == StatusFailed {
		return nil, fmt.Errorf("purego backend failed on %s: %w", lang, res.Err)
	}
	f := &Facts{Symbols: taggedFrom(res)}
	for _, r := range res.References {
		f.References = append(f.References, Reference{Name: r.Name, Kind: r.Kind, Range: r.Range})
	}
	for _, i := range res.Imports {
		f.Imports = append(f.Imports, Import{Path: i.Path, Alias: i.Alias, Range: i.Range})
	}
	return filterFacts(lang, f), nil
}

func (b *pureGoBackend) parserFor(lang string) (*genericParser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if p, ok := b.parsers[lang]; ok {
		return p, nil
	}
	entry := grammarset.DetectLanguageByName(lang)
	if entry == nil {
		return nil, fmt.Errorf("purego backend has no grammar for %q", lang)
	}
	p := newGenericParser(*entry, defaultParserConfig)
	if p.initErr != nil {
		return nil, p.initErr
	}
	b.parsers[lang] = p
	return p, nil
}

// sortSymbols orders tags so that dedupeTagged, which compares neighbours and
// keeps the first of a run, keeps the RIGHT one.
//
// It mirrors dedupeSymbols on the pure-Go side and must keep mirroring it. The
// ordering is position, then name, then kind SPECIFICITY DESCENDING — never
// alphabetical. Overlapping patterns tag one declaration twice: a Go interface
// matches both the specific (type_spec ... type: (interface_type)) rule and the
// general (type_spec ...) rule, arriving as both `interface` and `class`. Sort
// them the wrong way round and this backend reports `class` while the pure-Go
// backend reports `interface`, which is either a differential failure with no
// real cause or, worse, a genuine divergence in what the two runtimes claim
// about the same code.
//
// This function is required: without it the cgo_parser build does not compile, so
// the differential test — the gate that exists specifically to catch a
// gotreesitter regression — cannot run. It is needed because the
// backends cannot be verified in sync without it.
func sortSymbols(in []TaggedSymbol) {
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
		return kindSpecificity(a.Kind) > kindSpecificity(b.Kind)
	})
}

// dedupeTagged collapses symbols captured by more than one pattern, mirroring
// dedupeSymbols. Input must already be sorted.
func dedupeTagged(in []TaggedSymbol) []TaggedSymbol {
	if len(in) < 2 {
		return in
	}
	out := in[:0]
	var prev TaggedSymbol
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
