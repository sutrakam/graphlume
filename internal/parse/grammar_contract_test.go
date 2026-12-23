package parse

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// The grammar contract: what the extractors ask of a
// grammar must be in the grammar, and what a grammar can declare must be
// either extracted or listed as ignored with a reason.
//
// The bundled grammars are the ones gotreesitter carries (206 at the time of
// writing; PureGoBackend().Languages() is the list). A query that names a node
// type a grammar lacks is rejected whole, and newGenericParser deliberately
// swallows a rejected import, arity or inheritance query so one grammar
// release cannot take a language's symbols down. That makes the rejection
// silent; this test makes it loud.

// languageQueries is every query a parser for the language compiles, by role.
func languageQueries(entry grammars.LangEntry) map[string]string {
	out := map[string]string{"definitions": definitionQueryText(entry)}
	if q := InheritanceQuery(entry.Name); q != "" {
		out["inheritance"] = q
	}
	if q := ImportQuery(entry.Name); q != "" {
		out["imports"] = q
	}
	if _, ok := arityDialectFor(entry.Name); ok {
		if q := ParamCountQuery(entry.Name); q != "" {
			out["parameter count"] = q
		}
		if q := ArgCountQuery(entry.Name); q != "" {
			out["argument count"] = q
		}
	}
	if isSFC(entry.Name) {
		out["component definitions"] = hostedDefinitions(sfcDefinitions)
	}
	return out
}

// TestEveryQueryCompilesForItsGrammar: every query an extractor runs names
// only node types and fields the bundled grammar has.
func TestEveryQueryCompilesForItsGrammar(t *testing.T) {
	for _, name := range PureGoBackend().Languages() {
		entry := grammarset.DetectLanguageByName(name)
		if entry == nil {
			t.Errorf("%s: listed by the backend but no grammar entry", name)
			continue
		}
		lang := entry.Language()
		if lang == nil {
			t.Errorf("%s: the grammar does not load", name)
			continue
		}
		for role, q := range languageQueries(*entry) {
			if strings.TrimSpace(q) == "" {
				continue
			}
			if role == "component definitions" {
				// Hosted in the TypeScript grammar (sfc.go), not the
				// component's own.
				if tsEntry := grammarset.DetectLanguageByName("typescript"); tsEntry != nil {
					lang = tsEntry.Language()
				}
			}
			if _, err := ts.NewQuery(q, lang); err != nil {
				t.Errorf("%s: the %s query is rejected by the bundled grammar: %v", name, role, err)
			}
		}
	}
}

// nodeTypeLiterals reads the package's own Go code for node types it compares
// with by name: `n.Type(lang) == "x"`, `switch n.Type(lang) { case "x": }`, a
// variable assigned from Type() and compared, and firstChildOfType(n, lang,
// "x"). It returns, per source file, each literal and where it is.
func nodeTypeLiterals(t *testing.T) map[string]map[string]token.Position {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	isTypeCall := func(e ast.Expr) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := c.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "Type" && len(c.Args) == 1
	}
	out := map[string]map[string]token.Position{}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Names bound to a Type() result anywhere in the file.
		typeVars := map[string]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
				for i, r := range as.Rhs {
					if id, ok := as.Lhs[i].(*ast.Ident); ok && isTypeCall(r) {
						typeVars[id.Name] = true
					}
				}
			}
			return true
		})
		isTyped := func(e ast.Expr) bool {
			if isTypeCall(e) {
				return true
			}
			id, ok := e.(*ast.Ident)
			return ok && typeVars[id.Name]
		}
		add := func(e ast.Expr) {
			lit, ok := e.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || s == "" {
				return
			}
			if out[file] == nil {
				out[file] = map[string]token.Position{}
			}
			if _, seen := out[file][s]; !seen {
				out[file][s] = fset.Position(lit.Pos())
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BinaryExpr:
				if n.Op == token.EQL || n.Op == token.NEQ {
					if isTyped(n.X) {
						add(n.Y)
					}
					if isTyped(n.Y) {
						add(n.X)
					}
				}
			case *ast.SwitchStmt:
				if n.Tag != nil && isTyped(n.Tag) {
					for _, s := range n.Body.List {
						if cc, ok := s.(*ast.CaseClause); ok {
							for _, e := range cc.List {
								add(e)
							}
						}
					}
				}
			case *ast.CallExpr:
				if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "firstChildOfType" && len(n.Args) == 3 {
					add(n.Args[2])
				}
			}
			return true
		})
	}
	return out
}

// fileLanguage is the grammar a source file is written for, from its name
// (lang_c_sharp.go, lang_rust_cfg.go, mask_fsharp.go), or "" for a file
// shared by several languages.
func fileLanguage(file string, known map[string]bool) string {
	base := strings.TrimSuffix(file, ".go")
	for _, prefix := range []string{"lang_", "mask_"} {
		if !strings.HasPrefix(base, prefix) {
			continue
		}
		rest := strings.TrimPrefix(base, prefix)
		parts := strings.Split(rest, "_")
		for n := len(parts); n > 0; n-- {
			if cand := strings.Join(parts[:n], "_"); known[cand] {
				return cand
			}
		}
	}
	return ""
}

// sharedLangFile lists, for a lang_<name>.go file whose code also runs for
// other grammars, those grammars: the JavaScript refinements run for
// TypeScript and TSX as well.
var sharedLangFile = map[string][]string{"javascript": {"typescript", "tsx"}}

// grammarNodeTypes is the set of node type names a grammar has.
func grammarNodeTypes(lang *ts.Language) map[string]bool {
	out := make(map[string]bool, len(lang.SymbolNames))
	for _, n := range lang.SymbolNames {
		out[n] = true
	}
	return out
}

