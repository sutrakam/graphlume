package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
)

type searchArgs struct {
	Query  string `json:"query" jsonschema:"Search terms. Matches identifiers and code text; camelCase names match by their parts ('callback' finds handleCallback). Punctuation separates words: 'errors.New' finds the two side by side."`
	Limit  int    `json:"limit,omitempty" jsonschema:"Most files to return. Default 20, maximum 200."`
	Within string `json:"within,omitempty" jsonschema:"Only files under this directory or file, e.g. 'src/'."`
	Lang   string `json:"lang,omitempty" jsonschema:"Only files in this language, e.g. 'go' or 'python'."`
	Offset int    `json:"offset,omitempty" jsonschema:"Files to skip. The answer says when more match."`
	Mode   string `json:"mode,omitempty" jsonschema:"lexical (full text), semantic (symbols by meaning, tests included) or hybrid (both, fused). Default hybrid if semantic search is enabled, else lexical."`

	expandArg
	fieldsArg
}

// expandArg is the expand parameter of search, context and prompt: the
// caller's guesses at identifier names (devctx.ValidateExpand).
type expandArg struct {
	Expand []string `json:"expand,omitempty" jsonschema:"Up to 12 identifier names the code may use, e.g. ['capturePayment','settle']; weighted below the query's words."`
}

// Search modes.
const (
	searchLexical  = "lexical"
	searchHybrid   = "hybrid"
	searchSemantic = "semantic"
)

// A search in plain words whose words fewer than FewFiles files hold together
// also ranks definitions by them, and lists at most BehaviorItems.
const (
	FewFiles      = 5
	BehaviorItems = 10
)

// defaultSearchItems is how many files search returns unless asked.
const defaultSearchItems = 20

// ftsQuery turns what a caller typed into a full-text MATCH expression that
// cannot be a syntax error.
//
// THE DEFECT. The query went to the full-text engine verbatim, and that engine
// has a query language of its own in which `.`, `:`, `-`, `$`, `#` and `@` are
// operators or errors. So the three most natural things to search for in code
// — `errors.New`, `Utils::chooseHandler`, `$this->handler` — each failed, and
// failed as error_code: internal with the hint "fall back to search",
// which is the tool that had just failed.
//
// THE RULE. The index tokenises text on anything that is not a letter or a
// digit, so `errors.New` is stored as the two words `errors` and `New` next to
// each other. Each whitespace-separated term of the query is therefore turned
// into the same thing: the PHRASE of its letter-and-digit runs, quoted, which
// matches exactly where those words are adjacent. A term with no punctuation
// is a one-word phrase, which is what it always was.
//
// Three pieces of the engine's own syntax are kept, because a caller who knows
// them means them: AND, OR and NOT between two terms; a trailing `*` for a
// prefix; and a quoted phrase.
//
// rewritten lists the phrases that differ from what was typed, so the answer
// can say what was actually searched for. An empty match means the query held
// no letter or digit at all.
//
// The query is cut to maxSearchQueryBytes first (clipSearchQuery): the
// engine's cost grows faster than the query, and a 100 KB query took seconds
// in lexical and hybrid mode alike.
func ftsQuery(raw string) (match string, rewritten []string) {
	raw, _ = clipSearchQuery(raw)
	var parts []string
	lastWasTerm := false

	fields := queryFields(raw)
	for i, f := range fields {
		if !f.quoted && (f.text == "AND" || f.text == "OR" || f.text == "NOT") {
			// An operator only where the engine accepts one: after a term and
			// before another. Anywhere else it is a word like any other, and
			// passing it through would be the syntax error this function
			// exists to prevent.
			if lastWasTerm && anyTerm(fields[i+1:]) {
				parts = append(parts, f.text)
				lastWasTerm = false
				continue
			}
		}

		prefix := !f.quoted && strings.HasSuffix(f.text, "*")
		runs := wordRuns(f.text)
		if len(runs) == 0 {
			continue
		}
		phrase := `"` + strings.Join(runs, " ") + `"`
		if prefix {
			phrase += "*"
		}
		parts = append(parts, phrase)
		lastWasTerm = true

		plain := strings.TrimSuffix(f.text, "*")
		if (!f.quoted && len(runs) > 1) || (len(runs) == 1 && runs[0] != plain) {
			rewritten = append(rewritten, strings.Join(runs, " "))
		}
	}
	// A dangling operator would be a syntax error; it has no right-hand side.
	for len(parts) > 0 {
		last := parts[len(parts)-1]
		if last != "AND" && last != "OR" && last != "NOT" {
			break
		}
		parts = parts[:len(parts)-1]
	}
	return strings.Join(parts, " "), rewritten
}

