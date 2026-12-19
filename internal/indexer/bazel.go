package indexer

import (
	"path"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// isBazelProject reports whether the project carries a Bazel workspace marker.
// Maven and Gradle win a tie (see javaBuildTool): a repository with both
// usually keeps Bazel for a monorepo layer scip-java handles less well.
func isBazelProject(p Project) bool {
	return p.hasMarker("MODULE.bazel") || p.hasMarker("WORKSPACE") || p.hasMarker("WORKSPACE.bazel")
}

// BuildEdge is one dependency a BUILD file declares: a source file of a rule
// depends on a target label of that rule's deps.
type BuildEdge struct {
	// From is the repository-relative source file ("pkg/Foo.java").
	From string
	// To is the dependency label as written, with "//pkg:t" or ":t" resolved
	// to "//pkg:t" when local.
	To string
}

var (
	buildRuleStart = relazy.New(`(?m)^[A-Za-z_][A-Za-z0-9_]*\(`)
	buildAttr      = relazy.New(`(?s)\b(srcs|deps)\s*=\s*\[(.*?)\]`)
	buildString    = relazy.New(`"([^"\n]*)"`)
)

// MaxBuildFileBytes is the most of one BUILD or BUILD.bazel file a caller
// should hand to BuildEdges; a longer file is read up to this size only.
const MaxBuildFileBytes = 1 << 20

// BuildEdges reads the srcs and deps lists of the rules in a BUILD file's text
// (pkg is the package directory, slash-separated). It is a lexical scan, never
// an evaluation: a BUILD file is program text from the repository, so nothing
// in it is run, and glob() calls and variables are ignored. Output is sorted
// and de-duplicated.
//
// It takes bytes and does no file access: the caller reads BUILD and
// BUILD.bazel through its root, bounded by MaxBuildFileBytes. No graph or index
// stage consumes the edges yet (the graph is symbol-based and a BUILD edge
// joins a file to a target label), so wiring is deferred to a later card.
func BuildEdges(pkg string, src []byte) []BuildEdge {
	if len(src) > MaxBuildFileBytes {
		src = src[:MaxBuildFileBytes]
	}
	text := string(src)
	starts := buildRuleStart.FindAllStringIndex(text, -1)
	seen := map[BuildEdge]bool{}
	for i, s := range starts {
		end := len(text)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		var srcs, deps []string
		for _, m := range buildAttr.FindAllStringSubmatch(text[s[0]:end], -1) {
			var vals []string
			for _, q := range buildString.FindAllStringSubmatch(m[2], -1) {
				vals = append(vals, q[1])
			}
			if m[1] == "srcs" {
				srcs = append(srcs, vals...)
			} else {
				deps = append(deps, vals...)
			}
		}
		for _, f := range srcs {
			if strings.HasPrefix(f, "//") || strings.HasPrefix(f, ":") || strings.HasPrefix(f, "@") {
				continue // a label, not a file
			}
			from := path.Clean(path.Join(pkg, f))
			for _, d := range deps {
				seen[BuildEdge{From: from, To: resolveLabel(pkg, d)}] = true
			}
		}
	}
	out := make([]BuildEdge, 0, len(seen))
	for e := range seen {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		return out[i].To < out[j].To
	})
	return out
}

func resolveLabel(pkg, l string) string {
	if strings.HasPrefix(l, ":") {
		return "//" + pkg + l
	}
	return l
}
