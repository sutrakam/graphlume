// Package pattern is structural code search: a code snippet with
// placeholders, compiled to a template over the language's parse tree and
// matched against the parse trees of a project's files.
//
// # The snippet
//
// A snippet is ordinary code in the language searched, with placeholders:
//
//	$NAME     exactly one node; every $NAME in a snippet must match equal text
//	$_        exactly one node, not captured
//	$$$NAME   zero or more nodes in a row (arguments, statements, ...)
//	$$$       the same, not captured
//
// Placeholder names are upper case. "os.Remove($$$)" finds every call to
// os.Remove; "if err != nil { return nil }" finds that exact guard.
//
// A call snippet ending in ";" is a statement pattern: it matches the call only
// where it stands as a statement of its own, so its result is ignored.
// "os.Remove($P);" finds the calls whose error nobody reads. Without the ";"
// the call matches wherever it appears. Go and Python accept the ";" as well.
//
// # Bounds
//
// A search reads at most Limits.MaxFiles files, keeps at most
// Limits.MaxMatches matches, spends at most Limits.FileTimeout on one file and
// Limits.MaxNodes node visits on one file, and stops at Limits.Total. A search
// that stopped early says so (Result.Truncated, Result.Reasons): an answer
// with fewer matches than exist is never presented as complete.
//
// # Rewrite
//
// A rewrite is a plan, never a write: Plan computes each file's new content
// and refuses any file whose new content does not parse. Writing it is the
// caller's job, through the editor and its plan-token apply.
package pattern

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// MaxSnippetBytes bounds a snippet; a pattern is a few lines of code.
const MaxSnippetBytes = 4 << 10

// maxPlaceholders bounds the placeholders of one snippet.
const maxPlaceholders = 32

// wrappers are, per language, the contexts a snippet is tried in, in order:
// the first that parses without an error is the snippet's context.
var wrappers = map[string][][2]string{
	"go": {
		{"package p\nfunc _() {\n", "\n}\n"},
		{"package p\n", "\n"},
	},
	"python":     {{"", "\n"}},
	"javascript": {{"", "\n"}},
	"typescript": {{"", "\n"}},
	"tsx":        {{"", "\n"}},
}

// Languages lists the languages a snippet can be written in, sorted.
func Languages() []string {
	out := make([]string, 0, len(wrappers))
	for l := range wrappers {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// Supported reports whether lang is one of Languages.
func Supported(lang string) bool { _, ok := wrappers[lang]; return ok }

var (
	langMu    sync.Mutex
	langCache = map[string]*ts.Language{}
)

// language loads lang's grammar once.
func language(lang string) (*ts.Language, error) {
	langMu.Lock()
	defer langMu.Unlock()
	if l, ok := langCache[lang]; ok {
		return l, nil
	}
	blob := grammars.BlobByName(lang)
	if len(blob) == 0 {
		return nil, fmt.Errorf("pattern: no grammar for %q", lang)
	}
	l, err := grammars.LoadLanguage(lang, blob)
	if err != nil {
		return nil, fmt.Errorf("pattern: load grammar %q: %w", lang, err)
	}
	langCache[lang] = l
	return l, nil
}

// placeholder is one placeholder of a snippet.
type placeholder struct {
	name string // "" for $_ and $$$
	seq  bool
}

// tnode is one node of a compiled template.
type tnode struct {
	kind string
	text string // the node's text, compared when it has no children
	kids []*tnode
	ph   int  // index into Pattern.phs, or -1
	seq  bool // the placeholder is a sequence
	// onlySeq: the node's only child is a sequence placeholder, so the node
	// itself may be absent where the sequence is empty (an empty block has no
	// statement list).
	onlySeq bool
}

// Pattern is a compiled snippet.
type Pattern struct {
	// Lang is the language the snippet is written in.
	Lang string
	// Snippet is the snippet as given.
	Snippet string

	lang *ts.Language
	phs  []placeholder
	core *tnode   // one node, or nil when the snippet is a run of siblings
	run  []*tnode // the siblings, when core is nil
	// statement: the core is a call written as a statement, so it matches
	// only where it stands as one.
	statement bool
	names     map[string]bool // the captured placeholder names
}

var phRE = regexp.MustCompile(`\$\$\$([A-Z_][A-Z0-9_]*)?|\$([A-Z_][A-Z0-9_]*)`)

// phIdent is the identifier placeholder i stands as while the snippet is
// parsed: a name valid in every supported language and unlikely in real code.
func phIdent(i int) string { return "__glp" + strconv.Itoa(i) + "__" }

var phIdentRE = regexp.MustCompile(`^__glp([0-9]+)__$`)

// Errors a snippet is refused with.
var (
	ErrEmpty       = errors.New("pattern: the snippet is empty")
	ErrTooLarge    = fmt.Errorf("pattern: the snippet is over %d bytes", MaxSnippetBytes)
	ErrUnsupported = errors.New("pattern: language not supported")
	ErrNoParse     = errors.New("pattern: the snippet does not parse")
	ErrOnlyHoles   = errors.New("pattern: the snippet is only placeholders, so it would match everything")
)

// Compile compiles snippet, written in lang, to a Pattern.
func Compile(lang, snippet string) (*Pattern, error) {
	lang = strings.ToLower(strings.TrimSpace(lang))
	ctxs, ok := wrappers[lang]
	if !ok {
		return nil, fmt.Errorf("%w: %q (supported: %s)", ErrUnsupported, lang, strings.Join(Languages(), ", "))
	}
	if len(snippet) > MaxSnippetBytes {
		return nil, ErrTooLarge
	}
	body := strings.TrimSpace(snippet)
	if body == "" {
		return nil, ErrEmpty
	}
	if strings.Contains(body, "__glp") {
		return nil, fmt.Errorf("%w: the text __glp is reserved for placeholders", ErrNoParse)
	}
	p := &Pattern{Lang: lang, Snippet: snippet, names: map[string]bool{}}
	var tooMany bool
	body = phRE.ReplaceAllStringFunc(body, func(m string) string {
		if len(p.phs) >= maxPlaceholders {
			tooMany = true
			return m
		}
		ph := placeholder{}
		if strings.HasPrefix(m, "$$$") {
			ph.seq, ph.name = true, m[3:]
		} else {
			ph.name = m[1:]
		}
		if ph.name == "_" {
			ph.name = ""
		}
		if ph.name != "" {
			p.names[ph.name] = true
		}
		p.phs = append(p.phs, ph)
		return phIdent(len(p.phs) - 1)
	})
	if tooMany {
		return nil, fmt.Errorf("pattern: more than %d placeholders", maxPlaceholders)
	}
	// The span the template covers: a trailing ";" makes a statement pattern
	// and is not itself part of the template.
	spanBody := body
	if strings.HasSuffix(body, ";") {
		p.statement = true
		spanBody = strings.TrimRight(body, "; \t\r\n")
		if spanBody == "" {
			return nil, ErrEmpty
		}
	}
	l, err := language(lang)
	if err != nil {
		return nil, err
	}
	p.lang = l
	var firstErr string
	for _, w := range ctxs {
		src := []byte(w[0] + body + w[1])
		tree, perr := parseBounded(l, src, defaultParseMicros)
		if perr != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoParse, perr)
		}
		root := tree.RootNode()
		if line, bad := syntaxError(root); bad {
			if firstErr == "" {
				firstErr = fmt.Sprintf("near line %d of the snippet", max(1, line-strings.Count(w[0], "\n")))
			}
			tree.Release()
			continue
		}
		start := uint32(len(w[0]))                                    //nolint:gosec // G115: the snippet is bounded by MaxSnippetBytes
		err := p.build(root, src, start, start+uint32(len(spanBody))) //nolint:gosec // G115: as above
		tree.Release()
		if err != nil {
			return nil, err
		}
		return p, nil
	}
	return nil, fmt.Errorf("%w as %s (%s)", ErrNoParse, lang, firstErr)
}