// maxSearchQueryBytes caps what search reads of a query, in every mode: the
// same bound the semantic path applies before it embeds. Nobody types a
// longer search; an agent that pastes a file into the query gets its first
// 4 KB searched, and a note saying so.
const maxSearchQueryBytes = 4096

// clipSearchQuery cuts q to maxSearchQueryBytes on a character boundary and
// reports whether it cut. A cut inside a word drops that partial word, so
// the last term searched is one that was typed.
func clipSearchQuery(q string) (string, bool) {
	if len(q) <= maxSearchQueryBytes {
		return q, false
	}
	cut := maxSearchQueryBytes
	for cut > 0 && !utf8.RuneStart(q[cut]) {
		cut--
	}
	if i := strings.LastIndexFunc(q[:cut], unicode.IsSpace); i > 0 && !unicode.IsSpace(rune(q[cut])) {
		cut = i
	}
	return q[:cut], true
}

// FTSQuery is ftsQuery for callers outside this package, so the command line
// and the search tool turn what was typed into the same MATCH expression.
func FTSQuery(raw string) (match string, rewritten []string) { return ftsQuery(raw) }

type queryField struct {
	text   string
	quoted bool
}

// queryFields splits a query on whitespace, keeping a double-quoted run as one
// field.
func queryFields(raw string) []queryField {
	var out []queryField
	var cur strings.Builder
	inQuote := false
	flush := func(quoted bool) {
		if cur.Len() > 0 {
			out = append(out, queryField{text: cur.String(), quoted: quoted})
			cur.Reset()
		}
	}
	for _, r := range raw {
		switch {
		case r == '"':
			flush(inQuote)
			inQuote = !inQuote
		case unicode.IsSpace(r) && !inQuote:
			flush(false)
		default:
			cur.WriteRune(r)
		}
	}
	flush(inQuote)
	return out
}

// anyTerm reports whether any field carries a letter or digit.
func anyTerm(fields []queryField) bool {
	for _, f := range fields {
		if len(wordRuns(f.text)) > 0 {
			return true
		}
	}
	return false
}

