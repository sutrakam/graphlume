package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Reads behind the question "are these all the uses of this field, constant,
// variable or type?".
//
// UnrecordedMentions asks the same of a function, where the use nobody
// recorded is the rare one (passed as a value). Of the other kinds many uses
// have no reference row at all: a field read, a type in a signature. So this
// read counts the uses on a line against the ones recorded there, reads more
// files, and leaves a name out of the count only where the text shows that it
// is no use.

const (
	// usesFileCap bounds how many files of one name are read. Past it the
	// answer says it did not look everywhere. The caller's deadline is the
	// bound that usually applies first.
	usesFileCap = 400

	// usesSample is how many places are returned.
	usesSample = 12
)

// UnrecordedUses reports the places name is used in code with fewer recorded
// references than uses. kind and lang are the definition's; defs are where the
// name is defined, and the first occurrence in each is the declaration. Only
// files that can reference a definition written in lang are read; an empty lang
// is every language that defines the name.
//
// Known is false when not every file that may hold the name was read and none
// of those read has such a place, or when the name has more recorded
// references than can be compared by line. It must be read as "not checked".
func (r *Registry) UnrecordedUses(ctx context.Context, runID int64, name, kind, lang string, defs []DefSpan) (UnrecordedMentions, error) {
	return r.unrecordedUses(ctx, runID, name, kind, lang, defs, false)
}

// UnrecordedWrites is UnrecordedUses for assignments alone: the lines that
// assign to name, or increment it, with no recorded write there. A line whose
// recorded reference is a read counts, because the index saw no write on it.
func (r *Registry) UnrecordedWrites(ctx context.Context, runID int64, name, kind, lang string, defs []DefSpan) (UnrecordedMentions, error) {
	return r.unrecordedUses(ctx, runID, name, kind, lang, defs, true)
}

