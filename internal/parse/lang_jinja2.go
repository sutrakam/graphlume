package parse

import (
	"bytes"
	"context"
	"sort"

	ts "github.com/odvcencio/gotreesitter"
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
	textTagReaders["jinja2"] = jinja2Tags
}

// jinja2Head reads the start of the tag at i, `{% block title`: its keyword and
// where the identifier after it stands, start == end when there is none.
func jinja2Head(src []byte, i int) (word string, start, end int) {
	i += len("{%")
	if i < len(src) && (src[i] == '-' || src[i] == '+') {
		i++
	}
	space := func() {
		for i < len(src) && (src[i] == ' ' || src[i] >= '\t' && src[i] <= '\r') {
			i++
		}
	}
	space()
	at := i
	for i < len(src) && src[i] >= 'a' && src[i] <= 'z' {
		i++
	}
	word = string(src[at:i])
	at = i
	space()
	start, end = i, i
	if i > at && i < len(src) && isIdentStart(src[i]) {
		for end < len(src) && isIdentByte(src[end]) {
			end++
		}
	}
	return word, start, end
}

// jinja2EndRaw is where the tag that ends a raw block starts, from i on, or -1.
func jinja2EndRaw(src []byte, i int) int {
	for {
		next := bytes.Index(src[i:], []byte("{%"))
		if next < 0 {
			return -1
		}
		i += next
		if word, _, _ := jinja2Head(src, i); word == "endraw" {
			return i
		}
		i += len("{%")
	}
}

// jinja2Tags returns the macro and block definitions of a template, in one pass
// over its text: what is looked for ahead is jumped to, and never looked for
// again. It stops early when ctx is done, and its caller then drops the file.
func jinja2Tags(ctx context.Context, src []byte) []ts.Tag {
	starts := []int{0} // of each line
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	between := func(start, end int) ts.Range {
		point := func(at int) ts.Point {
			row := sort.SearchInts(starts, at+1) - 1
			return ts.Point{Row: clampU32(row), Column: clampU32(at - starts[row])}
		}
		return ts.Range{StartByte: clampU32(start), EndByte: clampU32(end), StartPoint: point(start), EndPoint: point(end)}
	}
	type openTag struct {
		word string
		tag  int
	}
	var tags []ts.Tag
	var open []openTag          // the tags still without their end, outermost first
	waiting := map[string]int{} // how many of them there are of each keyword
	closings := map[byte][]byte{'%': []byte("%}"), '#': []byte("#}"), '{': []byte("}}")}
	for i, steps := 0, 0; i+1 < len(src); {
		if steps++; steps%4096 == 0 && ctx.Err() != nil {
			return tags
		}
		closing := closings[src[i+1]]
		if src[i] != '{' || closing == nil {
			i++
			continue
		}
		size := bytes.Index(src[i+2:], closing)
		if size < 0 {
			break
		}
		end := i + 2 + size + 2
		if src[i+1] != '%' {
			i = end
			continue
		}
		word, from, to := jinja2Head(src[:end], i)
		switch word {
		case "raw":
			if end = jinja2EndRaw(src, end); end < 0 {
				return tags
			}
		case "macro", "block":
			if from == to {
				break
			}
			open = append(open, openTag{word, len(tags)})
			waiting[word]++
			tags = append(tags, ts.Tag{
				Kind: "definition.function", Name: string(src[from:to]),
				Range: between(i, end), NameRange: between(from, to),
			})
		case "endmacro", "endblock":
			// The innermost open tag of its kind; one left open inside it has no end.
			for kind := word[len("end"):]; waiting[kind] > 0; {
				last := open[len(open)-1]
				open = open[:len(open)-1]
				waiting[last.word]--
				if last.word == kind {
					t := &tags[last.tag]
					t.Range = between(int(t.Range.StartByte), end)
					break
				}
			}
		}
		i = end
	}
	return tags
}