// wordRuns returns the maximal runs of letters and digits in s, which is how
// the index's tokenizer sees it.
func wordRuns(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func (s *Server) searchCode(ctx context.Context, req *sdk.CallToolRequest, args searchArgs) (*sdk.CallToolResult, *Response, error) {
	var err error
	ctx = withFilter(ctx, args.Within, args.Lang)
	if ctx, err = withFieldsArg(ctx, args.fieldsArg); err != nil {
		return failEcho("invalid_argument", "Pass valid fields (kind, symbol, fqn, path, line, evidence, confidence, source, why, excerpt).", "invalid fields"+errEvidenceTail, err.Error())
	}
	if strings.TrimSpace(args.Query) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty query, then call search again.",
			"query must not be empty")
	}
	if args.Limit < 0 {
		return failWith("invalid_argument", "Pass limit as a positive number, or omit it.",
			"limit must not be negative")
	}
	switch args.Mode {
	case "", searchLexical, searchHybrid, searchSemantic:
	default:
		return failWith("invalid_argument", "Pass mode as lexical, hybrid or semantic, or omit it.",
			"mode %q is not one of lexical, hybrid, semantic", args.Mode)
	}
	if args.Offset < 0 {
		return failWith("invalid_argument", "Pass offset as zero or a positive number, or omit it.",
			"offset must not be negative")
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	win := searchWindow{within: args.Within, lang: strings.ToLower(strings.TrimSpace(args.Lang)), offset: args.Offset}

	limit := args.Limit
	if limit == 0 {
		limit = defaultSearchItems
	}
	// Clamped to the maximum, not reset to the default: limit=500 would otherwise
	// return twenty files with nothing to say the other four hundred and
	// eighty had been asked for.
	limit = min(limit, s.maxPage())

	query, clipped := clipSearchQuery(args.Query)
	args.Query = query
	match, rewritten := ftsQuery(query)
	if match == "" {
		return s.guide(ctx, req, runID, status,
			fmt.Sprintf("Nothing to search for in %q: it holds no letter or digit.", args.Query),
			"The index stores words, and punctuation only separates them. Search for an identifier "+
				"or a word from the code you are looking for.")
	}

	clipNote := ""
	if clipped {
		clipNote = fmt.Sprintf("The query is longer than %d bytes; only its first %d bytes were searched.",
			maxSearchQueryBytes, len(query))
	}
	expand, expandNotes := devctx.ValidateExpand(query, args.Expand)
	mode, modeNote := s.searchMode(args.Mode)
	if mode != searchLexical {
		resp, err := s.searchByMeaning(ctx, runID, status, mode, args.Query, match, limit, rewritten, expand, win)
		if err == nil {
			if embedNote := s.embeddingJobNote(runID); embedNote != "" {
				resp.Notes = append(resp.Notes, embedNote)
			}
			resp.Notes = append(resp.Notes, expandNotes...)
			if mode == searchSemantic && len(expand) > 0 {
				resp.Notes = append(resp.Notes, "The expand terms were not searched: mode semantic ranks symbols "+
					"by meaning alone. Use mode hybrid or lexical to search them.")
			}
			if clipNote != "" {
				resp.Notes = append(resp.Notes, clipNote)
			}
			return s.reply(ctx, req, resp)
		}
		if !errors.Is(err, devctx.ErrSemanticUnavailable) {
			return searchFailure(args.Query, err)
		}
		// Fail open: the lexical answer, and one note saying why. With no
		// vector yet and this revision's embedding job unfinished, the note
		// is the job's progress, not advice to re-index. Otherwise the job
		// is not mentioned: semantic search is off or its vectors are
		// unusable, and a progress file left by a disable or another
		// revision would claim vectors are coming.
		modeNote = "Semantic search could not answer (" + err.Error() + "), so this is a lexical search."
		if errors.Is(err, devctx.ErrNoVectorsYet) {
			if p, ok := s.pendingEmbeddingJob(runID); ok {
				modeNote = embeddingProgressNote(p, "no vector is written yet, so this is a lexical search", "")
			}
		}
	}

	if len(expand) > 0 {
		return s.searchLexicalExpanded(ctx, req, runID, status, args.Query, match, expand, limit, win,
			append(append([]string{modeNote}, expandNotes...), clipNote), rewritten)
	}

	// One more than asked for, so "there are more" is known and not guessed
	// from a full page.
	matches, err := s.deps.Registry.SearchFiles(ctx, match, win.fetch(limit))
	if err != nil {
		return searchFailure(args.Query, err)
	}
	matches, more := pageWindow(filterWindow(ctx, s, runID, win, matches, func(m registry.FileMatch) string { return m.Path }),
		win.offset, limit)

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d file(s) matching %q.", len(matches), args.Query),
		itemCap:       limit,
	}
	if more {
		resp.Summary = fmt.Sprintf("The best %d file(s) matching %q; more match.", len(matches), args.Query)
		resp.markTruncated(fmt.Sprintf("showing the %d best-matching files and more match; "+
			"add a term to narrow it, or raise limit (maximum %d)", len(matches), s.maxPage()))
	}
	phrases := searchPhrases(args.Query)
	for _, m := range matches {
		it := Item{
			Kind: "file",
			Path: m.Path,
			Why:  "full-text match",
		}
		// The lines that matched, from the text the index holds: what an
		// agent would otherwise open the file to find.
		if text, ok, err := s.deps.Registry.FileText(ctx, runID, m.Path); err == nil && ok {
			// Redacted before the lines are cut from it: a Secret's entry is
			// one because of a line that is not among them.
			text, _ = security.RedactExcerpt(m.Path, text)
			if hits := matchingLines(text, phrases, searchLinesPerFile); len(hits) > 0 {
				it.Line = hits[0].line
				it.Excerpt = linesExcerpt(hits)
			}
		}
		resp.Items = append(resp.Items, it)
	}
	if modeNote != "" {
		resp.Notes = append(resp.Notes, modeNote)
	}
	resp.Notes = append(resp.Notes, expandNotes...)
	if clipNote != "" {
		resp.Notes = append(resp.Notes, clipNote)
	}
	addRewrittenNote(resp, rewritten)
	byWords := 0
	if room := limit - len(matches); win.offset == 0 && !more && room > 0 && len(matches) < FewFiles && devctx.WantsBehavior(args.Query) {
		found, err := devctx.SearchBehavior(ctx, s.deps.Registry, runID, args.Query, min(room, BehaviorItems), win.keeper(ctx, s, runID))
		if err != nil {
			return searchFailure(args.Query, err)
		}
		for _, m := range found {
			resp.Items = append(resp.Items, Item{Kind: m.Kind, Name: m.Name, FQN: m.FQN, Path: m.FilePath, Line: m.StartLine, Why: m.Why()})
		}
		if byWords = len(found); byWords > 0 {
			resp.Summary += fmt.Sprintf(" %d definition(s) match some of its words.", byWords)
			resp.Notes = append(resp.Notes, "Few files hold every word, so the definitions are ranked by the words "+
				"their name, comment and body share with the query, and by the calls between them. They are leads, not proof.")
		}
	}
	if len(matches) == 0 && byWords == 0 {
		resp.Notes = append(resp.Notes,
			"No matches. "+SearchCoverage+" "+
				"Try a shorter term — identifiers are indexed by their parts.")
	}
	return s.reply(ctx, req, resp)
}

