package api

import (
	"context"

	"github.com/sutrakam/graphlume/internal/parse"
)

// # Routing DSLs read from the syntax tree
//
// Rails, Sinatra, Laravel, Symfony, Django, Flask and Phoenix declare routes
// as calls: a name, the chain it ends, its arguments and the block it opens.
// The readers of those frameworks walk dslNode values, one small shape for
// the four languages, built from the grammar's tree (parse.Syntax). A
// declaration written over several lines, an option given as a keyword, a
// hash, a tuple or an array, and a block nested in another are then the same
// thing to a reader as their one-line spelling.
//
// When the file has no tree (no grammar in this build, a parse that stopped
// early) a reader says so and its caller keeps the line scan it had.

type dslKind uint8

const (
	// dslOther is anything a reader does not interpret. Its Body holds the
	// statements nested in it, so a route inside an `if` is still found.
	dslOther dslKind = iota
	// dslStr is a string literal; Dyn marks interpolation, S the literal part.
	dslStr
	// dslSym is a Ruby symbol or an Elixir atom, without the colon.
	dslSym
	// dslName is an identifier or a constant path, as written (`Api::V1`,
	// `App\Http`, `views.index`, `MyApp.Router`).
	dslName
	// dslList is an array, tuple, set or word list.
	dslList
	// dslMap is a hash, dict or keyword list.
	dslMap
	// dslCall is a call: S the method name, Recv what it is called on, Args
	// the positional arguments, Keys the keyword arguments, Body the block.
	dslCall
	// dslFunc is a function literal (lambda, closure, arrow function).
	dslFunc
	// dslDef is a class, method or function definition: Tag says which, S is
	// its name, Args a class's bases, Decor its decorators or attributes,
	// Body its members or statements, Doc the comment written above it.
	dslDef
	// dslAssign is `name = value`: S the left side as written, Args[0] the
	// value.
	dslAssign
)

type dslPair struct {
	Key *dslNode
	Val *dslNode
}

type dslNode struct {
	Kind dslKind
	S    string
	Dyn  bool
	Recv *dslNode
	Args []*dslNode
	Keys []dslPair
	// Body is a call's block, a function literal's statements, or the
	// statements nested in a node the reader does not interpret.
	Body []*dslNode
	// HasBlock is true for a call that opens a block, even an empty one.
	HasBlock bool
	// Decor is the decorators or attributes written on a definition
	// (Python `@x.route(...)`, PHP `#[Route(...)]`), as calls.
	Decor []*dslNode
	// Tag is "class", "method" or "function" for a dslDef, and "import" or
	// "namespace" for the dslOther that holds such a statement's text in S.
	Tag string
	// Doc is the comment directly above a definition.
	Doc string
	// Line and End are the 1-based first and last line.
	Line, End int
}

// key returns the value of keyword name, or nil.
func (n *dslNode) key(name string) *dslNode {
	if n == nil {
		return nil
	}
	for _, p := range n.Keys {
		if p.Key != nil && p.Key.S == name && (p.Key.Kind == dslSym || p.Key.Kind == dslName) {
			return p.Val
		}
	}
	return nil
}

// strKey is key for maps keyed by strings (a PHP array, a Python dict).
func (n *dslNode) strKey(name string) *dslNode {
	if n == nil {
		return nil
	}
	for _, p := range n.Keys {
		if p.Key != nil && p.Key.S == name && p.Key.Kind == dslStr && !p.Key.Dyn {
			return p.Val
		}
	}
	return nil
}

// arg returns positional argument i, or nil.
func (n *dslNode) arg(i int) *dslNode {
	if n == nil || i < 0 || i >= len(n.Args) {
		return nil
	}
	return n.Args[i]
}

// lit returns the text of a literal string, symbol or name, and whether it is
// one (a string with interpolation is not).
func (n *dslNode) lit() (string, bool) {
	if n == nil {
		return "", false
	}
	switch n.Kind {
	case dslStr:
		return n.S, !n.Dyn
	case dslSym, dslName:
		return n.S, true
	}
	return "", false
}

