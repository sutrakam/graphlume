package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// The lexical scan of callers is bounded: it is a cross-check on the index,
// not a second index.
var (
	lexicalBudget     = 500 * time.Millisecond
	lexicalMaxMatches = 200
)

// LexicalCandidate is a line that reads like a call of the target but that the
// index recorded no edge for. It is found by text alone, so it is labelled
// lexical and carries a position, never the line's content.
type LexicalCandidate struct {
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Label string `json:"label"`
}

var lexicalFamilies = []indexer.Language{
	indexer.LangGo, indexer.LangTypeScript, indexer.LangJava, indexer.LangPython,
	indexer.LangCPP, indexer.LangRust, indexer.LangCSharp, indexer.LangRuby,
}

// lexicalFamilyOf is the file languages read alongside language, or nil.
func lexicalFamilyOf(language string) map[string]bool {
	for _, l := range lexicalFamilies {
		if fam := pipeline.LanguageFamily(string(l)); fam[language] {
			return fam
		}
	}
	return nil
}

// lexicalCallers scans the files of the target's language family for
// word-bounded `name(` lines and adds those with no recorded edge to
// resp.LexicalCandidates; when there are none it says the scan agrees. The
// scan stops at lexicalBudget or lexicalMaxMatches and says so.
func (s *Server) lexicalCallers(ctx context.Context, resp *Response, runID int64, target registry.SymbolCandidate, excluded []string) {
	if s.deps.Registry == nil || s.deps.Config.RepoRoot == "" {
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
	// Every line the index holds an edge for, of any kind: a recorded
	// reference is not a missed call.
	known := map[string]bool{}
	total := 0
	if _, n, cerr := s.deps.Registry.EdgePage(ctx, runID, target.ID, true, 1, 0, registry.EdgeFilter{}); cerr == nil {
		total = n
	} else {
		return
	}
	if total > 0 {
		edges, _, eerr := s.deps.Registry.EdgePage(ctx, runID, target.ID, true, total, 0, registry.EdgeFilter{})
		if eerr != nil {
			return
		}
		for _, e := range edges {
			known[fmt.Sprintf("%s:%d", e.EvidenceFile, e.EvidenceLine)] = true
		}
	}
	skip := map[string]bool{}
	for _, f := range excluded {
		skip[f] = true
	}

	var paths []string
	for _, f := range files {
		if fam[f.Language] && !skip[f.Path] {
			paths = append(paths, f.Path)
		}
	}
	sort.Strings(paths)

	deadline := time.Now().Add(lexicalBudget)
	var found []LexicalCandidate
	scanned, stopped := 0, ""
scan:
	for _, p := range paths {
		if !time.Now().Before(deadline) {
			stopped = "after the time budget"
			break
		}
		f, rerr := s.readRepoFile(p)
		if rerr != nil || f.isSecretBearing() {
			continue
		}
		scanned++
		for i, line := range strings.Split(string(f.Src), "\n") {
			n := i + 1
			if known[fmt.Sprintf("%s:%d", p, n)] || (p == target.FilePath && n == target.StartLine) {
				continue
			}
			if !isCallLine(line, target.Name) {
				continue
			}
			if len(found) >= lexicalMaxMatches {
				stopped = fmt.Sprintf("at %d matches", lexicalMaxMatches)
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
