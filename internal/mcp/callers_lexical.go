package mcp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/proofcache"
	"github.com/sutrakam/graphlume/internal/registry"
)

// The lexical scan of callers is bounded: it is a cross-check on the index,
// not a second index. A server starts with these bounds
// (Server.lexicalBudget, Server.lexicalMaxMatches).
//
// The time bound is a variable so the tests of what a scan finds can raise it
// (TestMain).
var defaultLexicalBudget = 500 * time.Millisecond

const (
	defaultLexicalMaxMatches = 200
	// lexicalKnownEdges bounds the recorded edges one read returns: all of a
	// target's, or one file's when the target has more than that.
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
	files, err := s.indexFileList(ctx, runID)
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
	covers := len(paths)
	paths = s.mayHoldName(ctx, runID, files, paths, target.Name)

	deadline := time.Now().Add(s.lexicalBudget)
	if shared, ok := ctx.Value(lexicalDeadlineKey{}).(time.Time); ok && shared.Before(deadline) {
		deadline = shared
	}
	// knownIn is the lines of a file the index holds an edge into the target
	// for, of any kind: a recorded reference is not a missed call. ok is
	// false when the read failed.
	//
	// The edges are read once, on the first line that needs them, and split
	// by file: one read per file was a count and a page query for each file
	// that mentions the name, 6 ms of a 27 ms answer. A target with more
	// edges than one read returns keeps the read per file.
	var (
		all        map[string]map[int]bool
		allLoaded  bool
		perFile    bool
		knownCache = map[string]map[int]bool{}
	)
	knownIn := func(p string) (map[int]bool, bool) {
		if !allLoaded {
			allLoaded = true
			edges, total, eerr := s.deps.Registry.EdgePage(ctx, runID, target.ID, true, s.lexicalKnownEdges, 0, registry.EdgeFilter{})
			switch {
			case eerr != nil:
				return nil, false
			case total > len(edges):
				perFile = true
			default:
				all = map[string]map[int]bool{}
				for _, e := range edges {
					k := all[e.EvidenceFile]
					if k == nil {
						k = map[int]bool{}
						all[e.EvidenceFile] = k
					}
					k[e.EvidenceLine] = true
				}
			}
		}
		if !perFile {
			if all == nil {
				return nil, false
			}
			return all[p], true
		}
		if k, done := knownCache[p]; done {
			return k, k != nil
		}
		// One read of the file's edges into the target; no file holds more
		// call sites of one symbol than this.
		edges, _, eerr := s.deps.Registry.EdgePage(ctx, runID, target.ID, true, s.lexicalKnownEdges, 0, registry.EdgeFilter{Within: p})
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
		if !e.ok || e.secret {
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

	// The files the text index rules out are covered without being read.
	scanned += covers - len(paths)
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
			"The lexical scan stopped %s, so it covers %d of %d file(s) at most.", stopped, scanned, covers))
	}
}

// mayHoldName keeps the paths whose text may hold name: the ones the text index
// finds it in, the ones it holds no text of, and the ones that are no longer
// the file it read (another size or modification time). Reading every file of
// the language took the whole budget on a repository of 2,500 files and still
// left some out. paths is returned whole when the index cannot say.
func (s *Server) mayHoldName(ctx context.Context, runID int64, files []indexedPath, paths []string, name string) []string {
	holds, ok, err := s.deps.Registry.FilesHoldingWords(ctx, runID, [][]string{{name}})
	if err != nil || !ok {
		return paths
	}
	noText, err := s.deps.Registry.FilesWithoutText(ctx, runID)
	if err != nil {
		return paths
	}
	for _, f := range noText {
		holds[f.ID] = struct{}{}
	}
	at := make(map[string]indexedPath, len(files))
	for _, f := range files {
		at[f.Path] = f
	}
	keep := make([]bool, len(paths))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range lexicalReaders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				lo := int(next.Add(lexicalCheckBatch)) - lexicalCheckBatch
				if lo >= len(paths) {
					return
				}
				for i := lo; i < min(lo+lexicalCheckBatch, len(paths)); i++ {
					f := at[paths[i]]
					if _, held := holds[f.ID]; held {
						keep[i] = true
						continue
					}
					fi, err := os.Lstat(filepath.Join(s.deps.Config.RepoRoot, filepath.FromSlash(f.Path)))
					keep[i] = err != nil || fi.Size() != f.Size || fi.ModTime().Unix() != f.ModTime
				}
			}
		}()
	}
	wg.Wait()
	var out []string
	for i, p := range paths {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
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

// indexedPath is a file of the index as the lexical scan needs it.
type indexedPath struct {
	ID       int64
	Path     string
	Language string
	// Size and ModTime (Unix seconds) are the file's when it was indexed.
	Size, ModTime int64
}

// indexedPathCache keeps the path and language of every file of one index
// state. The lexical scan of callers read the whole files table for it on
// every call; the list changes only when the index does.
type indexedPathCache struct {
	mu      sync.Mutex
	version string
	paths   []indexedPath
}

// indexFileList lists the run's files, from memory while the index state
// (run and mutation sequence, indexVersion) is the one they were read at. A
// state that cannot be read is never cached.
func (s *Server) indexFileList(ctx context.Context, runID int64) ([]indexedPath, error) {
	version := s.indexVersion(ctx, runID)
	cacheable := version != "" && !strings.HasSuffix(version, "/unread")
	if cacheable {
		s.indexed.mu.Lock()
		if s.indexed.version == version {
			paths := s.indexed.paths
			s.indexed.mu.Unlock()
			return paths, nil
		}
		s.indexed.mu.Unlock()
	}
	files, err := s.deps.Registry.Files(ctx, runID)
	if err != nil {
		return nil, err
	}
	paths := make([]indexedPath, 0, len(files))
	for _, f := range files {
		paths = append(paths, indexedPath{ID: f.ID, Path: f.Path, Language: f.Language, Size: f.SizeBytes, ModTime: f.ModTimeUnix})
	}
	if cacheable {
		s.indexed.mu.Lock()
		s.indexed.version, s.indexed.paths = version, paths
		s.indexed.mu.Unlock()
	}
	return paths, nil
}