// TestNodeTypesComparedInCodeExistInAGrammar: a node type the Go code
// compares with by name is in the grammar of the file's language, or, for a
// file shared by several languages, in at least one bundled grammar. A
// misspelt or renamed type matches nothing and fails silently otherwise.
func TestNodeTypesComparedInCodeExistInAGrammar(t *testing.T) {
	known := map[string]bool{}
	names := map[string]map[string]bool{}
	for _, n := range PureGoBackend().Languages() {
		known[n] = true
		if e := grammarset.DetectLanguageByName(n); e != nil {
			if l := e.Language(); l != nil {
				names[n] = grammarNodeTypes(l)
			}
		}
	}
	inAny := func(s string) bool {
		for _, set := range names {
			if set[s] {
				return true
			}
		}
		return false
	}
	lits := nodeTypeLiterals(t)
	if len(lits) == 0 {
		t.Fatal("no node type compared by name was found: the scan is broken")
	}
	for file, set := range lits {
		lang := fileLanguage(file, known)
		for lit, pos := range set {
			if lang != "" {
				ok := names[lang][lit]
				for _, other := range sharedLangFile[lang] {
					ok = ok || names[other][lit]
				}
				if !ok {
					t.Errorf("%s: %q is not a node type of the %s grammar", pos, lit, lang)
				}
				continue
			}
			if !inAny(lit) {
				t.Errorf("%s: %q is not a node type of any bundled grammar", pos, lit)
			}
		}
	}
}

// declarationLike matches the node types a grammar uses for a declaration.
var declarationLike = regexp.MustCompile(`(_declaration|_definition|_def|_decl|_item)$`)

const ignoredDeclarationsFile = "testdata/ignored_declarations.tsv"

type ignoredDecl struct{ lang, node, reason string }

func readIgnoredDeclarations(t *testing.T) map[string]ignoredDecl {
	t.Helper()
	f, err := os.Open(ignoredDeclarationsFile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string]ignoredDecl{}
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 3 || strings.TrimSpace(parts[2]) == "" {
			t.Fatalf("%s:%d: want language, node type and a reason, tab-separated", ignoredDeclarationsFile, n)
		}
		key := parts[0] + " " + parts[1]
		if _, dup := out[key]; dup {
			t.Errorf("%s:%d: %s listed twice", ignoredDeclarationsFile, n, key)
		}
		out[key] = ignoredDecl{parts[0], parts[1], parts[2]}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// mentions reports whether a query names a node type: `(name` with a word
// boundary after it, or a supertype path `parent/name`.
func mentions(query, node string) bool {
	re := regexp.MustCompile(`[(/]` + regexp.QuoteMeta(node) + `\b`)
	return re.MatchString(query)
}

// TestEveryDeclarationNodeIsExtractedOrIgnored: for every Typed and Resolved
// language, each named node type of its grammar that reads as a declaration
// (`*_declaration`, `*_definition`, `*_item`, ...) is named by one of the
// language's queries or compared with in its Go code, or is listed in
// testdata/ignored_declarations.tsv with the reason it is not extracted.
// An entry for a node type that is now extracted, or that the grammar no
// longer has, fails too, so the list cannot rot.
func TestEveryDeclarationNodeIsExtractedOrIgnored(t *testing.T) {
	ignored := readIgnoredDeclarations(t)
	used := map[string]bool{}
	known := map[string]bool{}
	for _, n := range PureGoBackend().Languages() {
		known[n] = true
	}
	codeLits := map[string]map[string]bool{} // language ("" for shared) -> literal
	for file, set := range nodeTypeLiterals(t) {
		lang := fileLanguage(file, known)
		if codeLits[lang] == nil {
			codeLits[lang] = map[string]bool{}
		}
		for lit := range set {
			codeLits[lang][lit] = true
		}
	}
	langs := append(LanguagesInTier(TierTyped), LanguagesInTier(TierResolved)...)
	sort.Strings(langs)
	for _, name := range langs {
		entry := grammarset.DetectLanguageByName(name)
		if entry == nil {
			continue
		}
		lang := entry.Language()
		var all strings.Builder
		for _, q := range languageQueries(*entry) {
			all.WriteString(q)
			all.WriteString("\n")
		}
		queries := all.String()
		seen := map[string]bool{}
		for i, node := range lang.SymbolNames {
			if seen[node] || i >= len(lang.SymbolMetadata) {
				continue
			}
			md := lang.SymbolMetadata[i]
			if !md.Named || !md.Visible || !declarationLike.MatchString(node) {
				continue
			}
			seen[node] = true
			key := name + " " + node
			handled := mentions(queries, node) || codeLits[name][node] || codeLits[""][node]
			if _, listed := ignored[key]; listed {
				used[key] = true
				if handled {
					t.Errorf("%s: %s is extracted now; remove it from %s", name, node, ignoredDeclarationsFile)
				}
				continue
			}
			if !handled {
				t.Errorf("%s: declaration node %s is neither extracted nor listed in %s with a reason", name, node, ignoredDeclarationsFile)
			}
		}
		for key := range ignored {
			if strings.HasPrefix(key, name+" ") && !seen[strings.TrimPrefix(key, name+" ")] {
				used[key] = true
				t.Errorf("%s: %s lists %s, which the grammar has not got as a named declaration node", name, ignoredDeclarationsFile, key)
			}
		}
	}
	for key := range ignored {
		if !used[key] {
			t.Errorf("%s lists %s, whose language is not Typed or Resolved", ignoredDeclarationsFile, key)
		}
	}
}