// SearchCoverage says, on a search that found nothing, which files it could not
// have found anything in.
const SearchCoverage = "Search covers indexed files only: generated and oversized files are skipped, " +
	"and so is a file of a type GraphLume does not recognise, unless it is small plain text."

// searchLexicalExpanded is the lexical answer fused with the expand terms.
func (s *Server) searchLexicalExpanded(ctx context.Context, req *sdk.CallToolRequest, runID int64, status, query, match string,
	expand []string, limit int, win searchWindow, notes, rewritten []string) (*sdk.CallToolResult, *Response, error) {
	files, _, err := SearchExpanded(ctx, s.deps.Registry, query, match, expand, s.workingDiff(ctx, runID).files, searchFanIn*2)
	if err != nil {
		return searchFailure(query, err)
	}
	files, more := pageWindow(filterWindow(ctx, s, runID, win, files, func(f ExpandedFile) string { return f.Path }),
		win.offset, limit)
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d file(s) matching %q or its expand terms.", len(files), query),
		itemCap:       limit,
	}
	if more {
		resp.Summary = fmt.Sprintf("The best %d file(s) matching %q or its expand terms; more match.", len(files), query)
		resp.markTruncated(fmt.Sprintf("showing the %d best-matching files and more match; "+
			"add a term to narrow it, or raise limit (maximum %d)", len(files), s.maxPage()))
	}
	for _, f := range files {
		resp.Items = append(resp.Items, f.item())
	}
	for _, n := range notes {
		if n != "" {
			resp.Notes = append(resp.Notes, n)
		}
	}
	addRewrittenNote(resp, rewritten)
	if len(files) == 0 {
		resp.Notes = append(resp.Notes,
			"No matches for the query or its expand terms. A file only the expand terms find needs two of them.")
	}
	return s.reply(ctx, req, resp)
}

