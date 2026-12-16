package pattern

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	ts "github.com/odvcencio/gotreesitter"
)

// defaultParseMicros bounds the parse of a snippet or a rewritten file.
const defaultParseMicros = 2_000_000

// Limits bound one search.
type Limits struct {
	// MaxFiles is the most files read.
	MaxFiles int
	// MaxMatches is the most matches kept.
	MaxMatches int
	// MaxFileBytes is the largest file searched; a larger one is skipped.
	MaxFileBytes int64
	// FileTimeout bounds the parse and the match of one file.
	FileTimeout time.Duration
	// MaxNodes bounds the node visits and comparisons spent on one file.
	MaxNodes int
	// Total bounds the whole search.
	Total time.Duration
}

// DefaultLimits are the bounds a search runs under unless told otherwise.
func DefaultLimits() Limits {
	return Limits{
		MaxFiles:     5000,
		MaxMatches:   200,
		MaxFileBytes: 1 << 20,
		FileTimeout:  2 * time.Second,
		MaxNodes:     2_000_000,
		Total:        30 * time.Second,
	}
}

// normalized fills every unset bound from DefaultLimits.
func (l Limits) normalized() Limits {
	d := DefaultLimits()
	if l.MaxFiles <= 0 {
		l.MaxFiles = d.MaxFiles
	}
	if l.MaxMatches <= 0 {
		l.MaxMatches = d.MaxMatches
	}
	if l.MaxFileBytes <= 0 {
		l.MaxFileBytes = d.MaxFileBytes
	}
	if l.FileTimeout <= 0 {
		l.FileTimeout = d.FileTimeout
	}
	if l.MaxNodes <= 0 {
		l.MaxNodes = d.MaxNodes
	}
	if l.Total <= 0 {
		l.Total = d.Total
	}
	return l
}

// Match is one place the pattern matched.
type Match struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	EndLine int    `json:"end_line"`
	// Start and End are the byte offsets of the matched text in the file.
	Start int `json:"start"`
	End   int `json:"end"`
	// Text is the matched source text.
	Text string `json:"text"`
	// Captures holds the text each named placeholder matched.
	Captures map[string]string `json:"captures,omitempty"`
}

// Skip is a file the search did not search, and why.
type Skip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Result is what a search found.
type Result struct {
	Matches []Match `json:"matches"`
	// Files is the number of files searched.
	Files int `json:"files"`
	// Truncated is true when a bound stopped the search, or kept a file from
	// being searched in full: there may be matches the result does not hold.
	Truncated bool `json:"truncated"`
	// Reasons says which bounds were hit.
	Reasons []string `json:"truncated_reasons,omitempty"`
	Skipped []Skip   `json:"skipped,omitempty"`
	// Sources holds the bytes searched of each file with a match, for a
	// rewrite plan made from this result.
	Sources map[string][]byte `json:"-"`
}

// Search is one search in progress: feed it files with File, then read
// Result.
type Search struct {
	p       *Pattern
	lim     Limits
	start   time.Time
	stopped bool
	res     Result
	reasons map[string]bool
}

// NewSearch starts a search for p under lim (unset bounds take their
// defaults).
func NewSearch(p *Pattern, lim Limits) *Search {
	return &Search{p: p, lim: lim.normalized(), start: time.Now(), reasons: map[string]bool{},
		res: Result{Sources: map[string][]byte{}}}
}

func (s *Search) truncate(reason string) {
	s.res.Truncated = true
	if !s.reasons[reason] {
		s.reasons[reason] = true
		s.res.Reasons = append(s.res.Reasons, reason)
	}
}

// File searches one file. It returns false once the search has stopped (a
// bound was reached or ctx is done); the caller then feeds no more files.
func (s *Search) File(ctx context.Context, path string, data []byte) bool {
	if s.stopped {
		return false
	}
	if err := ctx.Err(); err != nil {
		s.truncate("cancelled: " + err.Error())
		s.stopped = true
		return false
	}
	if time.Since(s.start) > s.lim.Total {
		s.truncate(fmt.Sprintf("time: stopped after %s", s.lim.Total))
		s.stopped = true
		return false
	}
	if s.res.Files >= s.lim.MaxFiles {
		s.truncate(fmt.Sprintf("files: stopped after %d files", s.lim.MaxFiles))
		s.stopped = true
		return false
	}
	if int64(len(data)) > s.lim.MaxFileBytes {
		s.res.Skipped = append(s.res.Skipped, Skip{Path: path, Reason: fmt.Sprintf("over %d bytes", s.lim.MaxFileBytes)})
		s.truncate(fmt.Sprintf("file size: files over %d bytes were not searched", s.lim.MaxFileBytes))
		return true
	}
	s.res.Files++
	matches, why := s.p.matchFile(ctx, path, data, s.lim, s.lim.MaxMatches-len(s.res.Matches))
	if why != "" {
		s.res.Skipped = append(s.res.Skipped, Skip{Path: path, Reason: why})
		s.truncate(why)
	}
	if len(matches) > 0 {
		s.res.Sources[path] = data
	}
	s.res.Matches = append(s.res.Matches, matches...)
	if len(s.res.Matches) >= s.lim.MaxMatches {
		s.truncate(fmt.Sprintf("matches: stopped at %d matches", s.lim.MaxMatches))
		s.stopped = true
		return false
	}
	return true
}

