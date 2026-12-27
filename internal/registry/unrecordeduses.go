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
	recorded, ok, err := r.recordedUses(ctx, runID, name)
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
		lines, sameLine := unrecordedLines(text, name, kind, lang, path, defs, recorded)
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
// line. ok is false when there are more than refLineCap of either.
func (r *Registry) recordedUses(ctx context.Context, runID int64, name string) (map[Place]*lineRecord, bool, error) {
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
		 WHERE sr.index_run_id = ? AND sr.name = ?
		 LIMIT ?`, func(p Place, col int, _ bool) { at(p).refs[col] = true }, runID, name)
	if err != nil || !ok {
		return nil, false, err
	}
	ok, err = read(`
		SELECT e.evidence_file, e.evidence_line, e.evidence_col, e.source = 'compiler'
		  FROM edges_v e
		  JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND d.index_run_id = ? AND d.name = ?
		 LIMIT ?`, func(p Place, col int, compiler bool) {
		l := at(p)
		l.edges[col] = true
		l.proven = l.proven || compiler
	}, runID, runID, name)
	if err != nil || !ok {
		return nil, false, err
	}
	return out, true, nil
}

// unrecordedLines returns the lines of one file that use name more often than
// the index recorded there, and how many uses share a line a compiler read
// with a use that has the row.
func unrecordedLines(text, name, kind, lang, path string, defs []DefSpan, recorded map[Place]*lineRecord) (lines []int, sameLine int) {
	found := codeOccurrences(text, name, lang)
	if len(found) == 0 {
		return nil, 0
	}
	declared := map[int]bool{} // index into found
	for _, d := range defs {
		if d.Path != path {
			continue
		}
		for i, o := range found {
			if o.line >= d.From && o.line <= d.To && !declared[i] {
				declared[i] = true
				break
			}
		}
	}
	imports := importLineSet(text)
	uses := map[int]int{}
	var order []int
	for i, o := range found {
		if declared[i] || imports[o.line] || !isUse(text, o.at, name, kind, lang) {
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
	return lines, sameLine
}

// isUse leaves out an occurrence the grammar of the language says is no use of
// a definition of this kind.
func isUse(text string, at int, name, kind, lang string) bool {
	if at >= 2 && text[at-2:at] == "</" { // the end of an element its opening tag used
		return false
	}
	if lang != "go" {
		return true
	}
	if kind == "field" {
		if q := selectorBase(text[:at]); q != "" && importsGoPackage(text, q) {
			return false // os.Args is a name of a package, never a field
		}
		// Go reaches a field through a selector or names it as a key of a
		// composite literal, and in no other way: a bare name is a local.
		before := strings.TrimRight(text[:at], " \t\r\n")
		after := strings.TrimLeft(text[at+len(name):], " \t")
		return strings.HasSuffix(before, ".") && !strings.HasSuffix(before, "..") ||
			strings.HasPrefix(after, ":") && !strings.HasPrefix(after, ":=")
	}
	// The receiver of a method belongs to the method's declaration.
	start := strings.LastIndexByte(text[:at], '\n') + 1
	if !strings.HasPrefix(text[start:], "func (") {
		return true
	}
	end := strings.IndexByte(text[start:], ')')
	return end < 0 || at > start+end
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

// importsGoPackage reports whether a Go file imports a package it calls name:
// under that name, or with that last path element.
func importsGoPackage(text, name string) bool {
	head := text
	if i := strings.Index(text, "\nfunc "); i >= 0 {
		head = text[:i]
	}
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "import "))
		alias, path, ok := strings.Cut(line, "\"")
		path, rest, closed := strings.Cut(path, "\"")
		if !ok || !closed || rest != "" && !strings.HasPrefix(strings.TrimSpace(rest), "//") {
			continue
		}
		alias = strings.TrimSpace(alias)
		if alias == name || alias == "" && (path == name || strings.HasSuffix(path, "/"+name)) {
			return true
		}
	}
	return false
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
func codeOccurrences(text, name, lang string) []occurrence {
	if name == "" || !strings.Contains(text, name) {
		return nil
	}
	style := commentStyleOf(lang)
	var out []occurrence
	line, start := 1, 0
	lineAt := func(from, to int) int { return line + strings.Count(text[from:to], "\n") }
	eol := func(i int) int {
		if j := strings.IndexByte(text[i:], '\n'); j >= 0 {
			return i + j
		}
		return len(text)
	}
	for i := 0; i < len(text); {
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
			end := stringEnd(text, i, eol(i), lang)
			if end < 0 {
				i++
				continue
			}
			for j := i + 1; j < end; {
				k := strings.Index(text[j:end], name)
				if k < 0 {
					break
				}
				k += j
				if wholeIdentifier(text, k, name, lang, true) && interpolated(text[i+1:k], lang, c) {
					out = append(out, occurrence{line: lineAt(i, k), at: k})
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

// stringEnd is the offset past the string that opens at i, or -1 when the
// quote opens none.
func stringEnd(text string, i, eol int, lang string) int {
	q := text[i]
	if q == '`' {
		if !backtickStrings[lang] {
			return -1
		}
		for j := i + 1; j < len(text); j++ {
			if text[j] == '\\' && lang != "go" {
				j++
			} else if text[j] == '`' {
				return j + 1
			}
		}
		return -1
	}
	if triple := strings.Repeat(string(q), 3); strings.HasPrefix(text[i:], triple) {
		if j := strings.Index(text[i+3:], triple); j >= 0 {
			return i + 3 + j + 3
		}
		return -1
	}
	limit := eol
	if q == '\'' && !stringApostrophe[lang] {
		limit = min(eol, i+12) // the longest character escape
		if i+1 < eol && text[i+1] != '\\' {
			limit = min(eol, i+6) // one character, in up to four bytes
			if i+2 < eol && text[i+1] < 128 && text[i+2] != '\'' {
				return -1
			}
		}
	}
	for j := i + 1; j < limit; j++ {
		if text[j] == '\\' {
			j++
		} else if text[j] == q {
			return j + 1
		}
	}
	return -1
}

// plainStrings are the languages whose strings hold text and nothing else.
var plainStrings = map[string]bool{"java": true, "c": true, "cpp": true, "objc": true, "cuda": true,
	"arduino": true, "lua": true, "haskell": true, "ocaml": true, "erlang": true, "clojure": true, "commonlisp": true}

// interpolated reports whether a position in a string opened by quote is code:
// before is the string's text up to it.
func interpolated(before, lang string, quote byte) bool {
	open := func(from, to string) bool { return strings.LastIndex(before, from) > strings.LastIndex(before, to) }
	switch {
	case lang == "go": // no interpolation; the text of a template is read by name
		return open("{{", "}}")
	case plainStrings[lang] || backtickStrings[lang] && quote != '`':
		return false
	case lang == "swift":
		return open("\\(", ")")
	case lang == "php" || lang == "hack":
		return strings.HasSuffix(before, "->") || strings.HasSuffix(before, "$") || open("{", "}")
	}
	return strings.HasSuffix(before, "$") || open("{", "}")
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
