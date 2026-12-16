package parse

import (
	"sort"
	"strings"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
)

// anchorCapture is the capture captureAnchoredSteps writes; nothing reads it.
const anchorCapture = "@_anchored"

// captureAnchoredSteps writes a capture on every step uncapturedBeforeAnchor
// finds, so that the matcher tries each child for it.
func captureAnchoredSteps(query string) string {
	steps := uncapturedBeforeAnchor(query)
	if len(steps) == 0 {
		return query
	}
	// A node's steps are listed when it closes, after those of the nodes
	// inside it; the capture is written in order of offset.
	sort.Slice(steps, func(i, j int) bool { return steps[i].end < steps[j].end })
	var b strings.Builder
	last := 0
	for _, s := range steps {
		b.WriteString(query[last:s.end])
		b.WriteString(" " + anchorCapture)
		last = s.end
	}
	b.WriteString(query[last:])
	return b.String()
}

// newQuery compiles a query as captureAnchoredSteps rewrites it, once per
// language and text for the life of the process.
//
// gotreesitter v0.59 analyses a query against the grammar's parse table the
// first time it runs (as C's ts_query_new does), which takes from a tenth of
// a second to ten seconds a language (Julia's definition query). The analysis
// is kept in the Query, so every parser of a language shares one: the
// registry's, its alternate route's, and each one a test builds. A Query is
// safe for concurrent use.
func newQuery(query string, lang *ts.Language) (*ts.Query, error) {
	key := queryKey{lang, query}
	if c, ok := compiledQueries.Load(key); ok {
		c := c.(compiledQuery)
		return c.q, c.err
	}
	q, err := ts.NewQuery(captureAnchoredSteps(query), lang)
	c, _ := compiledQueries.LoadOrStore(key, compiledQuery{q, err})
	return c.(compiledQuery).q, c.(compiledQuery).err
}

type queryKey struct {
	lang *ts.Language
	text string
}

type compiledQuery struct {
	q   *ts.Query
	err error
}

var compiledQueries sync.Map // queryKey -> compiledQuery

// qItem is one step of a query pattern as uncapturedBeforeAnchor reads it: a
// node, an alternation or a string, with whether a capture is written on it
// or anywhere inside it.
type qItem struct {
	text     string
	captured bool
	end      int // offset just past the step and its quantifier
}

// anchoredStep is a step uncapturedBeforeAnchor found: its text, and the
// offset a capture is written at.
type anchoredStep struct {
	text string
	end  int
}

// uncapturedBeforeAnchor lists the child steps of every pattern in a query
// that carry no capture and are followed by an anchor and another child
// step: `(function_attribute) . (identifier) @name`.
//
// gotreesitter v0.59's matcher binds a child step with no capture in it to the
// first child that matches it and does not try the others, so an anchor after
// it only holds when that first child is the one before the next step. `fn`
// with two attributes lost its name that way (hare), as did every `fun` but
// the first in an ERROR node (move). A capture on the step, even one nothing
// reads (`@_kw`), makes the matcher try each child.
func uncapturedBeforeAnchor(query string) []anchoredStep {
	var out []anchoredStep
	pos := 0
	n := len(query)
	skipSpace := func() {
		for pos < n {
			switch c := query[pos]; {
			case c == ' ' || c == '\t' || c == '\n' || c == '\r':
				pos++
			case c == ';':
				for pos < n && query[pos] != '\n' {
					pos++
				}
			default:
				return
			}
		}
	}
	// item reads one step at pos and returns it; it records offending steps
	// of every node it reads on the way.
	var item func() (qItem, bool)
	readSuffix := func(it *qItem) {
		for {
			at := pos
			skipSpace()
			if pos >= n {
				pos = at
				return
			}
			switch c := query[pos]; {
			case c == '*' || c == '+' || c == '?':
				pos++
			case c == '@':
				start := pos
				pos++
				for pos < n && !strings.ContainsRune(" \t\n\r()[]", rune(query[pos])) {
					pos++
				}
				it.captured = true
				it.text += " " + query[start:pos]
			default:
				pos = at
				return
			}
		}
	}
	item = func() (qItem, bool) {
		skipSpace()
		if pos >= n {
			return qItem{}, false
		}
		start := pos
		var it qItem
		switch c := query[pos]; c {
		case '"':
			pos++
			for pos < n && query[pos] != '"' {
				if query[pos] == '\\' {
					pos++
				}
				pos++
			}
			pos++
		case '(', '[':
			closer := byte(')')
			if c == '[' {
				closer = ']'
			}
			pos++
			skipSpace()
			if c == '(' && pos < n && query[pos] == '#' {
				// A predicate: read to its closing paren.
				depth := 1
				for pos < n && depth > 0 {
					switch query[pos] {
					case '(':
						depth++
					case ')':
						depth--
					case '"':
						pos++
						for pos < n && query[pos] != '"' {
							if query[pos] == '\\' {
								pos++
							}
							pos++
						}
					}
					pos++
				}
				return qItem{text: "#predicate", captured: true}, true
			}
			var kids []qItem
			var anchoredAfter []bool
			for {
				skipSpace()
				if pos >= n {
					break
				}
				if query[pos] == closer {
					pos++
					break
				}
				if query[pos] == '.' {
					pos++
					if len(kids) > 0 {
						anchoredAfter[len(anchoredAfter)-1] = true
					}
					continue
				}
				// A field name is part of the step it names.
				fieldStart := pos
				for pos < n && (query[pos] == '_' || query[pos] == '-' || query[pos] >= 'a' && query[pos] <= 'z' || query[pos] >= 'A' && query[pos] <= 'Z' || query[pos] >= '0' && query[pos] <= '9' || query[pos] == '/') {
					pos++
				}
				if pos < n && query[pos] == ':' {
					pos++
				} else if pos > fieldStart {
					// A bare word: the node's type, `_`, or a supertype path.
					w := qItem{text: query[fieldStart:pos]}
					readSuffix(&w)
					w.end = pos
					kids = append(kids, w)
					anchoredAfter = append(anchoredAfter, false)
					continue
				} else {
					pos = fieldStart
				}
				k, ok := item()
				if !ok {
					break
				}
				if k.text == "#predicate" {
					continue
				}
				kids = append(kids, k)
				anchoredAfter = append(anchoredAfter, false)
			}
			for _, k := range kids {
				if k.captured {
					it.captured = true
				}
			}
			if c == '(' {
				// kids[0] is the node type (or nothing for `(_)` read as a word).
				for i := 1; i+1 < len(kids); i++ {
					if anchoredAfter[i] && !kids[i].captured {
						out = append(out, anchoredStep{kids[i].text, kids[i].end})
					}
				}
			}
		default:
			for pos < n && !strings.ContainsRune(" \t\n\r()[]", rune(query[pos])) {
				pos++
			}
		}
		if it.text == "" {
			it.text = strings.Join(strings.Fields(query[start:pos]), " ")
		}
		readSuffix(&it)
		it.end = pos
		return it, true
	}
	for {
		if _, ok := item(); !ok {
			break
		}
	}
	return out
}
