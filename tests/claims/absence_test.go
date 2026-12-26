// Package claims scans the text GraphLume ships for wording that tells an
// agent something does not exist, or that it need not look again. An index answers what it found; it cannot see what it failed to
// parse, what it could not bind, or what lives outside it, so an empty answer
// is never evidence of absence. Shipped text says "found no X in the index",
// not "there is no X".
package claims

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const repoRoot = "../.."

// absencePattern is the wording that claims absence or forbids another look.
var absencePattern = regexp.MustCompile(`(?i)(` + strings.Join([]string{
	`does not exist`, `doesn't exist`, `do not exist`, `don't exist`, `no longer exists`,
	`no such`,
	`(do not|don't|no need to|never|stop) (search|grep|look)(ing)?( again| further| elsewhere)?`,
	`there (are|is) no (callers|references|usages|uses|calls)`,
	`not used anywhere`, `never (used|called)`, `is unused`, `are unused`,
	`nothing calls`, `nobody calls`, `no one calls`, `has no callers`,
	`\bno [a-z]+( [a-z]+)? (named|called) %q`,
}, "|") + `)`)

// boundedBy are phrases that turn a match into a claim about the index, or
// into a warning against the very conclusion the pattern names: "not proof
// the symbol does not exist", "no symbol named %q in the index".
var boundedBy = []string{
	"not proof", "in the index", "in this index", "found no", "the index has no",
	"unresolved, not absent", "lower bound",
}

// allowed are matches that are true statements about something other than
// the code an agent asks about (a file on disk, a database table, a token, a
// route of the REST API), or that warn against the absence conclusion in
// words boundedBy does not cover. Each names the file, a piece of the matched
// text, and why it may stay.
var allowed = []struct{ file, text, reason string }{
	{"internal/cli/brief.go", "it does not exist", "the AGENTS.md file is missing on disk, checked with stat"},
	{"internal/cli/commands.go", "edges pointing at symbols that do not exist", "describes dangling rows in the database"},
	{"internal/cli/doctor_policy.go", "does not exist)", "the policy file is missing on disk"},
	{"internal/cli/move.go", "a target that does not exist is", "a destination file on disk that move creates"},
	{"internal/cli/move.go", "no such file", "matches the operating system's error text for a missing file"},
	{"internal/cli/hooks.go", "no such program on PATH", "a --binary program missing from PATH, looked up on disk; not a claim about the index"},
	{"internal/cli/pattern.go", "no longer exists", "a file read from disk was deleted"},
	{"internal/mcp/pattern.go", "no longer exists", "a file read from disk was deleted"},
	{"internal/cli/resolve.go", "which does not exist until every file is parsed", "the symbol table during a run"},
	{"internal/cli/semantic_cmd.go", "are unused while semantic search is off", "stored vectors, not code"},
	{"internal/cli/serve_team.go", "does not exist for that token", "a tool outside a token's scope"},
	{"internal/cli/supplychain.go", "looks up a release that does not exist", "a package release a scanner looks up"},
	{"internal/cli/system.go", "a system that no longer exists", "an old index describes a past state"},
	{"internal/cli/system_index.go", "does not exist; name the repository directory", "a path on disk"},
	{"internal/cli/teamtokens.go", "has no token named %q", "a token in a tokens file"},
	{"internal/cli/tool.go", "no tool named %q", "a tool of the MCP profile"},
	{"internal/mcp/scope.go", "no tool named %q", "a tool of the MCP profile"},
	{"internal/restapi/restapi.go", "no tool named %q", "a tool of the MCP profile"},
	{"internal/restapi/restapi.go", "no such route", "a route of GraphLume's own REST API"},
	{"internal/restapi/restapi.go", "no such report", "a report of GraphLume's own REST API"},
	{"internal/cli/why.go", "when the log does not exist yet", "a log file on disk"},
	{"internal/cli/workspace.go", "no longer exists", "a registered project folder deleted from disk"},
	{"internal/cli/workspace_links.go", "a run that no longer exists", "an index run that was replaced"},
	{"internal/mcp/rename.go", "Do not treat this as evidence the symbol is unused", "warns against the absence conclusion"},
	{"internal/mcp/repofile.go", "no such file in the repository", "a named path that cannot be read from disk"},
	{"internal/mcp/skeleton.go", "no such file", "a named path that cannot be read from disk"},
	{"internal/mcp/structure.go", "what is unused", "part of a sentence about what a list is not"},
	{"internal/mcp/tools.go", "Never conclude a symbol is unused", "warns against the absence conclusion"},
	{"internal/mcp/verdict.go", "before concluding the symbol is unused", "warns against the absence conclusion"},
	{"internal/hookledger/session.go", "no such table", "matches SQLite's error text"},
	{"internal/hookledger/session.go", "no such column", "matches SQLite's error text"},
	{"internal/capability/impact/fromdiff.go", "does not exist in this registry", "an index run id in the database"},
	{"internal/capability/supplychain/report.go", "is not a finding that the vulnerable code is unused", "warns against the absence conclusion"},
	{"internal/context/assemble.go", "or the work does not exist in the repository yet", "offered as one of two possibilities, after saying nothing in the index matched"},
	{"editors/vscode/src/core/runner.ts", "does not exist", "the GraphLume binary or a folder on disk"},
	{"editors/vscode/src/core/args.ts", "never used", "a code comment about the CLI's own argument form"},
}