func (r *Registry) unrecordedUses(ctx context.Context, runID int64, name, kind, lang string, defs []DefSpan, writes bool) (UnrecordedMentions, error) {
	phrase := ftsPhrase(name)
	if phrase == "" {
		return UnrecordedMentions{}, nil
	}
	lang = strings.ToLower(strings.TrimSpace(lang))
	langs := []string{lang}
	if lang == "" {
		var err error
		if langs, err = r.definitionLanguages(ctx, runID, name); err != nil {
			return UnrecordedMentions{}, err
		}
	}
	if lang == "" || containsLang(sourceLanguages, lang) {
		langs = ReferencingLanguages(langs)
	}
	recorded, ok, err := r.recordedUses(ctx, runID, name, writes)
	if err != nil || !ok {
		return UnrecordedMentions{}, err
	}

	args := []any{"content : " + phrase, runID}
	for _, l := range langs {
		args = append(args, l)
	}
	args = append(args, usesFileCap+1)
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, f.language, gl_file_blob(fb.zstd, fb.raw_len)
		  FROM files f
		  JOIN file_blobs fb ON fb.file_id = f.id
		 WHERE f.id IN (`+ftsMatchedFiles+`)
		   AND f.index_run_id = ?
		   AND f.language IN (`+strings.TrimSuffix(strings.Repeat("?,", len(langs)), ",")+`)
		 LIMIT ?`, args...)
	if err != nil {
		return UnrecordedMentions{}, fmt.Errorf("registry: uses of %q: %w", name, err)
	}
	defer rows.Close()

	out := UnrecordedMentions{Known: true, Complete: true}
	var places []Place
	for n := 0; rows.Next(); n++ {
		if n == usesFileCap {
			out.Complete = false
			break
		}
		var path, lang, text string
		if err := rows.Scan(&path, &lang, &text); err != nil {
			return UnrecordedMentions{}, fmt.Errorf("registry: uses of %q: scan: %w", name, err)
		}
		lines, sameLine, err := unrecordedLines(ctx, text, name, kind, lang, path, defs, recorded, writes)
		if err != nil {
			return UnrecordedMentions{}, fmt.Errorf("registry: uses of %q: %w", name, err)
		}
		for _, l := range lines {
			places = append(places, Place{Path: path, Line: l})
		}
		out.SameLine += sameLine
	}
	if err := rows.Err(); err != nil {
		return UnrecordedMentions{}, fmt.Errorf("registry: uses of %q: %w", name, err)
	}
	if !out.Complete && len(places) == 0 {
		return UnrecordedMentions{}, nil
	}
	sort.Slice(places, func(i, j int) bool {
		if places[i].Path != places[j].Path {
			return places[i].Path < places[j].Path
		}
		return places[i].Line < places[j].Line
	})
	out.Total = len(places)
	out.Sample = places[:min(len(places), usesSample)]
	return out, nil
}

// lineRecord is what the index holds for a name on one line.
type lineRecord struct {
	refs, edges map[int]bool // by column
	// proven is true when a compiler related this line to a definition of the
	// name. It read every use on the line; a relationship is stored once per
	// line, so the count of rows says nothing about how many there were.
	proven bool
}

func (l *lineRecord) covers(uses int) bool {
	return l != nil && (l.proven || uses <= max(len(l.refs), len(l.edges)))
}

// recordedUses reads the recorded references and relationships of name by
// line, or only the writes. ok is false when there are more than refLineCap of
// either.
func (r *Registry) recordedUses(ctx context.Context, runID int64, name string, writes bool) (map[Place]*lineRecord, bool, error) {
	refKind, edgeKind := "", ""
	if writes {
		refKind = " AND sr.kind = 'reference.write'"
		edgeKind = " AND e.kind = 'WRITES'"
	}
	out := map[Place]*lineRecord{}
	at := func(p Place) *lineRecord {
		l := out[p]
		if l == nil {
			l = &lineRecord{refs: map[int]bool{}, edges: map[int]bool{}}
			out[p] = l
		}
		return l
	}
	read := func(query string, add func(p Place, col int, compiler bool), args ...any) (bool, error) {
		rows, err := r.db.QueryContext(ctx, query, append(args, refLineCap+1)...)
		if err != nil {
			return false, fmt.Errorf("registry: recorded uses of %q: %w", name, err)
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var p Place
			var col int
			var compiler bool
			if err := rows.Scan(&p.Path, &p.Line, &col, &compiler); err != nil {
				return false, fmt.Errorf("registry: recorded uses of %q: scan: %w", name, err)
			}
			add(p, col, compiler)
			n++
		}
		return n <= refLineCap, rows.Err()
	}
	ok, err := read(`
		SELECT f.path, sr.start_line, sr.start_col, 0
		  FROM symbol_references sr INDEXED BY idx_refs_name_binding
		  JOIN files f ON f.id = sr.file_id
		 WHERE sr.index_run_id = ? AND sr.name = ?`+refKind+`
		 LIMIT ?`, func(p Place, col int, _ bool) { at(p).refs[col] = true }, runID, name)
	if err != nil || !ok {
		return nil, false, err
	}
	// From the definitions to their edges (CROSS JOIN keeps the order): read the
	// other way it walks every edge of the run.
	ok, err = read(`
		SELECT e.evidence_file, e.evidence_line, e.evidence_col, e.source = 'compiler'
		  FROM symbols d
		 CROSS JOIN edges_v e ON e.dst_id = d.id
		 WHERE d.index_run_id = ? AND d.name = ? AND +e.index_run_id = ?`+edgeKind+`
		 LIMIT ?`, func(p Place, col int, compiler bool) {
		l := at(p)
		l.edges[col] = true
		l.proven = l.proven || compiler
	}, runID, name, runID)
	if err != nil || !ok {
		return nil, false, err
	}
	return out, true, nil
}

// unrecordedLines returns the lines of one file that use name more often than
// the index recorded there, and how many uses share a line a compiler read
// with a use that has the row.
func unrecordedLines(ctx context.Context, text, name, kind, lang, path string, defs []DefSpan, recorded map[Place]*lineRecord, writes bool) (lines []int, sameLine int, err error) {
	pace := &pacer{ctx: ctx}
	found := codeOccurrences(pace, text, name, lang)
	if pace.err != nil || len(found) == 0 {
		return nil, 0, pace.err
	}
	declared := map[int]bool{} // index into found
	for _, d := range defs {
		if d.Path != path {
			continue
		}
		i := sort.Search(len(found), func(i int) bool { return found[i].line >= d.From })
		for i < len(found) && declared[i] {
			i++
		}
		if i < len(found) && found[i].line <= d.To {
			declared[i] = true
		}
	}
	imports := importLineSet(text)
	grammar := newUseGrammar(text, name, kind, lang)
	uses := map[int]int{}
	var order []int
	for i, o := range found {
		if !pace.step(len(name)) {
			return nil, 0, pace.err
		}
		if declared[i] || imports[o.line] || !grammar.isUse(o.at) || writes && !isWrite(text, name, kind, lang, o.at) {
			continue
		}
		if uses[o.line] == 0 {
			order = append(order, o.line)
		}
		uses[o.line]++
	}
	for _, l := range order {
		rec := recorded[Place{Path: path, Line: l}]
		switch {
		case !rec.covers(uses[l]):
			lines = append(lines, l)
		case rec.proven:
			sameLine += max(0, uses[l]-len(rec.edges))
		}
	}
	return lines, sameLine, nil
}

// pacer lets a scan of a large file notice that its time is up: it asks the
// context once for every so many bytes of work.
type pacer struct {
	ctx  context.Context
	work int
	err  error
}

const paceBytes = 64 << 10

// step records n bytes of work and is false once the context is done.
func (p *pacer) step(n int) bool {
	if p.work += n; p.work >= paceBytes && p.err == nil {
		p.work = 0
		p.err = p.ctx.Err()
	}
	return p.err == nil
}

// useGrammar tells a use from what the grammar of the language says is none.
// What it needs of the file it reads once: a name can occur in one file a
// hundred thousand times.
type useGrammar struct {
	text, name, kind, lang string

	packages map[string]bool // what a Go file calls the packages it imports

	// The line of the last occurrence asked about, and the first `)` at or
	// after the last receiver's line: len(text) when there is none.
	last, line, closing int
}

func newUseGrammar(text, name, kind, lang string) *useGrammar {
	g := &useGrammar{text: text, name: name, kind: kind, lang: lang, closing: -1}
	if lang == "go" && kind == "field" {
		g.packages = goPackageNames(text)
	}
	return g
}

// isUse leaves out an occurrence the grammar of the language says is no use of
// a definition of this kind. It is asked about the occurrences in order.
func (g *useGrammar) isUse(at int) bool {
	text := g.text
	if at >= 2 && text[at-2:at] == "</" { // the end of an element its opening tag used
		return false
	}
	if g.lang != "go" {
		return true
	}
	if g.kind == "field" {
		if g.packages[selectorBase(text[:at])] {
			return false // os.Args is a name of a package, never a field
		}
		// Go reaches a field through a selector or names it as a key of a
		// composite literal, and in no other way: a bare name is a local.
		before := strings.TrimRight(text[:at], " \t\r\n")
		after := strings.TrimLeft(text[at+len(g.name):], " \t")
		return strings.HasSuffix(before, ".") && !strings.HasSuffix(before, "..") ||
			strings.HasPrefix(after, ":") && !strings.HasPrefix(after, ":=")
	}
	// The receiver of a method belongs to the method's declaration.
	if j := strings.LastIndexByte(text[g.last:at], '\n'); j >= 0 {
		g.line = g.last + j + 1
	}
	g.last = at
	if !strings.HasPrefix(text[g.line:], "func (") {
		return true
	}
	if g.closing < g.line {
		g.closing = len(text)
		if j := strings.IndexByte(text[g.line:], ')'); j >= 0 {
			g.closing = g.line + j
		}
	}
	return g.closing == len(text) || at > g.closing
}

// isWrite reports whether the occurrence of name at at is assigned to, by a
// plain or compound assignment, an increment or a decrement. A declaration
// (`var x = 1`, `x := 1`), a keyword argument, a comparison and an assignment
// to an element of name are not writes of it.
func isWrite(text, name, kind, lang string, at int) bool {
	before := strings.TrimRight(text[:at], " \t")
	after := strings.TrimLeft(text[at+len(name):], " \t")
	prev := byte('\n')
	if before != "" {
		prev = before[len(before)-1]
	}
	selected := prev == '.' || prev == '@' || prev == '$' ||
		strings.HasSuffix(before, "->") || strings.HasSuffix(before, "::")
	if kind == "field" && needsSelector[lang] && !selected {
		return false
	}
	if strings.HasPrefix(after, "++") || strings.HasPrefix(after, "--") {
		return lang != "lua" && lang != "haskell" // where -- opens a comment
	}
	if !assigns(after) {
		return false
	}
	if selected {
		return true
	}
	// A bare name is assigned to at the start of a statement. After a word it is
	// declared (`int x = 1`), and after a comma or a parenthesis it can be a
	// keyword argument.
	if prev != '\n' && prev != ';' && prev != '{' && prev != '}' && prev != ')' {
		return false
	}
	line, _, _ := strings.Cut(after, "\n")
	return !strings.HasSuffix(strings.TrimSpace(line), ",")
}

// needsSelector are the languages that reach a field only through what holds
// it, so a bare name there is a local.
var needsSelector = map[string]bool{"go": true, "python": true, "javascript": true, "typescript": true, "tsx": true,
	"jsx": true, "vue": true, "svelte": true, "astro": true, "php": true, "ruby": true, "rust": true, "lua": true}

// assigns reports whether s opens with an assignment operator.
func assigns(s string) bool {
	i := 0
	for i < len(s) && i < 3 && strings.IndexByte("+-*/%&|^<>?", s[i]) >= 0 {
		i++
	}
	if i >= len(s) || s[i] != '=' {
		return false
	}
	// x <= y and x >= y compare; x <<= y and x >>= y assign.
	if op := s[:i]; op == "<" || op == ">" || op == "?" {
		return false
	}
	return i+1 == len(s) || s[i+1] != '=' && s[i+1] != '>' && s[i+1] != '~'
}

// selectorBase is x for text ending in `x.`, where x is a plain name and not
// itself selected from something, and "" otherwise.
func selectorBase(before string) string {
	before, ok := strings.CutSuffix(before, ".")
	if !ok {
		return ""
	}
	i := len(before)
	for i > 0 && identByte(before[i-1]) {
		i--
	}
	if i > 0 && (before[i-1] == '.' || before[i-1] == ')' || before[i-1] == ']') {
		return ""
	}
	return before[i:]
}

// goPackageNames is what a Go file calls each package it imports: the name it
// gives it, or else the last element of its path.
func goPackageNames(text string) map[string]bool {
	head := text
	if i := strings.Index(text, "\nfunc "); i >= 0 {
		head = text[:i]
	}
	out := map[string]bool{}
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "import "))
		alias, path, ok := strings.Cut(line, "\"")
		path, rest, closed := strings.Cut(path, "\"")
		if !ok || !closed || rest != "" && !strings.HasPrefix(strings.TrimSpace(rest), "//") {
			continue
		}
		name := strings.TrimSpace(alias)
		if name == "" {
			name = path[strings.LastIndexByte(path, '/')+1:]
		}
		if name != "" {
			out[name] = true
		}
	}
	return out
}

type occurrence struct{ line, at int }

// commentStyle is how a language writes a comment that is not a use. A
// language in none of the lists has only its comment-only lines skipped.
type commentStyle struct{ slash, hash, dash bool }

var (
	hashComments = map[string]bool{"python": true, "ruby": true, "perl": true, "r": true, "julia": true,
		"elixir": true, "bash": true, "powershell": true, "php": true, "hack": true}
	dashComments = map[string]bool{"lua": true, "haskell": true}
	noSlash      = map[string]bool{"python": true, "ruby": true, "perl": true, "r": true, "julia": true,
		"elixir": true, "bash": true, "powershell": true, "lua": true, "haskell": true, "ocaml": true,
		"clojure": true, "commonlisp": true, "erlang": true, "vb": true}
	// backtickStrings quote with a backtick, over several lines.
	backtickStrings = map[string]bool{"go": true, "javascript": true, "typescript": true, "tsx": true,
		"jsx": true, "vue": true, "svelte": true, "astro": true}
	// stringApostrophe quote strings with an apostrophe. Elsewhere it opens a
	// character, a lifetime or a type variable.
	stringApostrophe = map[string]bool{"python": true, "ruby": true, "perl": true, "r": true, "bash": true,
		"powershell": true, "php": true, "hack": true, "lua": true, "dart": true, "groovy": true,
		"javascript": true, "typescript": true, "tsx": true, "jsx": true, "vue": true, "svelte": true,
		"astro": true, "elixir": true, "erlang": true}
)

func commentStyleOf(lang string) commentStyle {
	return commentStyle{slash: !noSlash[lang], hash: hashComments[lang], dash: dashComments[lang]}
}

// codeOccurrences returns every place name occurs as a whole identifier
// outside a comment and outside the plain text of a string, in order. A name
// inside an interpolation (`${o.name}`, f"{o.name}", a Go template's
// {{.Name}}) is code.
//
// Where the text leaves a doubt (a quote that is not closed on its line) it is
// read as code: an extra place is shown as unconfirmed, a missing one would
// let an answer claim to be complete.
//
// Every byte is read a fixed number of times, however the file is written. A
// scan that pace stopped returns what it had, and pace.err says so.
func codeOccurrences(pace *pacer, text, name, lang string) []occurrence {
	if name == "" || !strings.Contains(text, name) {
		return nil
	}
	style := commentStyleOf(lang)
	var out []occurrence
	line, start := 1, 0
	lineAt := func(from, to int) int { return line + strings.Count(text[from:to], "\n") }
	lineEnd := -1
	eol := func(i int) int { // asked in order, so the last answer holds until it is passed
		if i > lineEnd {
			lineEnd = len(text)
			if j := strings.IndexByte(text[i:], '\n'); j >= 0 {
				lineEnd = i + j
			}
		}
		return lineEnd
	}
	quotes := quoteScan{pace: pace, text: text, lang: lang}
	for i, from := 0, 0; i < len(text); {
		if !pace.step(i - from) {
			return out
		}
		from = i
		c := text[i]
		if i == start && !style.slash && !style.hash && !style.dash && commentOnly(text[i:eol(i)]) {
			i = eol(i)
			continue
		}
		switch {
		case c == '\n':
			line++
			i++
			start = i
		case style.slash && strings.HasPrefix(text[i:], "//"):
			i = eol(i)
		case style.slash && strings.HasPrefix(text[i:], "/*"):
			end := len(text)
			if j := strings.Index(text[i+2:], "*/"); j >= 0 {
				end = i + 2 + j + 2
			}
			line = lineAt(i, end)
			i = end
		case style.hash && c == '#' && (i == start || text[i-1] == ' ' || text[i-1] == '\t') &&
			!strings.HasPrefix(text[i:], "#["):
			i = eol(i)
		case style.dash && strings.HasPrefix(text[i:], "--"):
			i = eol(i)
		case c == '"' || c == '\'' || c == '`':
			end := quotes.end(i, eol(i))
			if end < 0 {
				i++
				continue
			}
			inside := newInterpolation(text, i, lang)
			for j := i + 1; j < end; {
				k := strings.Index(text[j:end], name)
				if k < 0 {
					break
				}
				k += j
				if !pace.step(k + len(name) - j) {
					return out
				}
				if wholeIdentifier(text, k, name, lang, true) && inside.at(k) {
					line = lineAt(i, k)
					i = k
					out = append(out, occurrence{line: line, at: k})
				}
				j = k + len(name)
			}
			line = lineAt(i, end)
			i = end
		case c == name[0] && strings.HasPrefix(text[i:], name) && wholeIdentifier(text, i, name, lang, false):
			out = append(out, occurrence{line: line, at: i})
			i += len(name)
		default:
			i++
		}
	}
	return out
}

