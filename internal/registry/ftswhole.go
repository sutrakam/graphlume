package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/sutrakam/graphlume/internal/store"
)

// A full-text query is matched one files_fts row at a time, and a file over
// FTSChunkBytes is several rows. This file judges such a file whole: each
// phrase of the query is looked up on its own, and AND, OR and NOT are applied
// to files instead of rows.

// chunkedCache is the committed run's chunked files as last read, with the
// position they were read at.
type chunkedCache struct {
	mu  sync.Mutex
	pos chunkedPosition
	ids []int64
	ok  bool
}

// chunkedPosition moves with every write that can change which files are
// chunked: an edit of the run moves its mutation sequence, and a rewrite of
// the stored text, which need not, replaces rows of files_fts_map.
type chunkedPosition struct {
	runID, mutationSeq, rows, lastRow int64
}

// chunkedPosition reads the position of the run, or of the committed run when
// runID is committedRun. A run that does not exist reads as runID 0.
func (r *Registry) chunkedPosition(ctx context.Context, runID int64) (pos chunkedPosition, committed bool, err error) {
	which, args := "id = ?", []any{runID}
	if runID == committedRun {
		which, args = "committed = 1", nil
	}
	// count(*) and max(rowid) alone are answered from the table's b-tree
	// without visiting its rows.
	err = r.db.QueryRowContext(ctx, `
		SELECT id, committed = 1, COALESCE(mutation_seq, 0),
		       (SELECT count(*) FROM files_fts_map),
		       (SELECT COALESCE(max(fts_rowid), 0) FROM files_fts_map)
		  FROM index_runs WHERE `+which, args...).Scan(&pos.runID, &committed, &pos.mutationSeq, &pos.rows, &pos.lastRow)
	if errors.Is(err, sql.ErrNoRows) {
		return chunkedPosition{}, false, nil
	}
	return pos, committed, err
}

// committedRun stands for the committed run where a run id is asked for.
const committedRun = 0

// chunkedFiles returns the files of the run (or committedRun) stored as
// several files_fts rows, nil when there is none, which is the usual case.
// Finding out reads one index entry per indexed file, so the committed run's
// answer is kept until the index is written again.
func (r *Registry) chunkedFiles(ctx context.Context, runID int64) ([]int64, error) {
	pos, committed, err := r.chunkedPosition(ctx, runID)
	if err != nil || pos.runID == 0 {
		return nil, err
	}
	// Inside a write pass a read sees writes that may yet be rolled back.
	keep := committed && !store.InPass(ctx)
	if keep {
		r.chunked.mu.Lock()
		ids, hit := r.chunked.ids, r.chunked.ok && r.chunked.pos == pos
		r.chunked.mu.Unlock()
		if hit {
			return ids, nil
		}
	}
	ids, err := r.readChunkedFiles(ctx, pos)
	if err != nil {
		return nil, err
	}
	if keep {
		// Kept only when no write landed between the reads.
		if after, _, err := r.chunkedPosition(ctx, pos.runID); err == nil && after == pos {
			r.chunked.mu.Lock()
			r.chunked.pos, r.chunked.ids, r.chunked.ok = pos, ids, true
			r.chunked.mu.Unlock()
		}
	}
	return ids, nil
}

