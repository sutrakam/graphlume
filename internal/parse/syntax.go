package parse

import (
	"context"
	"sync"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// # A plain copy of a file's syntax tree
//
// The route readers of internal/analyze/api read a framework's routing DSL: a
// call, the chain it is the end of, its arguments and the block it opens. Those
// are shapes of the syntax tree, and a reader that matches one trimmed line
// loses every declaration written over two. Syntax hands such a reader the
// tree as plain values, so it holds no parser memory and needs no grammar
// handle of its own.
//
// It is a second parse of the file, paid only for the few files a reader has
// already recognised as a routes file. The parse runs under the same time and
// size limits as any other, and a file the grammar could not read to its end
// returns no tree: a reader then falls back to what it did before, instead of
// reading routes out of half a file.

// SyntaxNode is one node of a syntax tree.
type SyntaxNode struct {
	// Type is the grammar's name for the node ("call", "argument_list", "(").
	Type string
	// Field is the name the parent gives this child ("receiver", "arguments"),
	// empty when it has none.
	Field string
	// Named is false for punctuation and keywords.
	Named bool
	// Start and End are byte offsets into the source; Line and EndLine are
	// 1-based.
	Start, End    int
	Line, EndLine int
	Children      []*SyntaxNode
	// Error marks a node the grammar could not read (an ERROR node, or one it
	// had to invent to go on).
	Error bool
}

// Text is the node's source text.
func (n *SyntaxNode) Text(src []byte) string {
	if n == nil || n.Start < 0 || n.End > len(src) || n.Start > n.End {
		return ""
	}
	return string(src[n.Start:n.End])
}

// Child returns the first child the parent names field, or nil.
func (n *SyntaxNode) Child(field string) *SyntaxNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Field == field {
			return c
		}
	}
	return nil
}

// NamedChildren returns the children that are not punctuation or comments.
func (n *SyntaxNode) NamedChildren() []*SyntaxNode {
	if n == nil {
		return nil
	}
	out := make([]*SyntaxNode, 0, len(n.Children))
	for _, c := range n.Children {
		if c.Named && c.Type != "comment" {
			out = append(out, c)
		}
	}
	return out
}

// FirstOfType returns the first direct child of one of the given types.
func (n *SyntaxNode) FirstOfType(types ...string) *SyntaxNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		for _, t := range types {
			if c.Type == t {
				return c
			}
		}
	}
	return nil
}

// syntaxMaxNodes bounds the copy. A routes file is small; a file past this is
// not one a reader should walk.
const syntaxMaxNodes = 400_000

var (
	syntaxMu      sync.Mutex
	syntaxParsers = map[string]*genericParser{}
)

func syntaxParser(language string) *genericParser {
	syntaxMu.Lock()
	defer syntaxMu.Unlock()
	if p, ok := syntaxParsers[language]; ok {
		return p
	}
	var p *genericParser
	if entry := grammarset.DetectLanguageByName(language); entry != nil {
		p = newGenericParser(*entry, defaultParserConfig)
		if p.initErr != nil {
			p = nil
		}
	}
	syntaxParsers[language] = p
	return p
}

// Syntax parses src as language and returns its tree. ok is false when there
// is no grammar for the language, the source is over the size limit, the parse
// failed or stopped before the end, or the tree is too large to copy.
func Syntax(ctx context.Context, language string, src []byte) (root *SyntaxNode, ok bool) {
	p := syntaxParser(language)
	if p == nil || len(src) == 0 || len(src) > p.cfg.maxSourceBytes {
		return nil, false
	}
	defer func() {
		// A grammar runtime fault on a file this repository did not write is
		// that file's problem alone.
		if recover() != nil {
			root, ok = nil, false
		}
	}()
	by, tree, stop, err := p.parseTree(ctx, src)
	if err != nil || tree == nil {
		return nil, false
	}
	defer tree.Release()
	if stop.early || tree.RootNode() == nil {
		return nil, false
	}
	budget := syntaxMaxNodes
	root = copySyntax(tree.RootNode(), by.lang, "", &budget)
	if budget < 0 || root == nil {
		return nil, false
	}
	return root, true
}

func copySyntax(n *ts.Node, lang *ts.Language, field string, budget *int) *SyntaxNode {
	*budget--
	if *budget < 0 || n == nil {
		return nil
	}
	sp, ep := n.StartPoint(), n.EndPoint()
	out := &SyntaxNode{
		Type: n.Type(lang), Field: field, Named: n.IsNamed(),
		Start: int(n.StartByte()), End: int(n.EndByte()),
		Line: int(sp.Row) + 1, EndLine: int(ep.Row) + 1,
		Error: n.IsError() || n.IsMissing(),
	}
	count := n.ChildCount()
	if count > 0 {
		out.Children = make([]*SyntaxNode, 0, count)
	}
	for i := 0; i < count; i++ {
		c := copySyntax(n.Child(i), lang, n.FieldNameForChild(i, lang), budget)
		if c == nil {
			if *budget < 0 {
				return nil
			}
			continue
		}
		out.Children = append(out.Children, c)
	}
	return out
}