// Result returns what the search found, in path and position order.
func (s *Search) Result() Result {
	r := s.res
	sort.SliceStable(r.Matches, func(i, j int) bool {
		if r.Matches[i].Path != r.Matches[j].Path {
			return r.Matches[i].Path < r.Matches[j].Path
		}
		return r.Matches[i].Start < r.Matches[j].Start
	})
	return r
}

// parseBounded parses src under a time limit.
func parseBounded(l *ts.Language, src []byte, micros uint64) (*ts.Tree, error) {
	ps := ts.NewParser(l)
	ps.SetTimeoutMicros(micros)
	tree, err := ps.Parse(src)
	if err != nil {
		return nil, err
	}
	if tree == nil || tree.RootNode() == nil {
		return nil, fmt.Errorf("no tree")
	}
	return tree, nil
}

// syntaxError reports whether the tree under n holds an error or a missing
// node, and the 1-based line of the first.
func syntaxError(n *ts.Node) (int, bool) {
	stack := []*ts.Node{n}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if c.IsError() || c.IsMissing() {
			return int(c.StartPoint().Row) + 1, true
		}
		kids := c.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, kids[i])
		}
	}
	if n.HasError() {
		return int(n.StartPoint().Row) + 1, true
	}
	return 0, false
}

// matcher is the state of matching one file.
type matcher struct {
	p        *Pattern
	src      []byte
	steps    int
	maxSteps int
	deadline time.Time
	over     string // why the file was not searched in full
	binds    map[string]string
	log      []string // bound names, in order, for undo
	runEnd   int
}

func (m *matcher) step() bool {
	if m.over != "" {
		return false
	}
	m.steps++
	if m.steps > m.maxSteps {
		m.over = fmt.Sprintf("nodes: a file needed more than %d node visits; it was searched in part", m.maxSteps)
		return false
	}
	if m.steps&1023 == 0 && time.Now().After(m.deadline) {
		m.over = "file time: a file took too long; it was searched in part"
		return false
	}
	return true
}

func (m *matcher) mark() int { return len(m.log) }

func (m *matcher) undo(mark int) {
	for len(m.log) > mark {
		delete(m.binds, m.log[len(m.log)-1])
		m.log = m.log[:len(m.log)-1]
	}
}

// bind records that placeholder i matched text; a name seen before must
// match the same text.
func (m *matcher) bind(i int, text string) bool {
	name := m.p.phs[i].name
	if name == "" {
		return true
	}
	if old, ok := m.binds[name]; ok {
		return old == text
	}
	m.binds[name] = text
	m.log = append(m.log, name)
	return true
}

func (m *matcher) text(n *ts.Node) string { return string(m.src[n.StartByte():n.EndByte()]) }

func (m *matcher) node(t *tnode, n *ts.Node) bool {
	if !m.step() {
		return false
	}
	if t.ph >= 0 {
		return m.bind(t.ph, m.text(n))
	}
	if n.Type(m.p.lang) != t.kind {
		return false
	}
	kids := significant(n, m.p.lang)
	if len(t.kids) == 0 {
		return len(kids) == 0 && m.text(n) == t.text
	}
	return m.seq(t.kids, kids, 0, 0, false)
}

// seq matches the templates ts against the nodes ns from i and j. With
// prefix, nodes may be left over; runEnd is then where the match ended.
func (m *matcher) seq(tl []*tnode, ns []*ts.Node, i, j int, prefix bool) bool {
	if !m.step() {
		return false
	}
	if i == len(tl) {
		if prefix || j == len(ns) {
			m.runEnd = j
			return true
		}
		return false
	}
	t := tl[i]
	if t.ph >= 0 && t.seq {
		for k := j; k <= len(ns); k++ {
			mk := m.mark()
			text := ""
			if k > j {
				text = string(m.src[ns[j].StartByte():ns[k-1].EndByte()])
			}
			if m.bind(t.ph, text) && m.seq(tl, ns, i+1, k, prefix) {
				return true
			}
			m.undo(mk)
			if m.over != "" {
				return false
			}
		}
		return false
	}
	if j < len(ns) {
		mk := m.mark()
		if m.node(t, ns[j]) && m.seq(tl, ns, i+1, j+1, prefix) {
			return true
		}
		m.undo(mk)
	}
	if t.onlySeq && m.over == "" {
		mk := m.mark()
		if m.bind(t.kids[0].ph, "") && m.seq(tl, ns, i+1, j, prefix) {
			return true
		}
		m.undo(mk)
	}
	return false
}

