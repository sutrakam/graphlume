// Package sandbox answers questions about one long text, so that a reader
// takes the lines it needs instead of the whole.
//
// It is given text and returns text: where long output is kept, and that its
// credentials are redacted, is internal/tee's part. Every answer is held to a
// size, whatever the shape of the input (one line of a megabyte included),
// and the same text and query always give the same bytes.
package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The questions that can be asked.
const (
	ModeSummary = "summary" // size, shape, both ends and the lines that report a failure
	ModeHead    = "head"
	ModeTail    = "tail"
	ModeLines   = "lines" // Count lines from Line
	ModeGrep    = "grep"  // lines matching Pattern, with their numbers
	ModeJSON    = "json"  // the value at the path in Pattern; the document's shape without one
)

// Modes are the modes in the order a refusal lists them.
var Modes = []string{ModeSummary, ModeHead, ModeTail, ModeLines, ModeGrep, ModeJSON}

// Bounds of one answer.
const (
	DefaultLines = 40
	MaxLines     = 400
	// MaxBytes is the most text one answer holds.
	MaxBytes = 8000
	// maxLineBytes is how much of one line is shown.
	maxLineBytes = 400

	summaryHead     = 5
	summaryTail     = 10
	summaryFailures = 10
	maxJSONKeys     = 60
	maxShapeBytes   = 3000
)

// ErrQuery is a question that cannot be asked of any text: the caller's to
// fix.
var ErrQuery = errors.New("invalid query")

// Query is one question.
type Query struct {
	Mode    string
	Pattern string // grep: an RE2 expression; json: a path such as packages[0].name
	Line    int    // lines, grep: the 1-based line to start from
	Count   int    // how many lines, DefaultLines when 0
}

// Result is the answer to one.
type Result struct {
	Text  string
	Lines int // lines in the whole text
	Bytes int
	// Matches is how many lines a grep matched from Line on.
	Matches int
	// Next is the line to continue from, 0 when nothing was left out.
	Next int
	// Cut says that something was shortened: a long line or a large value.
	Cut bool
}

// failure marks a line that reports one.
var failure = regexp.MustCompile(`(?i)\b(error|errors|fail|failed|failure|fatal|panic|exception|traceback|undefined|denied)\b`)

// Run answers q about text.
func Run(text string, q Query) (Result, error) {
	lines := split(text)
	res := Result{Lines: len(lines), Bytes: len(text)}
	if q.Line < 0 || q.Count < 0 {
		return res, fmt.Errorf("%w: line and count must not be negative", ErrQuery)
	}
	count := q.Count
	if count == 0 {
		count = DefaultLines
	}
	count = min(count, MaxLines)
	switch mode := q.Mode; mode {
	case "", ModeSummary:
		res.summary(lines, text)
	case ModeHead:
		res.span(lines, 1, count)
	case ModeTail:
		res.tail(lines, count)
	case ModeLines:
		start := max(1, q.Line)
		if start > len(lines) && len(lines) > 0 {
			return res, fmt.Errorf("%w: line %d is past the end; the text has %d lines", ErrQuery, start, len(lines))
		}
		res.span(lines, start, count)
	case ModeGrep:
		if q.Pattern == "" {
			return res, fmt.Errorf("%w: grep needs a pattern", ErrQuery)
		}
		re, err := regexp.Compile(q.Pattern)
		if err != nil {
			return res, fmt.Errorf("%w: %w", ErrQuery, err)
		}
		res.grep(lines, re, max(1, q.Line), count)
	case ModeJSON:
		return res, res.json(text, q.Pattern)
	default:
		return res, fmt.Errorf("%w: unknown mode %q", ErrQuery, mode)
	}
	return res, nil
}