// goSources are the packages whose string literals reach an agent or a user:
// MCP tool descriptions, prompts and answers, the CLI's help and messages,
// the AGENTS.md/CLAUDE.md block and skills (written by internal/cli), hook
// messages, the REST API, and the notes of capabilities and context packs.
var goSources = []string{
	"cmd", "internal/cli", "internal/mcp", "internal/hookindex", "internal/hookledger",
	"internal/hookrouter", "internal/restapi", "internal/capability", "internal/context",
}

// textSources are shipped files that are not Go: plugin manifests, editor
// extensions and the registry manifests clients read tool text from.
var textSources = []string{
	".claude-plugin", ".cursor-plugin", "editors", "gemini-extension.json", "server.json",
	"smithery.yaml", "glama.json", "context7.json",
}

type hit struct{ file, text string }

func scanGo(t *testing.T, dir string) []hit {
	t.Helper()
	var out []hit
	err := filepath.WalkDir(filepath.Join(repoRoot, dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		rel := relPath(path)
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(lit.Value); err == nil && absencePattern.MatchString(s) {
				out = append(out, hit{rel, strings.Join(strings.Fields(s), " ")})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// skippedText are files and directories under textSources that ship nothing
// an agent reads: tests, lock files, licences and build output.
func skippedText(rel string, d fs.DirEntry) bool {
	name := d.Name()
	if d.IsDir() {
		return name == "test" || name == "node_modules" || name == "out" || name == "dist"
	}
	switch name {
	case "package-lock.json", "LICENSE", "NOTICE", "CHANGELOG.md":
		return true
	}
	ext := filepath.Ext(name)
	return ext == ".svg" || ext == ".png" || ext == ".vsix"
}

func scanText(t *testing.T, src string) []hit {
	t.Helper()
	var out []hit
	root := filepath.Join(repoRoot, src)
	if _, err := os.Stat(root); err != nil {
		return nil
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := relPath(path)
		if skippedText(rel, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		f, err := os.Open(path) //nolint:gosec // a file of this repository
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if line := sc.Text(); absencePattern.MatchString(line) {
				out = append(out, hit{rel, line})
			}
		}
		return sc.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func relPath(path string) string {
	rel, err := filepath.Rel(repoRoot, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func bounded(s string) bool {
	low := strings.ToLower(s)
	for _, q := range boundedBy {
		if strings.Contains(low, q) {
			return true
		}
	}
	return false
}

// TestShippedTextMakesNoAbsenceClaims fails on any shipped string that claims
// absence or forbids another search, unless it is bounded to the index or
// allowed above with its reason.
func TestShippedTextMakesNoAbsenceClaims(t *testing.T) {
	var hits []hit
	for _, dir := range goSources {
		hits = append(hits, scanGo(t, dir)...)
	}
	for _, src := range textSources {
		hits = append(hits, scanText(t, src)...)
	}
	if len(hits) == 0 {
		t.Fatal("no string matched at all: the scan is not reading the sources")
	}
	used := make([]bool, len(allowed))
	var bad []string
	for _, h := range hits {
		if bounded(h.text) {
			continue
		}
		ok := false
		for i, a := range allowed {
			if a.file == h.file && strings.Contains(h.text, a.text) {
				used[i], ok = true, true
			}
		}
		if !ok {
			m := absencePattern.FindString(h.text)
			bad = append(bad, h.file+": "+strconv.Quote(m)+" in "+strconv.Quote(clip(h.text, m)))
		}
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("absence claim: %s; say what the index found (\"found no ... in the index\"), or allow it in this test with a reason", b)
	}
	for i, a := range allowed {
		if !used[i] {
			t.Errorf("allowed entry matches nothing now, remove it: %s %q", a.file, a.text)
		}
	}
}

func clip(s, m string) string {
	s = strings.Join(strings.Fields(s), " ")
	i := strings.Index(strings.ToLower(s), strings.ToLower(m))
	if i < 0 || len(s) <= 160 {
		return s
	}
	lo, hi := max(0, i-70), min(len(s), i+len(m)+70)
	return s[lo:hi]
}

// TestAbsencePatternCatchesTheWordingItIsFor keeps the pattern honest.
func TestAbsencePatternCatchesTheWordingItIsFor(t *testing.T) {
	for _, s := range []string{
		"The symbol does not exist.", "There are no callers of Foo.", "Do not search again.",
		"This function is not used anywhere.", "No definition named %q.", "no such symbol",
		"Foo is unused.", "You don't need to look further; nothing calls it.",
	} {
		if !absencePattern.MatchString(s) {
			t.Errorf("not caught: %q", s)
		}
	}
	for _, s := range []string{
		"Found no definition named %q in the index.", "Absence here is not proof the symbol does not exist.",
	} {
		if absencePattern.MatchString(s) && !bounded(s) {
			t.Errorf("bounded wording flagged: %q", s)
		}
	}
}