// build finds the template in the parsed snippet: the node that spans exactly
// [s, e), or else the run of siblings that together do.
func (p *Pattern) build(root *ts.Node, src []byte, s, e uint32) error {
	n := root
	for {
		if n.StartByte() == s && n.EndByte() == e {
			break
		}
		var next *ts.Node
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c.StartByte() <= s && c.EndByte() >= e {
				next = c
				break
			}
		}
		if next == nil {
			// No one node: the snippet is a run of n's children.
			for _, c := range significant(n, p.lang) {
				if c.StartByte() >= s && c.EndByte() <= e {
					p.run = append(p.run, p.template(c, src))
				}
			}
			if len(p.run) == 0 {
				return fmt.Errorf("%w: no syntax node covers the snippet", ErrNoParse)
			}
			for _, t := range p.run {
				if t.ph < 0 {
					return nil
				}
			}
			return ErrOnlyHoles
		}
		n = next
	}
	// The innermost node with this span: a statement holding only a call is
	// the call.
	for {
		kids := significant(n, p.lang)
		if len(kids) != 1 || kids[0].StartByte() != s || kids[0].EndByte() != e {
			break
		}
		if phIdentRE.MatchString(n.Text(src)) {
			break
		}
		n = kids[0]
	}
	p.core = p.template(n, src)
	if p.core.ph >= 0 {
		return ErrOnlyHoles
	}
	if p.statement && !callLike(p.core.kind) {
		// Only a call can have its result ignored; any other expression
		// written as a statement matches wherever it appears.
		p.statement = false
	}
	return nil
}

// template converts a snippet node.
func (p *Pattern) template(n *ts.Node, src []byte) *tnode {
	t := &tnode{kind: n.Type(p.lang), text: n.Text(src), ph: -1}
	if m := phIdentRE.FindStringSubmatch(t.text); m != nil {
		i, _ := strconv.Atoi(m[1])
		if i < len(p.phs) {
			t.ph, t.seq = i, p.phs[i].seq
			return t
		}
	}
	for _, c := range significant(n, p.lang) {
		t.kids = append(t.kids, p.template(c, src))
	}
	if len(t.kids) == 1 && t.kids[0].ph >= 0 && t.kids[0].seq && n.IsNamed() {
		t.onlySeq = true
	}
	return t
}

// significant is n's children that a match compares: comments and statement
// terminators are left out.
func significant(n *ts.Node, l *ts.Language) []*ts.Node {
	out := make([]*ts.Node, 0, n.ChildCount())
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c.IsExtra() {
			continue
		}
		if !c.IsNamed() {
			switch c.Type(l) {
			case ";", "\n", "":
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// callLike reports whether a node kind is a call.
func callLike(kind string) bool {
	return strings.Contains(kind, "call") || strings.Contains(kind, "await")
}

// statementParents are the node kinds a call standing as a statement sits in.
var statementParents = map[string]bool{
	"expression_statement": true, "statement_list": true, "block": true, "module": true,
	"program": true, "statement_block": true, "source_file": true,
}
