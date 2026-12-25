package parse

import (
	"bytes"
	"sort"
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Jinja2. What the index holds, see fixtures/langs/jinja2/expected.tsv:
//
//   - {% macro NAME(args) %} is a function named NAME;
//   - {% block NAME %} is a function named NAME.
//
// Each runs to its {% endmacro %} or {% endblock %}. The grammar gives a tag no
// parts, starts its node at the end of the tag before it, and loses the tags
// around a `{{ }}` in an HTML attribute, so the tags are read from the text
// (jinja2Tags) and not from the tree. The query is what makes the language one with
// definitions; what it matches is replaced.
//
// Not definitions: {% endmacro %}, {% endblock name %}, expressions
// (`{{ NAME() }}`), calls, `{# comments #}` and what stands in `{% raw %}`.
func init() {
	registerDefinitions("jinja2", `(jinja_expression) @name @definition.function`, true)
	sourceTagAdders["jinja2"] = jinja2Tags
}

// jinja2Tag is a tag with its keyword and the identifier after it, if any.
var jinja2Tag = relazy.New(`^\{%[-+]?\s*([a-z]+)(?:\s+([A-Za-z_][A-Za-z0-9_]*))?`)

// jinja2Tags returns the macro and block definitions of a template in place of
// what the query found.
func jinja2Tags(_ *ts.Node, _ *ts.Language, src []byte, _ []ts.Tag) []ts.Tag {
	starts := []int{0} // of each line
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	between := func(start, end int) ts.Range {
		point := func(at int) ts.Point {
			row := sort.SearchInts(starts, at+1) - 1
			return ts.Point{Row: uint32(row), Column: uint32(at - starts[row])}
		}
		return ts.Range{StartByte: uint32(start), EndByte: uint32(end), StartPoint: point(start), EndPoint: point(end)}
	}
	var tags []ts.Tag
	var open []int // the tags still without their end, outermost first
	raw := false
	for i := 0; i+1 < len(src); {
		if src[i] != '{' || src[i+1] != '%' && src[i+1] != '#' && src[i+1] != '{' {
			i++
			continue
		}
		closing := map[byte]string{'%': "%}", '#': "#}", '{': "}}"}[src[i+1]]
		size := bytes.Index(src[i+2:], []byte(closing))
		if size < 0 {
			break
		}
		end := i + 2 + size + 2
		m := jinja2Tag.FindSubmatchIndex(src[i:end])
		if src[i+1] != '%' || m == nil {
			if raw {
				end = i + 1
			}
			i = end
			continue
		}
		word := string(src[i+m[2] : i+m[3]])
		switch {
		case raw:
			raw = word != "endraw"
			if raw {
				end = i + 1
			}
		case word == "raw":
			raw = true
		case (word == "macro" || word == "block") && m[4] >= 0:
			open = append(open, len(tags))
			tags = append(tags, ts.Tag{
				Kind: "definition.function", Name: string(src[i+m[4] : i+m[5]]),
				Range: between(i, end), NameRange: between(i+m[4], i+m[5]),
			})
		case word == "endmacro" || word == "endblock":
			// The innermost open tag of its kind; one left open inside it has no end.
			for j := len(open) - 1; j >= 0; j-- {
				t := &tags[open[j]]
				if strings.Contains(string(src[t.Range.StartByte:t.NameRange.StartByte]), word[len("end"):]) {
					t.Range = between(int(t.Range.StartByte), end)
					open = open[:j]
					break
				}
			}
		}
		i = end
	}
	return tags
}