func split(text string) []string {
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// row is line n as an answer shows it.
func (r *Result) row(n int, line string, at int) string {
	return strconv.Itoa(n) + ": " + r.clip(line, at) + "\n"
}

// clip shortens a long line to the part around byte at, saying how much of it
// is left out.
func (r *Result) clip(line string, at int) string {
	if len(line) <= maxLineBytes {
		return line
	}
	r.Cut = true
	from := max(0, min(at-maxLineBytes/4, len(line)-maxLineBytes))
	to := from + maxLineBytes
	for from > 0 && !utf8.RuneStart(line[from]) {
		from--
	}
	for to < len(line) && !utf8.RuneStart(line[to]) {
		to--
	}
	out := line[from:to]
	if from > 0 {
		out = fmt.Sprintf("[+%d bytes]…", from) + out
	}
	if to < len(line) {
		out += fmt.Sprintf("…[+%d bytes]", len(line)-to)
	}
	return out
}

func (r *Result) span(lines []string, start, count int) {
	var b strings.Builder
	for i := start - 1; i < len(lines); i++ {
		row := ""
		if i-(start-1) < count {
			row = r.row(i+1, lines[i], 0)
		}
		if row == "" || b.Len()+len(row) > MaxBytes {
			r.Next = i + 1
			break
		}
		b.WriteString(row)
	}
	r.Text = b.String()
}

// tail shows the last lines: when they are too long for one answer the
// earliest go first.
func (r *Result) tail(lines []string, count int) {
	var rows []string
	size := 0
	for i := len(lines) - 1; i >= 0 && len(rows) < count; i-- {
		row := r.row(i+1, lines[i], 0)
		if size += len(row); size > MaxBytes {
			break
		}
		rows = append(rows, row)
	}
	var b strings.Builder
	for i := len(rows) - 1; i >= 0; i-- {
		b.WriteString(rows[i])
	}
	r.Text = b.String()
}

func (r *Result) grep(lines []string, re *regexp.Regexp, start, count int) {
	var b strings.Builder
	shown := 0
	for i := start - 1; i < len(lines); i++ {
		m := re.FindStringIndex(lines[i])
		if m == nil {
			continue
		}
		r.Matches++
		if r.Next != 0 {
			continue
		}
		row := r.row(i+1, lines[i], m[0])
		if shown == count || b.Len()+len(row) > MaxBytes {
			r.Next = i + 1
			continue
		}
		b.WriteString(row)
		shown++
	}
	r.Text = b.String()
}

func (r *Result) summary(lines []string, text string) {
	var b strings.Builder
	if doc, err := decode(text); err == nil {
		b.WriteString("json: " + shape(doc) + "\n")
	}
	if len(lines) <= summaryHead+summaryTail {
		for i, l := range lines {
			b.WriteString(r.row(i+1, l, 0))
		}
		r.Text = b.String()
		return
	}
	for i := range summaryHead {
		b.WriteString(r.row(i+1, lines[i], 0))
	}
	tailFrom := len(lines) - summaryTail
	var hits []string
	total := 0
	for i := summaryHead; i < tailFrom; i++ {
		m := failure.FindStringIndex(lines[i])
		if m == nil {
			continue
		}
		if total++; len(hits) < summaryFailures {
			hits = append(hits, r.row(i+1, lines[i], m[0]))
		}
	}
	if total > 0 {
		fmt.Fprintf(&b, "-- %d line(s) between them name a failure; the first %d:\n%s", total, len(hits), strings.Join(hits, ""))
	}
	fmt.Fprintf(&b, "-- the last %d lines:\n", summaryTail)
	for i := tailFrom; i < len(lines); i++ {
		b.WriteString(r.row(i+1, lines[i], 0))
	}
	r.Text = b.String()
}

// decode reads text as one JSON object or array.
func decode(text string) (any, error) {
	t := strings.TrimSpace(text)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return nil, errors.New("the text is not a JSON object or array")
	}
	dec := json.NewDecoder(strings.NewReader(t))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("the text is not JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the text holds more than one JSON value; read it with lines or grep")
	}
	return doc, nil
}

func (r *Result) json(text, path string) error {
	doc, err := decode(text)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrQuery, err)
	}
	if strings.TrimSpace(path) == "" {
		r.Text = shape(doc) + "\n"
		return nil
	}
	v, err := at(doc, path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrQuery, err)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	r.Text = b.String()
	if len(r.Text) > MaxBytes {
		// A value cut in the middle reads as a whole one, so its shape is
		// answered instead, with which a narrower path can be asked.
		r.Cut = true
		r.Text = fmt.Sprintf("the value at %s is %d bytes; its shape: %s\n", path, b.Len(), shape(v))
	}
	return nil
}