// quoteScan finds where the strings of a file end.
type quoteScan struct {
	pace       *pacer
	text, lang string

	// open is, for each quote, the offset before which a scan found no closing
	// one. A later quote of the kind in that stretch was passed as escaped, so
	// a scan from it reads the same characters and finds none either.
	open [128]int
}

// end is the offset past the string that opens at i, or -1 when the quote
// opens none. eol is the end of its line.
func (s *quoteScan) end(i, eol int) int {
	text, q := s.text, s.text[i]
	if i < s.open[q] {
		return -1
	}
	limit, escapes := eol, true
	if q == '`' {
		if !backtickStrings[s.lang] {
			return -1
		}
		limit, escapes = len(text), s.lang != "go"
	} else if i+2 < len(text) && text[i+1] == q && text[i+2] == q {
		if j := strings.Index(text[i+3:], text[i:i+3]); j >= 0 {
			return i + 3 + j + 3
		}
		return -1
	}
	if q == '\'' && !stringApostrophe[s.lang] {
		limit = min(eol, i+12) // the longest character escape
		if i+1 < eol && text[i+1] != '\\' {
			limit = min(eol, i+6) // one character, in up to four bytes
			if i+2 < eol && text[i+1] < 128 && text[i+2] != '\'' {
				return -1
			}
		}
	}
	for j := i + 1; j < limit; j++ {
		if !s.pace.step(1) {
			return -1
		}
		if escapes && text[j] == '\\' {
			j++
		} else if text[j] == q {
			return j + 1
		}
	}
	if limit == eol || q == '`' {
		s.open[q] = limit
	}
	return -1
}

