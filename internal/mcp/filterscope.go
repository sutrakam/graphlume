package mcp

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
)

// A filter that names no indexed file.
//
// within and lang narrow an answer. When either is mistyped nothing is left to
// look at, and "0 caller(s) ... the lexical scan agrees" was the answer: true of
// the files looked at, which were none, and read as proof that nothing calls
// the symbol. So an answer that is empty under a filter is checked, after the
// fact and only then: a filter that matches no file of the index is said, with
// the nearest names the index does hold.

// answerFilter is what a call narrowed its answer to.
type answerFilter struct {
	within, lang string
	// prefix: within is the start of a path, not a file or folder (pattern).
	prefix bool
}

type answerFilterKey struct{}

// withFilter records what the call narrows its answer to, for respond.
func withFilter(ctx context.Context, within, lang string) context.Context {
	f := answerFilter{within: cleanWithin(within), lang: strings.ToLower(strings.TrimSpace(lang))}
	if f == (answerFilter{}) {
		return ctx
	}
	return context.WithValue(ctx, answerFilterKey{}, f)
}

// withPrefixFilter is withFilter for a tool whose within is the start of a path.
func withPrefixFilter(ctx context.Context, within string) context.Context {
	if within = cleanWithin(within); within == "" {
		return ctx
	}
	return context.WithValue(ctx, answerFilterKey{}, answerFilter{within: within, prefix: true})
}

func cleanWithin(within string) string {
	return strings.TrimPrefix(strings.TrimSpace(within), "./")
}

// languageAliases are the names people use for languages the index names
// otherwise.
var languageAliases = map[string]string{
	"golang": "go", "js": "javascript", "node": "javascript", "ts": "typescript", "py": "python", "python3": "python",
	"rb": "ruby", "rs": "rust", "kt": "kotlin", "cs": "c_sharp", "c#": "c_sharp", "csharp": "c_sharp", "c++": "cpp",
	"cxx": "cpp", "sh": "bash", "shell": "bash", "yml": "yaml", "md": "markdown", "ex": "elixir",
}

// maxFilterHints bounds the names suggested for a filter that matches nothing.
const maxFilterHints = 3

// unmatchedFilter is the answer to a call whose filter names no indexed file,
// or nil when r stands: it has rows, it had no filter, or its filter matches
// files and the zero is a real one.
func (s *Server) unmatchedFilter(ctx context.Context, r *Response) *Response {
	f, ok := ctx.Value(answerFilterKey{}).(answerFilter)
	if !ok || len(r.Items) > 0 || r.IndexRevision == 0 || s.deps.Registry == nil {
		return nil
	}
	files, err := s.indexFileList(ctx, r.IndexRevision)
	if err != nil || len(files) == 0 {
		return nil
	}
	withinOK, langOK := f.within == "", f.lang == ""
	for _, file := range files {
		if !inPathScope(s.deps.PathScope, file.Path) {
			continue
		}
		// With regard to case: endpoints, tables and system compare so, and a
		// folder in another case was a zero there.
		withinOK = withinOK || matchesWithinPath(file.Path, f.within) || (f.prefix && strings.HasPrefix(file.Path, f.within))
		langOK = langOK || strings.ToLower(file.Language) == f.lang
		if withinOK && langOK {
			return nil
		}
	}
	out := &Response{IndexRevision: r.IndexRevision, IndexStatus: r.IndexStatus, Summary: "Nothing was looked at."}
	var clauses []string
	if !withinOK {
		clauses = append(clauses, fmt.Sprintf("no indexed file is at or under %q", f.within))
		note := "within takes a file or folder as the index records it, from the project root."
		if near := s.nearFolders(files, f.within); len(near) > 0 {
			note += " Did you mean " + strings.Join(near, ", ") + "?"
		} else {
			note += " A folder that is excluded, or new and not indexed yet, matches nothing either."
		}
		out.Notes = append(out.Notes, note)
	}
	if !langOK {
		clauses = append(clauses, fmt.Sprintf("no indexed file is in a language named %q", f.lang))
		out.Notes = append(out.Notes, s.languageHint(files, f.lang))
	}
	out.filterClause = strings.Join(clauses, "; ")
	return out
}

// nearFolders are the indexed folders and files whose last name is, or is
// nearly, the last name of within; best first.
func (s *Server) nearFolders(files []indexedPath, within string) []string {
	want := strings.ToLower(path.Base(strings.TrimSuffix(within, "/")))
	if want == "" || want == "." || want == "/" {
		return nil
	}
	type hit struct {
		path string
		dist int
	}
	var hits []hit
	seen := map[string]bool{}
	consider := func(p, shown string) {
		if seen[shown] {
			return
		}
		seen[shown] = true
		// At most a third of the name may differ, so a short name is not
		// "near" every other short name.
		if d := nameDistance(strings.ToLower(path.Base(p)), want); d == 0 || d <= min(2, len(want)/3) {
			hits = append(hits, hit{shown, d})
		}
	}
	for _, f := range files {
		if !inPathScope(s.deps.PathScope, f.Path) {
			continue
		}
		consider(f.Path, f.Path)
		for d := path.Dir(f.Path); d != "." && d != "/" && !seen[d+"/"]; d = path.Dir(d) {
			consider(d, d+"/")
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.dist != b.dist {
			return a.dist - b.dist
		}
		if d := strings.Count(a.path, "/") - strings.Count(b.path, "/"); d != 0 {
			return d
		}
		return strings.Compare(a.path, b.path)
	})
	var out []string
	for _, h := range hits[:min(len(hits), maxFilterHints)] {
		out = append(out, h.path)
	}
	return out
}

// languageHint names the language meant, when it is one the index holds, and
// the languages that can be passed.
func (s *Server) languageHint(files []indexedPath, lang string) string {
	counts := map[string]int{}
	for _, f := range files {
		if f.Language != "" && inPathScope(s.deps.PathScope, f.Path) {
			counts[strings.ToLower(f.Language)]++
		}
	}
	names := make([]string, 0, len(counts))
	for n := range counts {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b string) int {
		if counts[a] != counts[b] {
			return counts[b] - counts[a]
		}
		return strings.Compare(a, b)
	})
	hint := ""
	if to, ok := languageAliases[lang]; ok && counts[to] > 0 {
		hint = fmt.Sprintf("Pass lang=%s. ", to)
	}
	const most = 12
	more := ""
	if len(names) > most {
		more = fmt.Sprintf(" and %d more", len(names)-most)
		names = names[:most]
	}
	return hint + "Languages in this index: " + strings.Join(names, ", ") + more + "."
}

// nameDistance is the number of single-character edits between two names.
func nameDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	if d := len(x) - len(y); d > 2 || d < -2 {
		return max(d, -d) // too far to be near: not worth the table
	}
	prev := make([]int, len(y)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := range x {
		cur := make([]int, len(y)+1)
		cur[0] = i + 1
		for j := range y {
			cost := 1
			if x[i] == y[j] {
				cost = 0
			}
			cur[j+1] = min(prev[j+1]+1, cur[j]+1, prev[j]+cost)
		}
		prev = cur
	}
	return prev[len(y)]
}