// at walks a path of names and indexes: a.b[0]."odd.name".
func at(doc any, path string) (any, error) {
	steps, err := parsePath(path)
	if err != nil {
		return nil, err
	}
	seen := "the top"
	for _, st := range steps {
		if st.index >= 0 {
			list, ok := doc.([]any)
			if !ok {
				return nil, fmt.Errorf("%s is %s, not an array", seen, shape(doc))
			}
			if st.index >= len(list) {
				return nil, fmt.Errorf("%s has %d elements, so no [%d]", seen, len(list), st.index)
			}
			doc = list[st.index]
			seen = fmt.Sprintf("[%d]", st.index)
			continue
		}
		obj, ok := doc.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s is %s, not an object", seen, shape(doc))
		}
		if doc, ok = obj[st.name]; !ok {
			return nil, fmt.Errorf("%s has no %q; it is %s", seen, st.name, shape(obj))
		}
		seen = strconv.Quote(st.name)
	}
	return doc, nil
}

// step is a name, or an index when index is not negative.
type step struct {
	name  string
	index int
}

func parsePath(path string) ([]step, error) {
	p := strings.TrimPrefix(strings.TrimSpace(path), "$")
	var steps []step
	for p = strings.TrimPrefix(p, "."); p != ""; {
		switch p[0] {
		case '[':
			end := strings.IndexByte(p, ']')
			if end < 0 {
				return nil, fmt.Errorf("the path %q has no closing ]", path)
			}
			n, err := strconv.Atoi(p[1:end])
			if err != nil || n < 0 {
				return nil, fmt.Errorf("[%s] in the path %q is not an index", p[1:end], path)
			}
			steps = append(steps, step{index: n})
			p = p[end+1:]
		case '"':
			quoted, err := strconv.QuotedPrefix(p)
			if err != nil {
				return nil, fmt.Errorf("the path %q has an unfinished quoted name", path)
			}
			name, _ := strconv.Unquote(quoted)
			steps = append(steps, step{name: name, index: -1})
			p = p[len(quoted):]
		default:
			end := strings.IndexAny(p, ".[")
			if end < 0 {
				end = len(p)
			}
			if end == 0 {
				return nil, fmt.Errorf("the path %q has an empty name", path)
			}
			steps = append(steps, step{name: p[:end], index: -1})
			p = p[end:]
		}
		if strings.HasPrefix(p, ".") {
			if p = p[1:]; p == "" {
				return nil, fmt.Errorf("the path %q ends in a dot", path)
			}
		}
	}
	return steps, nil
}

// shape is one line saying what v is: an object's keys, sorted, with the kind
// of each; an array's length and its first element's shape.
func shape(v any) string {
	s := shapeTo(v, 3)
	if len(s) > maxShapeBytes {
		s = strings.ToValidUTF8(s[:maxShapeBytes], "") + "…"
	}
	return s
}

func shapeTo(v any, depth int) string {
	switch t := v.(type) {
	case map[string]any:
		if depth == 0 {
			return fmt.Sprintf("object(%d keys)", len(t))
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		more := ""
		if len(keys) > maxJSONKeys {
			more = fmt.Sprintf(", … %d more", len(keys)-maxJSONKeys)
			keys = keys[:maxJSONKeys]
		}
		for i, k := range keys {
			name := k
			if len(name) > 80 {
				name = strings.ToValidUTF8(name[:80], "") + "…"
			}
			keys[i] = name + ": " + shapeTo(t[k], depth-1)
		}
		return "{" + strings.Join(keys, ", ") + more + "}"
	case []any:
		if len(t) == 0 || depth == 0 {
			return fmt.Sprintf("array(%d)", len(t))
		}
		return fmt.Sprintf("array(%d) of %s", len(t), shapeTo(t[0], depth-1))
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "bool"
	}
	return "null"
}

// Failures counts the lines of text that report a failure.
func Failures(text string) int {
	n := 0
	for line := range strings.Lines(text) {
		if failure.MatchString(line) {
			n++
		}
	}
	return n
}