// plainStrings are the languages whose strings hold text and nothing else.
var plainStrings = map[string]bool{"java": true, "c": true, "cpp": true, "objc": true, "cuda": true,
	"arduino": true, "lua": true, "haskell": true, "ocaml": true, "erlang": true, "clojure": true, "commonlisp": true}

// interpolation tells which places in one string are code. It is asked about
// them in order and reads the string once.
type interpolation struct {
	text        string
	begin, seen int    // where the string's text begins, and how far it was read
	open, close string // the marks around code; no open mark when there are none
	sigils      []string
	inside      bool // the last mark before seen is an open one
}

// newInterpolation is for the string whose opening quote is at i.
func newInterpolation(text string, i int, lang string) *interpolation {
	s := &interpolation{text: text, begin: i + 1, seen: i + 1}
	switch {
	case lang == "go": // no interpolation; the text of a template is read by name
		s.open, s.close = "{{", "}}"
	case plainStrings[lang] || backtickStrings[lang] && text[i] != '`':
	case lang == "swift":
		s.open, s.close = "\\(", ")"
	case lang == "php" || lang == "hack":
		s.open, s.close, s.sigils = "{", "}", []string{"->", "$"}
	default:
		s.open, s.close, s.sigils = "{", "}", []string{"$"}
	}
	return s
}

// at reports whether the place k in the string is code.
func (s *interpolation) at(k int) bool {
	if s.open == "" {
		return false
	}
	for ; s.seen < k; s.seen++ {
		switch rest := s.text[s.seen:k]; {
		case strings.HasPrefix(rest, s.open):
			s.inside = true
		case strings.HasPrefix(rest, s.close):
			s.inside = false
		}
	}
	for _, sigil := range s.sigils {
		if strings.HasSuffix(s.text[s.begin:k], sigil) {
			return true
		}
	}
	return s.inside
}

// wholeIdentifier reports whether name at i is not part of a longer name. A
// `$` in front belongs to the name in ECMAScript, marks an interpolation in a
// string and a variable in a shell, and in PHP is a local unless a class is
// named before it (`self::$name`).
func wholeIdentifier(text string, i int, name, lang string, inString bool) bool {
	if end := i + len(name); end < len(text) && identByte(text[end]) {
		return false
	}
	if i == 0 || !identByte(text[i-1]) {
		return true
	}
	if text[i-1] != '$' {
		return false
	}
	switch lang {
	case "php", "hack":
		return strings.HasSuffix(text[:i-1], "::")
	case "bash", "perl", "powershell":
		return true
	}
	return inString
}