func (r *Registry) readChunkedFiles(ctx context.Context, pos chunkedPosition) ([]int64, error) {
	// As many rows as files: no file has two. This is several times cheaper
	// than the grouped read below, and nearly every index stops here.
	// DISTINCT is the statement's only aggregate, so that it is read in order
	// from the index on file_id.
	var files int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT count(DISTINCT file_id) FROM files_fts_map`).Scan(&files); err != nil {
		return nil, err
	}
	if files == pos.rows {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT m.file_id
		  FROM files_fts_map m
		  JOIN files f ON f.id = m.file_id
		 WHERE f.index_run_id = ?
		 GROUP BY m.file_id
		HAVING count(*) > 1`, pos.runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// wholeMatches is what a query matches among a run's chunked files.
type wholeMatches struct {
	// chunked are the run's chunked files; when it is empty, the query's
	// answer row by row is already its answer per file.
	chunked []int64
	// scores holds the chunked files that match, taken whole. A file's score
	// is the sum over the query's phrases of the best bm25 any of its rows
	// has for that phrase: bm25 adds up by phrase, so it is on the scale of a
	// file of one row.
	scores map[int64]float64
}

// scoresJSON is scores as [[id, score], ...].
func (m wholeMatches) scoresJSON() string {
	var b strings.Builder
	b.WriteByte('[')
	for id, s := range m.scores {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "[%d,%s]", id, strconv.FormatFloat(s, 'g', -1, 64))
	}
	b.WriteByte(']')
	return b.String()
}

// ids are the matching files.
func (m wholeMatches) ids() []int64 { return slices.Sorted(maps.Keys(m.scores)) }

// wholeFileQuery is query parsed, when matching it row by row can differ from
// matching it file by file; nil when it cannot (no AND and no NOT), or when
// the query is in syntax parseFTS leaves to the engine.
func wholeFileQuery(query string) *ftsExpr {
	if e := parseFTS(query); e != nil && e.needsWholeFile() {
		return e
	}
	return nil
}

// matchChunked evaluates e over the chunked files of the run, or of the
// committed run when runID is committedRun.
func (r *Registry) matchChunked(ctx context.Context, runID int64, e *ftsExpr) (wholeMatches, error) {
	chunked, err := r.chunkedFiles(ctx, runID)
	if err != nil || len(chunked) == 0 {
		return wholeMatches{}, err
	}
	ids := jsonIDs(chunked)
	seen := map[string]map[int64]float64{}
	scores, err := e.eval(func(phrase string) (map[int64]float64, error) {
		if m, ok := seen[phrase]; ok {
			return m, nil
		}
		m, err := r.phraseScores(ctx, phrase, ids)
		seen[phrase] = m
		return m, err
	})
	return wholeMatches{chunked: chunked, scores: scores}, err
}

