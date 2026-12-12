package doccheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/cli"
)

func fixtureTree() *cobra.Command {
	root := &cobra.Command{Use: "graphlume"}
	root.PersistentFlags().String("repo", "", "")
	idx := &cobra.Command{Use: "index"}
	exp := &cobra.Command{Use: "export", Run: func(*cobra.Command, []string) {}}
	exp.Flags().IntP("limit", "n", 0, "")
	idx.AddCommand(exp)
	root.AddCommand(idx)
	return root
}

func TestExtractFindsFencedAndInlineMentions(t *testing.T) {
	md := "Run `graphlume index export --limit 5` first.\n\n```bash\n$ graphlume index export -n 3 | head\nls\n```\nprose graphlume init is ignored\n"
	got := Extract(md)
	if len(got) != 2 {
		t.Fatalf("want 2 mentions, got %+v", got)
	}
	if got[1].Text != "graphlume index export -n 3" || got[1].Line != 4 {
		t.Fatalf("pipeline not cut: %+v", got[1])
	}
}

// A line of command output that starts with a version ("graphlume v1.1.0 →
// v1.2.0 at /usr/local/bin/graphlume") names no command; no command is named
// like a version.
func TestExtractSkipsVersionOutputLines(t *testing.T) {
	md := "```\n$ graphlume upgrade\ngraphlume v1.1.0 → v1.2.0 at /usr/local/bin/graphlume\ngraphlume 1.2.0 (commit abc)\ngraphlume dev\n```\n"
	got := Extract(md)
	if len(got) != 1 || got[0].Text != "graphlume upgrade" {
		t.Fatalf("want only the upgrade command, got %+v", got)
	}
}

func TestCheckReportsUnknownCommandsAndFlags(t *testing.T) {
	root := fixtureTree()
	cases := map[string]bool{ // text -> problem expected
		"graphlume index export --limit=5 --repo x": false,
		"graphlume index export -n 5":               false,
		"graphlume index export --nope":             true,
		"graphlume index export -z":                 true,
		"graphlume missed":                          true,
		"graphlume index export <path>":             false,
		"graphlume --repo . index export":           false,
	}
	for text, bad := range cases {
		ms := Extract("`" + text + "`")
		if len(ms) != 1 {
			t.Fatalf("%s: not extracted", text)
		}
		if got := Check(root, ms[0]) != ""; got != bad {
			t.Errorf("%s: problem=%v want %v (%s)", text, got, bad, Check(root, ms[0]))
		}
	}
}

// TestDocsNameRealFlags holds every docs/**/*.md and README.md mention of a
// graphlume command or flag to the command tree cli.NewRoot builds.
func TestDocsNameRealFlags(t *testing.T) {
	repo := filepath.Join("..", "..")
	root := cli.NewRoot()
	var files []string
	files = append(files, filepath.Join(repo, "README.md"))
	_ = filepath.WalkDir(filepath.Join(repo, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") && !skipped(filepath.ToSlash(p)) {
			files = append(files, p)
		}
		return nil
	})
	var problems []Problem
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range Extract(string(raw)) {
			if why := Check(root, m); why != "" && !deliberate[m.Text] {
				problems = append(problems, Problem{File: f, Line: m.Line, Mention: m.Text, Reason: why})
			}
		}
	}
	for _, p := range problems {
		t.Error(p)
	}
}

// deliberate lists mentions that exist to show an error: the reference shows
// what the CLI says for a command it does not have.
var deliberate = map[string]bool{
	"graphlume nosuchcmd --json": true,
	"graphlume missed":           true,
}

// skipped reports whether a document is history rather than reference: plans
// and audits describe commands that were proposed, and may name ones never built.
func skipped(p string) bool {
	for _, h := range []string{"docs/plans/", "docs/superpowers/", "docs/rfc-review/", "-audit-", "-strategy-", "gap-analysis", "docs/design/"} { // publish: private path
		if strings.Contains(p, h) {
			return true
		}
	}
	return false
}

// TestScoopInstructionHasOneSource holds the Scoop install command to one
// place. installation.md carries the instruction that works today (install by
// manifest URL, since there is no bucket yet); distribution.md links to it
// rather than repeating a bucket command that does not exist.
func TestScoopInstructionHasOneSource(t *testing.T) {
	repo := filepath.Join("..", "..")
	dist, err := os.ReadFile(filepath.Join(repo, "docs", "operations", "distribution.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dist), "scoop install") {
		t.Error("docs/operations/distribution.md repeats a Scoop install command; link to docs/getting-started/installation.md#scoop instead")
	}
	if !strings.Contains(string(dist), "installation.md#scoop") {
		t.Error("docs/operations/distribution.md does not link to the Scoop section of installation.md")
	}
	inst, err := os.ReadFile(filepath.Join(repo, "docs", "getting-started", "installation.md"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(inst), "scoop install "); n != 1 {
		t.Errorf("docs/getting-started/installation.md has %d Scoop install commands, want 1", n)
	}
}