// matchFile finds up to room matches in one file. why is non-empty when the
// file was not searched in full.
func (p *Pattern) matchFile(ctx context.Context, path string, data []byte, lim Limits, room int) (out []Match, why string) {
	if room <= 0 {
		return nil, ""
	}
	tree, err := parseBounded(p.lang, data, uint64(lim.FileTimeout.Microseconds())) //nolint:gosec // G115: Search holds lim.normalized(), which makes FileTimeout positive
	if err != nil {
		return nil, "parse: " + err.Error()
	}
	defer tree.Release()
	if tree.ParseStoppedEarly() {
		why = "file time: a file could not be parsed in time; it was searched in part"
	}
	m := &matcher{p: p, src: data, maxSteps: lim.MaxNodes, deadline: time.Now().Add(lim.FileTimeout), binds: map[string]string{}}
	stack := []*ts.Node{tree.RootNode()}
	for len(stack) > 0 && len(out) < room {
		if ctx.Err() != nil {
			return out, "cancelled: " + ctx.Err().Error()
		}
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !m.step() {
			break
		}
		if p.core != nil {
			if n.Type(p.lang) == p.core.kind && p.atStatement(n) {
				m.binds, m.log = map[string]string{}, m.log[:0]
				if m.node(p.core, n) {
					out = append(out, m.match(path, n.StartByte(), n.EndByte(), n.StartPoint().Row, n.EndPoint().Row))
				}
			}
		} else {
			kids := significant(n, p.lang)
			for j := 0; j < len(kids) && len(out) < room; j++ {
				m.binds, m.log = map[string]string{}, m.log[:0]
				if m.seq(p.run, kids, 0, j, true) && m.runEnd > j {
					last := kids[m.runEnd-1]
					out = append(out, m.match(path, kids[j].StartByte(), last.EndByte(), kids[j].StartPoint().Row, last.EndPoint().Row))
				}
				if m.over != "" {
					break
				}
			}
		}
		if m.over != "" {
			break
		}
		kids := n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, kids[i])
		}
	}
	if m.over != "" {
		why = m.over
	}
	return out, why
}

// atStatement reports whether n may match a statement pattern: always for
// an expression pattern, and for a statement pattern only where n stands as
// a statement of its own.
func (p *Pattern) atStatement(n *ts.Node) bool {
	if !p.statement {
		return true
	}
	par := n.Parent()
	return par != nil && statementParents[par.Type(p.lang)]
}

func (m *matcher) match(path string, s, e uint32, sr, er uint32) Match {
	mt := Match{Path: path, Line: int(sr) + 1, EndLine: int(er) + 1, Start: int(s), End: int(e), Text: string(m.src[s:e])}
	if len(m.binds) > 0 {
		mt.Captures = make(map[string]string, len(m.binds))
		for k, v := range m.binds {
			mt.Captures[k] = v
		}
	}
	return mt
}

// Candidate is a file a search may read.
type Candidate struct {
	Path string
	Lang string
}

// Run searches the candidates of p's language whose path starts with within
// ("" for all), in path order, reading each with load. A file load cannot
// read is skipped and makes the result truncated: it may hold matches.
func Run(ctx context.Context, p *Pattern, cands []Candidate, within string, lim Limits, load func(path string) ([]byte, error)) Result {
	within = strings.TrimPrefix(strings.TrimSpace(within), "./")
	var paths []string
	for _, c := range cands {
		if c.Lang == p.Lang && (within == "" || strings.HasPrefix(c.Path, within)) {
			paths = append(paths, c.Path)
		}
	}
	sort.Strings(paths)
	s := NewSearch(p, lim)
	var unread []Skip
	for _, path := range paths {
		data, err := load(path)
		if err != nil {
			unread = append(unread, Skip{Path: path, Reason: "cannot be read: " + err.Error()})
			continue
		}
		if !s.File(ctx, path, data) {
			break
		}
	}
	res := s.Result()
	if len(unread) > 0 {
		res.Skipped = append(res.Skipped, unread...)
		res.Truncated = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("unread: %d file(s) could not be read", len(unread)))
	}
	return res
}