// str is lit for strings and symbols only: a bare name is a variable, whose
// value the file does not show.
func (n *dslNode) str() (string, bool) {
	if n == nil || n.Kind != dslStr && n.Kind != dslSym {
		return "", false
	}
	return n.S, !n.Dyn
}

// words reads a list of literals, or one literal as a list of one. ok is
// false when any element is not a literal.
func (n *dslNode) words() (out []string, ok bool) {
	if n == nil {
		return nil, false
	}
	if n.Kind != dslList {
		s, ok := n.str()
		if !ok {
			return nil, false
		}
		return []string{s}, true
	}
	for _, it := range n.Args {
		s, ok := it.str()
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// chain returns the calls of a method chain from the innermost receiver out:
// `Route::prefix('a')->middleware('b')->group(f)` is [prefix, middleware,
// group]. root is what the first call is made on (nil for a bare call).
func (n *dslNode) chain() (root *dslNode, calls []*dslNode) {
	for cur := n; cur != nil; cur = cur.Recv {
		if cur.Kind != dslCall {
			root = cur
			break
		}
		calls = append(calls, cur)
	}
	for i, j := 0, len(calls)-1; i < j; i, j = i+1, j-1 {
		calls[i], calls[j] = calls[j], calls[i]
	}
	return root, calls
}

// dslWalk visits every node below the statements given, depth first, bodies
// and arguments included. fn returns false to stay out of a node.
func dslWalk(list []*dslNode, fn func(*dslNode) bool) {
	for _, n := range list {
		if n == nil || !fn(n) {
			continue
		}
		if n.Recv != nil {
			dslWalk([]*dslNode{n.Recv}, fn)
		}
		dslWalk(n.Args, fn)
		for _, p := range n.Keys {
			dslWalk([]*dslNode{p.Val}, fn)
		}
		dslWalk(n.Body, fn)
		dslWalk(n.Decor, fn)
	}
}

// dslSyntax is parse.Syntax, replaceable in tests that exercise the fallback.
var dslSyntax = func(lang string, src []byte) (*parse.SyntaxNode, bool) {
	return parse.Syntax(context.Background(), lang, src)
}

// dslProgram reads a file's statements. ok is false when the file has no
// usable tree.
func dslProgram(lang string, src []byte) (stmts []*dslNode, ok bool) {
	root, ok := dslSyntax(lang, src)
	if !ok || root == nil {
		return nil, false
	}
	c := &dslConv{src: src}
	switch lang {
	case "ruby":
		return c.rubyBody(root), true
	case "php":
		return c.phpBody(root), true
	case "python":
		return c.pyBody(root), true
	case "elixir":
		return c.exBody(root), true
	}
	return nil, false
}

type dslConv struct{ src []byte }

func (c *dslConv) text(n *parse.SyntaxNode) string { return n.Text(c.src) }

func (c *dslConv) other(n *parse.SyntaxNode, body []*dslNode) *dslNode {
	return &dslNode{Kind: dslOther, Body: body, Line: n.Line, End: n.EndLine}
}

// nested converts every named child of a node the converter does not model,
// so the statements and calls inside it are still read.
func (c *dslConv) nested(n *parse.SyntaxNode, conv func(*parse.SyntaxNode) *dslNode) *dslNode {
	var body []*dslNode
	for _, ch := range n.NamedChildren() {
		if v := conv(ch); v != nil {
			body = append(body, v)
		}
	}
	return c.other(n, body)
}

// dslUnquote strips one pair of matching quotes.
func dslUnquote(s string) string {
	if len(s) >= 2 {
		if q := s[0]; (q == '\'' || q == '"' || q == '`') && s[len(s)-1] == q {
			return s[1 : len(s)-1]
		}
	}
	return s
}
