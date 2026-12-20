package infer

import (
	"context"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Swift and Objective-C name one method two ways
//
// An Objective-C method is indexed by its whole selector
// (`addItem:quantity:`, parse/lang_objc.go), and so is a message send. Swift
// imports the same method under its first selector piece and calls it with
// labels for the rest: `cart.addItem(x, quantity: 2)`. Swift references carry
// no labels, only the name and the argument count, so the two languages no
// longer meet on a name and a call across them found nothing.
//
// The mapping is made at bind time, both ways:
//
//   - a Swift call named N borrows the Objective-C selectors whose Swift name
//     is N (swiftNamesOfSelector) and whose argument count it can pass;
//   - an Objective-C message whose selector has no definition of its own
//     borrows the Swift definitions of the selector's Swift names.
//
// The rules of Swift's import are not all modelled: the first piece is taken
// whole (`addItem:quantity:` is `addItem`), and a first piece that names its
// first argument after `With` is also taken without it (`initWithName:age:` is
// `init(name:age:)`, `fooWithBar:baz:` is `foo(bar:baz:)`). A declaration
// that renames the method for Swift (NS_SWIFT_NAME(add(_:count:)), also
// CF_SWIFT_NAME and the swift_name attribute, which the parser writes into the
// method's signature in the first form) replaces those names: Swift calls it
// `add` and nothing else. The other prepositions Swift drops are not read. A
// binding made through the mapping is never above medium: the labels that
// would tell two selectors of one Swift name apart are not in the index.

// SwiftRenamed is a candidate source that can list the Objective-C methods
// renamed for Swift: their signatures by selector (registry.CandidateCache).
type SwiftRenamed interface {
	ObjCSwiftRenames(ctx context.Context) (map[string][]string, error)
}

// swiftRenameIn matches the rename the parser writes into a signature.
var swiftRenameIn = relazy.New(`NS_SWIFT_NAME\(([A-Za-z_][\w.]*)\([\w:]*\)\)`)

// swiftRenames is the Swift base names the signatures give a selector: the
// last dotted part before the labels (`Cart.add(_:)` is `add`).
func swiftRenames(sigs []string) []string {
	var out []string
	for _, sig := range sigs {
		for _, m := range swiftRenameIn.FindAllStringSubmatch(sig, -1) {
			base := m[1]
			if i := strings.LastIndexByte(base, '.'); i >= 0 {
				base = base[i+1:]
			}
			if base != "" && !slices.Contains(out, base) {
				out = append(out, base)
			}
		}
	}
	return out
}

// swiftNamesOfSelector is the names Swift may call an Objective-C selector by:
// none for a selector of no arguments, which both languages write alike.
func swiftNamesOfSelector(sel string) []string {
	i := strings.IndexByte(sel, ':')
	if i <= 0 {
		return nil
	}
	first := sel[:i]
	out := []string{first}
	if w := strings.Index(first, "With"); w > 0 && w+4 < len(first) {
		if r, _ := utf8.DecodeRuneInString(first[w+4:]); unicode.IsUpper(r) {
			out = append(out, first[:w])
		}
	}
	return out
}

// selectorArity is how many arguments a selector takes: its colons.
func selectorArity(sel string) int { return strings.Count(sel, ":") }

// objcSelectorsBySwiftName is the run's Objective-C selectors keyed by the
// Swift names they import as, read once from the source's spelling table.
func (r *Resolver) objcSelectorsBySwiftName(ctx context.Context) (map[string][]string, error) {
	if r.objcSelectorsLoaded {
		return r.objcSelectors, nil
	}
	r.objcSelectorsLoaded = true
	src, ok := r.candidates.(Spelled)
	if !ok {
		return nil, nil
	}
	table, err := src.Spellings(ctx, "objc")
	if err != nil {
		return nil, err
	}
	var renamed map[string][]string
	if rs, ok := r.candidates.(SwiftRenamed); ok {
		if renamed, err = rs.ObjCSwiftRenames(ctx); err != nil {
			return nil, err
		}
	}
	out := map[string][]string{}
	for _, names := range table {
		for _, n := range names {
			swiftNames := swiftNamesOfSelector(n)
			if to := swiftRenames(renamed[n]); len(to) > 0 {
				// Swift sees the method under its new name only.
				swiftNames = to
			}
			for _, swift := range swiftNames {
				out[swift] = append(out[swift], n)
			}
		}
	}
	for _, sels := range out {
		sort.Strings(sels)
	}
	r.objcSelectors = out
	return out, nil
}

// bridgeSwiftObjC adds to a Swift or Objective-C file's candidates the
// definitions the other language writes under the other name (see above).
// A name that already has a candidate of the other language keeps its own.
func (r *Resolver) bridgeSwiftObjC(ctx context.Context, spec LanguageSpec, fr registry.FileRefs, symbols map[string][]registry.SymbolIndexEntry) error {
	switch spec.Name {
	case "swift":
		return r.bridgeSwiftCalls(ctx, fr, symbols)
	case "objc":
		return r.bridgeObjCMessages(ctx, fr, symbols)
	}
	return nil
}

func hasLanguage(cands []registry.SymbolIndexEntry, language string) bool {
	for _, c := range cands {
		if languageOfCandidate(c) == language {
			return true
		}
	}
	return false
}

// bridgeSwiftCalls: a Swift call borrows the Objective-C selectors of its
// name that take a count of arguments some call of that name in the file
// passes (any, when a call's count is not known).
func (r *Resolver) bridgeSwiftCalls(ctx context.Context, fr registry.FileRefs, symbols map[string][]registry.SymbolIndexEntry) error {
	counts := map[string]map[int]bool{} // name -> counts passed; nil: any
	for _, ref := range fr.Refs {
		if edgeKindFor(ref.Kind) != model.EdgeCalls || ref.Name == "" || strings.Contains(ref.Name, ":") {
			continue
		}
		if hasLanguage(symbols[ref.Name], "objc") {
			continue
		}
		c, seen := counts[ref.Name]
		switch {
		case !ref.ArgCount.Known():
			counts[ref.Name] = nil
		case !seen:
			counts[ref.Name] = map[int]bool{ref.ArgCount.Count(): true}
		case c != nil:
			c[ref.ArgCount.Count()] = true
		}
	}
	if len(counts) == 0 {
		return nil
	}
	bySwift, err := r.objcSelectorsBySwiftName(ctx)
	if err != nil || len(bySwift) == 0 {
		return err
	}
	for name, passed := range counts {
		var sels []string
		for _, s := range bySwift[name] {
			if passed == nil || passed[selectorArity(s)] {
				sels = append(sels, s)
			}
		}
		if len(sels) == 0 {
			continue
		}
		if err := r.borrow(ctx, symbols, name, sels, "objc"); err != nil {
			return err
		}
	}
	return nil
}

// bridgeObjCMessages: an Objective-C message whose selector nothing defines
// borrows the Swift definitions of the selector's Swift names.
func (r *Resolver) bridgeObjCMessages(ctx context.Context, fr registry.FileRefs, symbols map[string][]registry.SymbolIndexEntry) error {
	done := map[string]bool{}
	for _, ref := range fr.Refs {
		if edgeKindFor(ref.Kind) != model.EdgeCalls || done[ref.Name] || !strings.Contains(ref.Name, ":") {
			continue
		}
		done[ref.Name] = true
		if len(symbols[ref.Name]) > 0 {
			continue
		}
		if err := r.borrow(ctx, symbols, ref.Name, swiftNamesOfSelector(ref.Name), "swift"); err != nil {
			return err
		}
	}
	return nil
}

// borrow appends to symbols[name] the candidates of others defined in
// language, in path order (declaredBefore).
func (r *Resolver) borrow(ctx context.Context, symbols map[string][]registry.SymbolIndexEntry, name string, others []string, language string) error {
	if len(others) == 0 {
		return nil
	}
	got, err := r.candidates.Candidates(ctx, others)
	if err != nil {
		return err
	}
	var add []registry.SymbolIndexEntry
	for _, o := range others {
		for _, c := range got[o] {
			if languageOfCandidate(c) == language {
				add = append(add, c)
			}
		}
	}
	if len(add) == 0 {
		return nil
	}
	sort.SliceStable(add, func(i, j int) bool { return declaredBefore(add[i], add[j]) })
	// A fresh slice: symbols[name] may be the source's own.
	symbols[name] = append(append([]registry.SymbolIndexEntry(nil), symbols[name]...), add...)
	return nil
}

// bridgedAcrossSwiftObjC reports a binding made through the Swift and
// Objective-C name mapping: a candidate of the other language whose name is
// not the reference's.
func bridgedAcrossSwiftObjC(spec LanguageSpec, ref registry.Reference, c registry.SymbolIndexEntry) bool {
	if c.Name == ref.Name {
		return false
	}
	switch spec.Name {
	case "swift":
		return languageOfCandidate(c) == "objc"
	case "objc":
		return languageOfCandidate(c) == "swift"
	}
	return false
}

// objcSide is the selector of a bridged binding: the candidate's name when it
// is the Objective-C side, the reference's otherwise.
func objcSide(ref registry.Reference, c registry.SymbolIndexEntry) string {
	if strings.Contains(c.Name, ":") {
		return c.Name
	}
	return ref.Name
}
