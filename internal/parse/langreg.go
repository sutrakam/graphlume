package parse

import (
	"context"
	"sort"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A language's definition query can come from three places, tried in order.
//
//  1. The query gotreesitter infers for the grammar. It is built from a fixed
//     list of common node names (function_definition, class_declaration and
//     the like), so it finds plain functions and classes in a grammar that
//     happens to use those names and nothing a language spells its own way.
//     For many grammars it is empty, or it matches nothing.
//  2. A supplement in the supplements map, added to the inferred query.
//  3. A query registered here from a lang_<name>.go file, written by hand
//     against the grammar's real node types. It is added to the above, or
//     replaces the inferred query when the inferred one is wrong rather than
//     merely incomplete (it over-captures, or names nodes the grammar lacks).
//
// The third exists so that each language is one file plus one fixture. A
// language verified by hand should be changeable without touching a map that
// every other language shares.
type registeredQuery struct {
	query           string
	replaceInferred bool
}

var (
	registeredDefinitions = map[string]registeredQuery{}

	// duplicateRegistrations is checked by a test instead of panicking at
	// init: two files claiming one language is a mistake in the source tree,
	// and a panic at start-up would take every other language down with it.
	duplicateRegistrations []string
)

// registerDefinitions sets the hand-written definition query for a language.
// Call it from an init function in lang_<language>.go.
//
// With replaceInferred the inferred query is discarded and only this one (and
// any supplement) is used. Without it, this query is appended.
//
// The query uses tree-sitter tag captures: @name for the identifier and
// @definition.KIND for the declaring node, where KIND is one kindFromTag
// understands (function, method, constructor, class, struct, enum, interface,
// trait, type_alias, module, namespace, constant, variable, field).
// References are @reference.KIND with the same @name.
func registerDefinitions(language, query string, replaceInferred bool) {
	if _, dup := registeredDefinitions[language]; dup {
		duplicateRegistrations = append(duplicateRegistrations, language)
		return
	}
	registeredDefinitions[language] = registeredQuery{query: query, replaceInferred: replaceInferred}
}

// HandWrittenLanguages lists the languages whose definition query was written
// by hand and registered, sorted. Each must have a conformance fixture.
func HandWrittenLanguages() []string {
	out := make([]string, 0, len(registeredDefinitions))
	for l := range registeredDefinitions {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// definitionQueryText is the query a parser for this grammar is built from,
// before the inheritance patterns are appended. Empty means no parser can be
// built and every file of the language is skipped.
func definitionQueryText(entry grammars.LangEntry) string {
	reg, registered := registeredDefinitions[entry.Name]

	var parts []string
	if !registered || !reg.replaceInferred {
		if inferred := grammars.ResolveTagsQuery(entry); strings.TrimSpace(inferred) != "" {
			parts = append(parts, inferred)
		}
	}
	if sup := Supplement(entry.Name); sup != "" {
		parts = append(parts, sup)
	}
	if registered && strings.TrimSpace(reg.query) != "" {
		parts = append(parts, reg.query)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// nameFixes holds, per language, a correction applied to every captured name.
//
// Some grammars lex a name together with a neighbouring character: Authzed
// reads `relation admin: user` as the name "admin:". A query cannot trim a
// capture, and a symbol with a wrong name is worse than a missing one, so the
// correction is made here, on the text, after the query has matched.
var nameFixes = map[string]func(string) string{}

// registerNameFix registers the correction for a language's captured names.
// Call it from init in the language's lang_<language>.go.
func registerNameFix(language string, fix func(string) string) {
	if _, dup := nameFixes[language]; dup {
		duplicateRegistrations = append(duplicateRegistrations, language+" (name fix)")
	}
	nameFixes[language] = fix
}

// cleanName is the name a capture stands for: its text without surrounding
// white space, then the language's own correction when it has one.
//
// The white space is trimmed for every language. No identifier begins or ends
// with it, and a grammar that includes it in the token (Circom does, for the
// name after `template`) would otherwise produce a symbol nothing can look up.
func cleanName(language, name string) string {
	name = strings.TrimSpace(name)
	if fix := nameFixes[language]; fix != nil {
		name = fix(name)
	}
	return name
}

// importFixes holds, per language, a rewrite of each import the import query
// captured, made with the importing file's own path in hand.
//
// A query sees text, and for some languages the text of an import does not
// name what the resolver compares it with. Swift's `import Core.Models` names
// the module `Core`; Dart's `import '../util.dart'` names a file relative to
// the one that wrote it, and `package:shop/a.dart` names lib/a.dart. Neither
// can be said in a pattern, and the resolver (which matches the trailing
// segments of an import against a file's) cannot do it either, because it is
// handed the path alone. A rewrite may return no import (the import names
// nothing in the repository) or several (an include that is relative to the
// file AND to a search path names two files, and the resolver prefers the
// longer match).
var importFixes = map[string]func(filePath string, imp Import) []Import{}

// registerImportFix registers the rewrite for a language's imports. Call it
// from init in the language's lang_<language>.go.
func registerImportFix(language string, fix func(filePath string, imp Import) []Import) {
	if _, dup := importFixes[language]; dup {
		duplicateRegistrations = append(duplicateRegistrations, language+" (import fix)")
	}
	importFixes[language] = fix
}

// fixImports applies a language's import rewrite, if it has one, and returns
// the imports in the order and without the repeats extractImports gives.
func fixImports(language, filePath string, in []Import) []Import {
	fix := importFixes[language]
	if fix == nil || len(in) == 0 {
		return in
	}
	out := rewriteImports(fix, filePath, in)
	if language == "dart" {
		out = withoutPlainTwin(out)
	}
	if keepsEveryDirective[language] {
		return dedupeDirectives(out)
	}
	return dedupeImports(out)
}

// rewriteImports applies a rewrite to each import and keeps every row. The rows
// that name what an import binds (import_bindings.go) share a path and differ
// in their alias, which dedupeImports would collapse to one.
func rewriteImports(fix func(string, Import) []Import, filePath string, in []Import) []Import {
	out := make([]Import, 0, len(in))
	for _, imp := range in {
		out = append(out, fix(filePath, imp)...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// fixBindings is fixImports for the rows that name what an import binds.
func fixBindings(language, filePath string, in []Import) []Import {
	fix := importFixes[language]
	if fix == nil || len(in) == 0 {
		return in
	}
	return rewriteImports(fix, filePath, in)
}

// tagAdjusters holds, per language, a rewrite of the tags a file's queries
// produced, made before anything reads their ranges. A query captures whole
// nodes, and a grammar that reads `A::B::f` as one name leaves no node for the
// last segment: the rewrite narrows the name to it, so that the text before it,
// which shape.go reads the receiver from, is the package.
var tagAdjusters = map[string]func(src []byte, tags []ts.Tag) []ts.Tag{}

// sourceTagAdders are tag adders that read the file as written: the tree may
// come from a masked copy of the same length (cmacro.go), in which a name the
// grammar did not know is blanked. They run after the mask is settled.
var sourceTagAdders = map[string]func(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag{}

// textTagReaders hold, per language, a reader of the file's text whose tags stand in
// place of what the queries found, for a grammar whose tree does not hold them.
// A reader looks at ctx now and then and stops when it is done.
var textTagReaders = map[string]func(ctx context.Context, src []byte) []ts.Tag{}

// treeTagAdders holds, per language, tags to add that the queries cannot say
// and that need the syntax tree: facts about a name's scope, not its shape.
var treeTagAdders = map[string]func(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag{}

// treeSupertypeAdders holds, per language, supertype references the queries
// cannot say because the type that declares them is written in another
// statement (Perl's `package Dog;` and the `use parent` after it). It returns
// the tags and, by the start of each tag's name, the type that declares it,
// which the reference carries as its implementer (model.ReceiverImplementer).
var treeSupertypeAdders = map[string]func(root *ts.Node, lang *ts.Language, src []byte) ([]ts.Tag, map[uint32]string){}

// withoutPlainTwin drops the plain row a prefixed import also produces. Dart's
// query has one pattern for `import 'a.dart' as a;` and one for any import, and
// the second matches the first's statement too: the file then looked as if it
// imported a.dart both under the prefix and without one, and an unprefixed name
// bound to it. A row with no alias is dropped when another row of the same
// path was captured at the same place with one.
func withoutPlainTwin(in []Import) []Import {
	type key struct {
		path string
		at   model.Range
	}
	prefixed := make(map[key]struct{}, len(in))
	for _, imp := range in {
		if imp.Alias != "" {
			prefixed[key{imp.Path, imp.Range}] = struct{}{}
		}
	}
	if len(prefixed) == 0 {
		return in
	}
	out := in[:0]
	for _, imp := range in {
		if _, twin := prefixed[key{imp.Path, imp.Range}]; twin && imp.Alias == "" {
			continue
		}
		out = append(out, imp)
	}
	return out
}
