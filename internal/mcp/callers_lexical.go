package mcp

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/proofcache"
	"github.com/sutrakam/graphlume/internal/registry"
)

// The lexical scan of callers is bounded: it is a cross-check on the index,
// not a second index. A server starts with these bounds
// (Server.lexicalBudget, Server.lexicalMaxMatches).
const (
	defaultLexicalBudget     = 500 * time.Millisecond
	defaultLexicalMaxMatches = 200
	// lexicalKnownEdges bounds the recorded edges read for one file.
	lexicalKnownEdges = 100000
)

// LexicalCandidate is a line that reads like a call of the target but that the
// index recorded no edge for. It is found by text alone, so it is labelled
// lexical and carries a position, never the line's content.
type LexicalCandidate struct {
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Label string `json:"label"`
}

// lexicalFamilies are the compiler indexers' languages (indexer.Language
// values), named here so the server does not link the indexers.
var lexicalFamilies = []string{
	"go", "typescript", "java", "python", "cpp", "rust", "csharp", "ruby",
}

// lexicalFamilyOf is the file languages read alongside language, or nil.
func lexicalFamilyOf(language string) map[string]bool {
	for _, l := range lexicalFamilies {
		if fam := proofcache.LanguageFamily(l); fam[language] {
			return fam
		}
	}
	return nil
}

// lexicalDeadlineKey carries a deadline shared by every lexical scan of one
// call: a batch of several callers items spends one s.lexicalBudget between
// them, not one each.
type lexicalDeadlineKey struct{}

// withLexicalBudget returns ctx carrying one lexical scan deadline from now,
// unless it carries one already.
func (s *Server) withLexicalBudget(ctx context.Context) context.Context {
	if _, ok := ctx.Value(lexicalDeadlineKey{}).(time.Time); ok {
		return ctx
	}
	return context.WithValue(ctx, lexicalDeadlineKey{}, time.Now().Add(s.lexicalBudget))
}

// lexicalCallers scans the files of the target's language family for
// word-bounded `name(` lines and adds those with no recorded edge to
// resp.LexicalCandidates; when there are none it says the scan agrees. The
// scan stops at s.lexicalBudget (shared by a whole batch, see
// withLexicalBudget) or s.lexicalMaxMatches and says so.
//
// Only the first page scans: a later page continues the rows, and the
// candidates were given with the first. within narrows the scan as it narrows
// the rows. The edges recorded into the target are read only for the files
// holding a call-looking line, so a target with thousands of callers does not
// load them all to check a handful of lines.
func (s *Server) lexicalCallers(ctx context.Context, resp *Response, runID int64, target registry.SymbolCandidate, excluded []string, within string, firstPage bool) {
	if !firstPage || s.deps.Registry == nil || s.deps.Config.RepoRoot == "" {
		return
	}
	fam := lexicalFamilyOf(target.Language)
	if fam == nil {
		return
	}
	files, err := s.deps.Registry.Files(ctx, runID)
	if err != nil {
		return
	}
	skip := map[string]bool{}
	for _, f := range excluded {
		skip[f] = true
	}
	w := strings.TrimPrefix(strings.TrimSpace(within), "./")
	inWithin := func(p string) bool {
		switch {
		case w == "":
			return true
		case strings.HasSuffix(w, "/"):
			return strings.HasPrefix(p, w)
		}
		return p == w || strings.HasPrefix(p, w+"/")
	}

	var paths []string
	for _, f := range files {
		if fam[f.Language] && !skip[f.Path] && inWithin(f.Path) {
			paths = append(paths, f.Path)
		}
	}
	sort.Strings(paths)

	deadline := time.Now().Add(s.lexicalBudget)
	if shared, ok := ctx.Value(lexicalDeadlineKey{}).(time.Time); ok && shared.Before(deadline) {
		deadline = shared
	}
	// knownIn reads, once per file, the lines of that file the index holds an
	// edge into the target for, of any kind: a recorded reference is not a
	// missed call. ok is false when the read failed.
	knownCache := map[string]map[int]bool{}
	knownIn := func(p string) (map[int]bool, bool) {
		if k, done := knownCache[p]; done {
			return k, k != nil
		}
		// One read of the file's edges into the target; no file holds more
		// call sites of one symbol than this.
		edges, _, eerr := s.deps.Registry.EdgePage(ctx, runID, target.ID, true, lexicalKnownEdges, 0, registry.EdgeFilter{Within: p})
		if eerr != nil {
			knownCache[p] = nil
			return nil, false
		}
		k := map[int]bool{}
		for _, e := range edges {
			if e.EvidenceFile == p {
				k[e.EvidenceLine] = true
			}
		}
		knownCache[p] = k
		return k, true
	}

	var found []LexicalCandidate
	scanned, stopped := 0, ""
	name := []byte(target.Name)
	sources := s.lexicalFiles(paths, deadline)
scan:
	for _, p := range paths {
		if !time.Now().Before(deadline) {
			stopped = "after the time budget"
			break
		}
		e, read := sources[p]
		if !read {
			stopped = "after the time budget"
			break
		}
		f := e.file
		if !e.ok || f.isSecretBearing() {
			continue
		}
		scanned++
		// Most files do not hold the name at all: one search of the bytes
		// spares splitting them into lines.
		if !bytes.Contains(f.Src, name) {
			continue
		}
		for i, line := range strings.Split(string(f.Src), "\n") {
			n := i + 1
			if p == target.FilePath && n == target.StartLine {
				continue
			}
			if !isCallLine(line, target.Name) {
				continue
			}
			known, ok := knownIn(p)
			if !ok {
				return
			}
			if known[n] {
				continue
			}
			if len(found) >= s.lexicalMaxMatches {
				stopped = fmt.Sprintf("at %d matches", s.lexicalMaxMatches)
				break scan
			}
			found = append(found, LexicalCandidate{Path: p, Line: n, Label: "lexical"})
		}
	}

	resp.LexicalCandidates = found
	if len(found) > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d line(s) read like a call of %s but have no recorded edge (lexical_candidates, found by text alone, not by the index); check them before trusting the list.",
			len(found), target.Name))
	} else if stopped == "" {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"A lexical scan of %d %s file(s) found no call line of %s beyond the recorded ones: the lexical scan agrees.",
			scanned, target.Language, target.Name))
	}
	if stopped != "" {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"The lexical scan stopped %s, so it covers %d of %d file(s) at most.", stopped, scanned, len(paths)))
	}
}

// isCallLine reports a code line holding name as a whole word followed by an
// opening parenthesis (blanks allowed), outside a comment line and not as the
// name a function is declared with.
func isCallLine(line, name string) bool {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") ||
		strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") {
		return false
	}
	for from := 0; ; {
		i := strings.Index(line[from:], name)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(name)
		from = end
		if i > 0 && isWordByte(line[i-1]) || end < len(line) && isWordByte(line[end]) {
			continue
		}
		rest := strings.TrimLeft(line[end:], " \t")
		if !strings.HasPrefix(rest, "(") {
			continue
		}
		head := strings.TrimSpace(line[:i])
		if isDeclarationHead(head) {
			continue
		}
		return true
	}
}

func isWordByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

func isDeclarationHead(head string) bool {
	for _, kw := range []string{"func", "def", "fn", "function", "void"} {
		if head == kw || strings.HasSuffix(head, " "+kw) || strings.HasSuffix(head, "\t"+kw) {
			return true
		}
	}
	return false
}
