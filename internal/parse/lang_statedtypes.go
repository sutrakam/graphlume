package parse

import (
	"context"
	"sort"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A receiver whose type the source states
//
// shape.go reads the type of a local from its declaration, through the fields a
// grammar gives the declaration (`name`, `type`, `value`). Crystal, D and GDScript
// give their declarations no fields, so a call made on `x` after `x : Money`, `Cart c`
// or `var x: Money` was a call on a value of no type, and bound by the weakest rule.
//
// Where the source states the type outright, here it is read from the text of the
// function the call is in, before the call: a parameter or a variable declared
// with a type (`other : Money`, `Cart c`, `x: Money`), or with the construction of
// one (`x = Money.new`, `auto c = new Cart()`, `var x := Money.new()`). A name that
// has one such declaration is a value of that type; a name with declarations of
// different types, or none, is left as it was. A GDScript script's own typed `var`s
// at the top of the file count as well, for the call written in any method.
//
// It reads only a plain identifier as the receiver (`x.f()`, not `@x.f()` or
// `a.b.f()`), and it does not follow a reassignment: a value whose declared type
// is a base class is read as the base class, which is what the source states.
type statedTypeRule struct {
	// scopes are the node types whose text holds a local's declaration.
	scopes map[string]bool
	// patterns name the declared identifier (group id) and the type (group typ).
	patterns []statedPattern
	// fields are patterns over the whole file for what a script declares at its top
	// level, matched at the start of a line: a call in any method is made on them.
	fields []statedPattern
}

// statedPattern is one declaration form. The regexp holds no anchor at its start:
// what must come before the match is checked in code (statedGuard), so that a
// match the guard refuses consumes nothing and one pass over a scope finds every
// declaration of every identifier.
type statedPattern struct {
	re    *relazy.Regexp
	guard statedGuard
}

// statedGuard is what the byte before a match must be. At the start of the text
// searched (a scope, or the file for fields) every guard holds.
type statedGuard uint8

const (
	guardNone      statedGuard = iota
	guardNotWord               // not a word character (\b)
	guardCrystal               // not a word character, `@`, `.` or `:`
	guardGDScript              // not a word character or `.`
	guardD                     // not a word character, `.` or `!`
	guardLineStart             // a newline
)

func (g statedGuard) allows(text string, at int) bool {
	if at == 0 || g == guardNone {
		return true
	}
	c := text[at-1]
	word := isWordByte(c)
	switch g {
	case guardNotWord:
		return !word
	case guardCrystal:
		return !word && c != '@' && c != '.' && c != ':'
	case guardGDScript:
		return !word && c != '.'
	case guardD:
		return !word && c != '.' && c != '!'
	case guardLineStart:
		return c == '\n'
	}
	return true
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// next is the first position after at, refused by the guard, that the guard
// could allow. Every position inside the word run that starts at at follows a
// word character, so each word guard refuses all of them; the line-start guard
// refuses every position up to and including the next newline.
func (g statedGuard) next(text string, at int) int {
	i := at
	switch g {
	case guardLineStart:
		for i < len(text) && text[i] != '\n' {
			i++
		}
		return i + 1
	case guardNotWord, guardCrystal, guardGDScript, guardD:
		for i < len(text) && isWordByte(text[i]) {
			i++
		}
	}
	return max(i, at+1)
}

const (
	statedIdent = `(?P<id>[a-z_]\w*)`
	// statedReceiverCap is the most receivers one file has rewritten from its text;
	// past it the rest keep the shape shape.go gave them.
	statedReceiverCap = 10_000
	// statedCtxEvery is how many tags pass between two checks of the context.
	statedCtxEvery = 1_000
)

var statedTypes = map[string]statedTypeRule{
	"crystal": {
		scopes: map[string]bool{"method_def": true},
		patterns: []statedPattern{
			{relazy.New(statedIdent + `\s+:\s*(?P<typ>[A-Z][\w]*(?:::[A-Z]\w*)*)`), guardCrystal},
			{relazy.New(statedIdent + `\s*=\s*(?P<typ>[A-Z][\w]*(?:::[A-Z]\w*)*)\.new\b`), guardCrystal},
		},
	},
	"gdscript": {
		scopes: map[string]bool{"function_definition": true},
		patterns: []statedPattern{
			{relazy.New(statedIdent + `\s*:\s*(?P<typ>[A-Z]\w*)`), guardGDScript},
			{relazy.New(`var\s+` + statedIdent + `\s*(?::=|=)\s*(?P<typ>[A-Z]\w*)\.new\b`), guardNotWord},
		},
		fields: []statedPattern{
			{relazy.New(`(?:@\w+(?:\([^)]*\))?\s+)*var\s+` + statedIdent + `\s*:\s*(?P<typ>[A-Z]\w*)`), guardLineStart},
			{relazy.New(`(?:@\w+(?:\([^)]*\))?\s+)*var\s+` + statedIdent + `\s*(?::=|=)\s*(?P<typ>[A-Z]\w*)\.new\b`), guardLineStart},
		},
	},
	"d": {
		scopes: map[string]bool{"function_declaration": true, "constructor": true},
		patterns: []statedPattern{
			{relazy.New(`(?P<typ>[A-Z]\w*)(?:\[\s*\])?\s+` + statedIdent + `\s*(?:=|;|,|\))`), guardD},
			{relazy.New(`auto\s+` + statedIdent + `\s*=\s*new\s+(?P<typ>[A-Z]\w*)`), guardNotWord},
		},
	},
}

var plainIdentifier = relazy.New(`^[a-z_][A-Za-z0-9_]*$`)

// statedDecl is one declaration: where it starts in the file and the type it states.
type statedDecl struct {
	offset int
	typ    string
}

// statedDecls reads every declaration the patterns find in text, which starts at
// base in the file, in one pass per pattern: identifier → its declarations.
// A match whose guard fails is dropped and the search goes on from the first
// position the guard could allow (statedGuard.next), so it hides no declaration
// that starts inside it and never re-reads a long word once per byte.
// The context is checked every statedCtxEvery searches; a cancelled scan
// returns what it has read so far.
func statedDecls(ctx context.Context, text string, base int, patterns []statedPattern) map[string][]statedDecl {
	out := map[string][]statedDecl{}
	searches := 0
	for _, p := range patterns {
		re := p.re.Re()
		id, typ := re.SubexpIndex("id"), re.SubexpIndex("typ")
		for pos := 0; pos < len(text); searches++ {
			if searches%statedCtxEvery == 0 && ctx.Err() != nil {
				return out
			}
			m := re.FindStringSubmatchIndex(text[pos:])
			if m == nil {
				break
			}
			start, end := pos+m[0], pos+m[1]
			if !p.guard.allows(text, start) {
				pos = p.guard.next(text, start)
				continue
			}
			if m[2*id] >= 0 && m[2*typ] >= 0 {
				name := text[pos+m[2*id] : pos+m[2*id+1]]
				out[name] = append(out[name], statedDecl{offset: base + start, typ: text[pos+m[2*typ] : pos+m[2*typ+1]]})
			}
			if end == start {
				end++
			}
			pos = end
		}
	}
	return out
}

// applyStatedTypes rewrites the shape of each call made on a local whose type the
// source states into a call on that type. It runs for the languages above and
// changes nothing for any other.
//
// Each scope's text is read once, into identifier → declared types, however many
// receivers it holds; the file's fields likewise. The context is checked every
// statedCtxEvery tags and every statedCtxEvery searches of a scan, and at most statedReceiverCap receivers are read per file,
// so a generated file of a million calls costs a bounded, linear pass. A
// receiver's scope comes from one walk of the tree (statedScopes), not from a
// descent per receiver: a descent reads a node's children one by one, so in a
// method of n statements n descents cost n².
func (p *genericParser) applyStatedTypes(ctx context.Context, tree *ts.Tree, src []byte, tags []ts.Tag, facts *shapeFacts) {
	rule, ok := statedTypes[p.entry.Name]
	if !ok || tree == nil || facts == nil {
		return
	}
	defer recoverPanic()
	root := tree.RootNode()
	var scopes []statedScope
	scopesRead := false

	scopeDecls := map[uint32]map[string][]statedDecl{}
	var fileDecls map[string][]statedDecl
	receivers := 0

	for i, tag := range tags {
		if i%statedCtxEvery == 0 && ctx.Err() != nil {
			return
		}
		if !isCallTag(tag.Kind) {
			continue
		}
		at := tag.NameRange.StartByte
		shape, ok := facts.calls[at]
		if !ok || shape.notCall || (shape.kind != model.ReceiverValue && shape.kind != model.ReceiverName) || !plainIdentifier.MatchString(shape.receiver) {
			continue
		}
		if receivers++; receivers > statedReceiverCap {
			return
		}
		if !scopesRead {
			if scopes, ok = p.statedScopes(ctx, root, rule.scopes); !ok {
				return
			}
			scopesRead = true
		}
		var scope *ts.Node
		if j := innermostStatedScope(scopes, at, tag.NameRange.EndByte); j >= 0 {
			scope = scopes[j].node
		}
		found := map[string]struct{}{}
		if scope != nil {
			decls, ok := scopeDecls[scope.StartByte()]
			if !ok {
				scopeStart := min(int(scope.StartByte()), len(src))
				scopeEnd := min(int(scope.EndByte()), len(src))
				decls = statedDecls(ctx, string(src[scopeStart:scopeEnd]), scopeStart, rule.patterns)
				if ctx.Err() != nil {
					return
				}
				scopeDecls[scope.StartByte()] = decls
			}
			for _, d := range decls[shape.receiver] {
				if d.offset < int(at) {
					found[d.typ] = struct{}{}
				}
			}
		}
		if len(found) == 0 && len(rule.fields) > 0 {
			if fileDecls == nil {
				fileDecls = statedDecls(ctx, string(src), 0, rule.fields)
				if ctx.Err() != nil {
					return
				}
			}
			for _, d := range fileDecls[shape.receiver] {
				if d.offset < int(at) {
					found[d.typ] = struct{}{}
				}
			}
		}
		if len(found) != 1 {
			continue
		}
		for typ := range found {
			facts.calls[at] = callShape{kind: model.ReceiverType, receiver: typ}
		}
	}
}

// statedScope is one scope node of a statedTypeRule, with the index of the
// innermost scope that encloses it (-1 for none).
type statedScope struct {
	node       *ts.Node
	start, end uint32
	parent     int
}

// statedScopes lists the nodes whose type is in scopes, in source order, each
// with its enclosing scope, in one walk of the tree. It reports false when ctx
// ended during the walk.
func (p *genericParser) statedScopes(ctx context.Context, root *ts.Node, scopes map[string]bool) ([]statedScope, bool) {
	type item struct {
		n      *ts.Node
		parent int
	}
	var out []statedScope
	stack := []item{{root, -1}}
	for visited := 1; len(stack) > 0; visited++ {
		if visited%statedCtxEvery == 0 && ctx.Err() != nil {
			return nil, false
		}
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		parent := it.parent
		if scopes[it.n.Type(p.lang)] {
			out = append(out, statedScope{node: it.n, start: it.n.StartByte(), end: it.n.EndByte(), parent: it.parent})
			parent = len(out) - 1
		}
		// Children go on in reverse so they come off in source order.
		kids := it.n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			if c := kids[i]; c != nil {
				stack = append(stack, item{c, parent})
			}
		}
	}
	return out, true
}

// innermostStatedScope is the index of the smallest scope holding [start,
// end), or -1.
// Tree nodes nest or are disjoint, so every scope holding the range encloses
// the last scope that starts at or before it: the answer is on that scope's
// chain of parents.
func innermostStatedScope(scopes []statedScope, start, end uint32) int {
	i := sort.Search(len(scopes), func(i int) bool { return scopes[i].start > start }) - 1
	for i >= 0 && scopes[i].end < end {
		i = scopes[i].parent
	}
	return i
}