// searchFailure turns a full-text error into the tool's answer.
func searchFailure(query string, err error) (*sdk.CallToolResult, *Response, error) {
	// ftsQuery cannot produce a syntax error by construction. If the
	// engine reports one anyway, that is a query this tool cannot run,
	// which is the caller's to change — not an internal failure.
	if strings.Contains(err.Error(), "fts5") || strings.Contains(err.Error(), "syntax error") {
		return failEcho("invalid_argument",
			"Search for plain words or identifiers. AND, OR and NOT are accepted between two terms, "+
				"and a trailing * matches a prefix.",
			"the query %q could not be searched"+errEvidenceTail, err.Error(), query)
	}
	return failFrom(err, "search failed: %v", err)
}

func addRewrittenNote(resp *Response, rewritten []string) {
	if len(rewritten) > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"Searched for %s as adjacent words. The index splits text on punctuation, so a.b, a::b, "+
				"a->b and a_b are all stored, and matched, as the words a b next to each other.",
			quotedList(rewritten)))
	}
}

// quotedList renders up to three phrases as "a b", "c d" and 2 more.
func quotedList(items []string) string {
	shown := items
	if len(shown) > 3 {
		shown = shown[:3]
	}
	quoted := make([]string, len(shown))
	for i, it := range shown {
		quoted[i] = fmt.Sprintf("%q", it)
	}
	out := strings.Join(quoted, ", ")
	if rest := len(items) - len(shown); rest > 0 {
		out += fmt.Sprintf(" and %d more", rest)
	}
	return out
}

// searchWindow is the part of the ranked files a search answers: the files
// under within, in language lang, from offset on.
type searchWindow struct {
	within, lang string
	offset       int
}

// fetch is how many ranked files to ask the index for: the whole fan-in when
// files are filtered out afterwards, else just the page and one more.
func (w searchWindow) fetch(limit int) int {
	if w.within != "" || w.lang != "" {
		return searchFanIn
	}
	return w.offset + limit + 1
}

// keeper is the window's file filter for a search that filters as it ranks;
// nil when the window takes every file. What this server may not show does not
// count either, so nothing in the answer tells that it is there.
func (w searchWindow) keeper(ctx context.Context, s *Server, runID int64) func(string) bool {
	scope := s.deps.PathScope
	if w.within == "" && w.lang == "" && len(scope) == 0 {
		return nil
	}
	known := map[string]bool{}
	return func(path string) bool {
		ok, seen := known[path]
		if !seen {
			ok = (len(scope) == 0 || inPathScope(scope, path)) &&
				len(filterWindow(ctx, s, runID, w, []string{path}, func(p string) string { return p })) == 1
			known[path] = ok
		}
		return ok
	}
}

// filterWindow keeps the items whose path is under within and whose file is
// in lang, in their ranked order.
func filterWindow[T any](ctx context.Context, s *Server, runID int64, w searchWindow, items []T, path func(T) string) []T {
	if w.within == "" && w.lang == "" {
		return items
	}
	var out []T
	for _, it := range items {
		p := path(it)
		if !matchesWithinPath(p, w.within) {
			continue
		}
		if w.lang != "" {
			f, err := s.deps.Registry.FileByPath(ctx, runID, p)
			if err != nil || strings.ToLower(f.Language) != w.lang {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

// pageWindow is items[offset:offset+limit] and whether more follow.
func pageWindow[T any](items []T, offset, limit int) ([]T, bool) {
	if offset >= len(items) {
		return nil, false
	}
	items = items[offset:]
	if len(items) > limit {
		return items[:limit], true
	}
	return items, false
}