// phraseScores returns, for each of the files idsJSON lists whose rows match
// phrase, its best row's bm25.
//
// CROSS JOIN keeps the written order: one pass over the phrase's matches. The
// other way round the engine would be asked again for every row of every file.
func (r *Registry) phraseScores(ctx context.Context, phrase, idsJSON string) (map[int64]float64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT m.file_id, bm25(files_fts)
		  FROM files_fts
		  CROSS JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		 WHERE files_fts MATCH ? AND m.file_id IN (SELECT value FROM json_each(?))`, phrase, idsJSON)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]float64{}
	for rows.Next() {
		var id int64
		var score float64
		if err := rows.Scan(&id, &score); err != nil {
			return nil, err
		}
		if best, ok := out[id]; !ok || score < best {
			out[id] = score
		}
	}
	return out, rows.Err()
}

// ftsExpr is a parsed full-text query: a phrase, or an operator over two
// operands.
type ftsExpr struct {
	op          string // "", "AND", "OR", "NOT"
	phrase      string // op "": the phrase as the engine reads it
	left, right *ftsExpr
}

// needsWholeFile reports whether matching row by row can differ from matching
// the file: some words must all be there, or one must not.
func (e *ftsExpr) needsWholeFile() bool {
	return e.op == "AND" || e.op == "NOT" ||
		(e.op == "OR" && (e.left.needsWholeFile() || e.right.needsWholeFile()))
}

func (e *ftsExpr) eval(phrase func(string) (map[int64]float64, error)) (map[int64]float64, error) {
	if e.op == "" {
		return phrase(e.phrase)
	}
	l, err := e.left.eval(phrase)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 && e.op != "OR" {
		return nil, nil
	}
	r, err := e.right.eval(phrase)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]float64, len(l))
	for id, s := range l {
		other, held := r[id]
		if (e.op == "AND" && !held) || (e.op == "NOT" && held) {
			continue
		}
		out[id] = s + other
	}
	if e.op == "OR" {
		for id, s := range r {
			if _, done := l[id]; !done {
				out[id] = s
			}
		}
	}
	return out, nil
}

// parseFTS reads the part of the FTS5 query language GraphLume's searches are
// written in: quoted phrases and bare words, each with an optional trailing *
// and an optional "column :" before it, joined by AND, OR, NOT or nothing
// (which is AND, and binds tightest), and parentheses. It returns nil for
// anything else (NEAR, ^, +, a column list, a malformed query), which the
// engine alone then answers or refuses.
func parseFTS(query string) *ftsExpr {
	toks, ok := ftsTokens(query)
	if !ok || len(toks) == 0 {
		return nil
	}
	p := &ftsParser{toks: toks}
	e := p.binary(0)
	if e == nil || p.at < len(p.toks) {
		return nil
	}
	return e
}

// ftsBinary are the explicit operators, loosest first.
var ftsBinary = []string{"OR", "AND", "NOT"}

type ftsParser struct {
	toks []string
	at   int
}

func (p *ftsParser) peek() string {
	if p.at < len(p.toks) {
		return p.toks[p.at]
	}
	return ""
}

func (p *ftsParser) binary(level int) *ftsExpr {
	if level == len(ftsBinary) {
		return p.primary()
	}
	left := p.binary(level + 1)
	for left != nil && p.peek() == ftsBinary[level] {
		p.at++
		right := p.binary(level + 1)
		if right == nil {
			return nil
		}
		left = &ftsExpr{op: ftsBinary[level], left: left, right: right}
	}
	return left
}

func (p *ftsParser) primary() *ftsExpr {
	if p.peek() == "(" {
		p.at++
		e := p.binary(0)
		if e == nil || p.peek() != ")" {
			return nil
		}
		p.at++
		return e
	}
	var all *ftsExpr
	for {
		ph := p.phrase()
		if ph == "" {
			return all
		}
		e := &ftsExpr{phrase: ph}
		if all != nil {
			e = &ftsExpr{op: "AND", left: all, right: e}
		}
		all = e
	}
}

// phrase takes one phrase with its column and *, or returns "" and takes
// nothing.
func (p *ftsParser) phrase() string {
	start := p.at
	column := ""
	if isFTSWord(p.peek()) && p.at+1 < len(p.toks) && p.toks[p.at+1] == ":" {
		column = p.peek() + " : "
		p.at += 2
	}
	w := p.peek()
	hasWord := strings.IndexFunc(w, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) >= 0
	if !hasWord || (!isFTSWord(w) && w[0] != '"') {
		p.at = start
		return ""
	}
	p.at++
	if p.peek() == "*" {
		p.at++
		w += " *"
	}
	return column + w
}

// isFTSWord reports whether t is a bare word and not an operator.
func isFTSWord(t string) bool {
	return t != "" && t != "AND" && t != "OR" && t != "NOT" && ftsBareByte(t[0])
}

func ftsBareByte(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ftsTokens splits a query into quoted strings (quotes kept), bare words and
// the marks ( ) : *. ok is false when it holds anything else.
func ftsTokens(q string) (toks []string, ok bool) {
	for i := 0; i < len(q); {
		c := q[i]
		start := i
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
			continue
		case c == '(' || c == ')' || c == ':' || c == '*':
			i++
		case c == '"':
			for i++; ; i++ {
				if i >= len(q) {
					return nil, false
				}
				if q[i] != '"' {
					continue
				}
				i++
				if i >= len(q) || q[i] != '"' { // "" is a quote inside the string
					break
				}
			}
		case ftsBareByte(c):
			for i < len(q) && ftsBareByte(q[i]) {
				i++
			}
		default:
			return nil, false
		}
		toks = append(toks, q[start:i])
	}
	return toks, true
}
