package pattern

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Rewriter turns each match of a pattern into replacement text: the rewrite
// template with each $NAME and $$$NAME replaced by what that placeholder
// matched.
type Rewriter struct {
	p    *Pattern
	tmpl string
}

// ErrRewrite is the class of a refused rewrite template.
var ErrRewrite = errors.New("pattern: rewrite")

// Rewriter compiles a rewrite template for p. Every placeholder it names must
// be a named placeholder of p's snippet.
func (p *Pattern) Rewriter(template string) (*Rewriter, error) {
	if len(template) > MaxSnippetBytes {
		return nil, fmt.Errorf("%w: the template is over %d bytes", ErrRewrite, MaxSnippetBytes)
	}
	tmpl := strings.TrimSpace(template)
	if p.statement {
		// The match is the call, not the statement: its ";" stays in place.
		tmpl = strings.TrimRight(tmpl, "; \t")
	}
	for _, m := range phRE.FindAllStringSubmatch(tmpl, -1) {
		name := m[1] + m[2]
		if name == "" || name == "_" {
			return nil, fmt.Errorf("%w: %s captures nothing, so the template cannot use it", ErrRewrite, m[0])
		}
		if !p.names[name] {
			return nil, fmt.Errorf("%w: the template uses %s, which the snippet does not capture", ErrRewrite, m[0])
		}
	}
	return &Rewriter{p: p, tmpl: tmpl}, nil
}

// replacement is the template filled in from one match.
func (r *Rewriter) replacement(m Match) string {
	return phRE.ReplaceAllStringFunc(r.tmpl, func(s string) string {
		name := strings.TrimLeft(s, "$")
		return m.Captures[name]
	})
}

// FileRewrite is one file of a rewrite plan.
type FileRewrite struct {
	Path string `json:"path"`
	// Sites is the number of matches replaced.
	Sites int `json:"sites"`
	// Lines are the first lines of the replaced matches.
	Lines  []int  `json:"lines"`
	Before []byte `json:"-"`
	After  []byte `json:"-"`
	// Refused says why this file cannot be rewritten: its new content does
	// not parse. Empty when it can.
	Refused string `json:"refused,omitempty"`
}

// Plan is a rewrite computed and not written.
type Plan struct {
	Files []FileRewrite `json:"files"`
	// Overlapping is the number of matches left out because they lie inside
	// another match of the same file.
	Overlapping int `json:"overlapping,omitempty"`
}

// Applyable reports whether every file of the plan passed the parse gate.
func (pl Plan) Applyable() bool {
	if len(pl.Files) == 0 {
		return false
	}
	for _, f := range pl.Files {
		if f.Refused != "" {
			return false
		}
	}
	return true
}

// Plan computes the rewrite of res's matches. Nothing is written: each
// file's new content is returned, and a file whose new content does not
// parse is marked Refused.
func (r *Rewriter) Plan(res Result) Plan {
	byPath := map[string][]Match{}
	var paths []string
	for _, m := range res.Matches {
		if _, ok := byPath[m.Path]; !ok {
			paths = append(paths, m.Path)
		}
		byPath[m.Path] = append(byPath[m.Path], m)
	}
	sort.Strings(paths)
	gate := ParseGate(r.p.Lang)
	var pl Plan
	for _, path := range paths {
		src, ok := res.Sources[path]
		if !ok {
			continue
		}
		ms := byPath[path]
		sort.Slice(ms, func(i, j int) bool { return ms[i].Start < ms[j].Start })
		var kept []Match
		end := -1
		for _, m := range ms {
			if m.Start < end {
				pl.Overlapping++
				continue
			}
			kept = append(kept, m)
			end = m.End
		}
		var b strings.Builder
		at := 0
		fr := FileRewrite{Path: path, Before: src}
		for _, m := range kept {
			b.Write(src[at:m.Start])
			b.WriteString(r.replacement(m))
			at = m.End
			fr.Sites++
			fr.Lines = append(fr.Lines, m.Line)
		}
		b.Write(src[at:])
		fr.After = []byte(b.String())
		if err := gate(fr.After); err != nil {
			fr.Refused = err.Error()
		}
		pl.Files = append(pl.Files, fr)
	}
	return pl
}

// ParseGate returns the check a rewritten file of lang must pass before it is
// written: it parses without an error.
func ParseGate(lang string) func(after []byte) error {
	return func(after []byte) error {
		l, err := language(lang)
		if err != nil {
			return err
		}
		tree, err := parseBounded(l, after, defaultParseMicros)
		if err != nil {
			return fmt.Errorf("the rewritten file could not be parsed: %w", err)
		}
		defer tree.Release()
		if tree.ParseStoppedEarly() {
			return errors.New("the rewritten file could not be parsed in time")
		}
		if line, bad := syntaxError(tree.RootNode()); bad {
			return fmt.Errorf("the rewritten file does not parse as %s (line %d)", lang, line)
		}
		return nil
	}
}

// Diff is the file's change as one unified-diff hunk: from the first changed
// line to the last, with up to three lines of context on each side.
func (f FileRewrite) Diff() string {
	b := strings.Split(string(f.Before), "\n")
	a := strings.Split(string(f.After), "\n")
	pre := 0
	for pre < len(b) && pre < len(a) && b[pre] == a[pre] {
		pre++
	}
	if pre == len(b) && len(a) == len(b) {
		return ""
	}
	suf := 0
	for suf < len(b)-pre && suf < len(a)-pre && b[len(b)-1-suf] == a[len(a)-1-suf] {
		suf++
	}
	const ctxLines = 3
	from := max(0, pre-ctxLines)
	bEnd := min(len(b), len(b)-suf+ctxLines)
	aEnd := min(len(a), len(a)-suf+ctxLines)
	var out strings.Builder
	fmt.Fprintf(&out, "--- a/%s\n+++ b/%s\n@@ -%d,%d +%d,%d @@\n", f.Path, f.Path, from+1, bEnd-from, from+1, aEnd-from)
	for i := from; i < pre; i++ {
		out.WriteString(" " + b[i] + "\n")
	}
	for i := pre; i < len(b)-suf; i++ {
		out.WriteString("-" + b[i] + "\n")
	}
	for i := pre; i < len(a)-suf; i++ {
		out.WriteString("+" + a[i] + "\n")
	}
	for i := len(b) - suf; i < bEnd; i++ {
		out.WriteString(" " + b[i] + "\n")
	}
	return out.String()
}
