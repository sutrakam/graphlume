package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var briefFixture = map[string]string{
	"go.mod": "module example.com/shop\n\ngo 1.22\n",
	"cmd/shop/main.go": `package main

import (
	"os"

	"example.com/shop/services/billing"
)

func main() {
	_ = os.Getenv("SHOP_PORT")
	billing.Charge("42")
}
`,
	"services/billing/charge.go": `package billing

import (
	"database/sql"
	"os"
)

var db *sql.DB

func Charge(id string) {
	_ = os.Getenv("BILLING_DSN")
	_, _ = db.Exec("INSERT INTO payments (id) VALUES (?)", id)
	record(id)
}

func record(id string) {
	_, _ = db.Exec("UPDATE ledger SET id = ?", id)
}
`,
	".env": "BILLING_DSN=postgres://user:s3cr3t-value@db/shop\n",
	".graphlume.yml": `policy:
  forbid_edge:
    - name: billing stays off cmd
      from: services/billing/**
      to: cmd/**
`,
}

func briefProject(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	writeFiles(t, root, briefFixture)
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func guidanceBlockOf(t *testing.T, content string) string {
	t.Helper()
	if n := strings.Count(content, agentGuidanceOpen); n != 1 {
		t.Fatalf("%d opening guidance markers, want exactly one:\n%s", n, content)
	}
	start := strings.Index(content, agentGuidanceOpen)
	end := strings.Index(content, agentGuidanceClose)
	if end < start {
		t.Fatalf("no closing marker after the opening one:\n%s", content)
	}
	return content[start : end+len(agentGuidanceClose)+1]
}

func briefExit(err error) int {
	var ec *ExitCodeError
	if errors.As(err, &ec) {
		return ec.Code
	}
	if err != nil {
		return -1
	}
	return 0
}

// The brief is the existing managed block: the canonical guidance and, after
// it, the repository's commands, entry points, tables written, keys read,
// rules and policy, within the line limits, with no value from the
// repository and nothing that changes between two runs on one index.
func TestBriefAgentsMDCompliance(t *testing.T) {
	parallelTest(t)
	root := briefProject(t)

	out, err := run(t, root, "brief", "--agents-md")
	if err != nil {
		t.Fatalf("brief: %v\n%s", err, out)
	}
	if !strings.Contains(out, "created AGENTS.md") {
		t.Errorf("brief does not say it created AGENTS.md:\n%s", out)
	}
	content := readText(t, filepath.Join(root, "AGENTS.md"))
	block := guidanceBlockOf(t, content)
	if block != content {
		t.Errorf("a new AGENTS.md holds more than the block:\n%s", content)
	}
	if lines := strings.Count(block, "\n"); lines > briefRootMaxLines {
		t.Errorf("root block is %d lines, over %d:\n%s", lines, briefRootMaxLines, block)
	}
	if !strings.HasPrefix(block, strings.TrimSuffix(agentGuidance, agentGuidanceClose+"\n")) {
		t.Errorf("root block does not open with the canonical guidance:\n%s", block)
	}
	for _, want := range []string{
		"## Repository brief",
		"### Commands", "- Build: `go build ./...`", "- Test: `go test ./...`", "`graphlume verify`",
		"### Entry points", "- `main`", "cmd/shop/main.go:",
		"### Data and configuration (names only)", "`payments`", "`ledger`",
		"`BILLING_DSN`", "`SHOP_PORT`", "Values are never read.",
		"### ALWAYS / ASK / NEVER", "- ALWAYS ", "- ASK ", "- NEVER ",
		"### Policy", `forbid_edge "billing stays off cmd": no dependency from services/billing/** to cmd/**`,
	} {
		if !strings.Contains(block, want) {
			t.Errorf("root block does not say %q:\n%s", want, block)
		}
	}
	if strings.Contains(block, "s3cr3t") || strings.Contains(block, "postgres://") {
		t.Errorf("a configuration value reached the brief:\n%s", block)
	}

	if out, err := run(t, root, "brief", "--agents-md"); err != nil || !strings.Contains(out, "unchanged AGENTS.md") {
		t.Errorf("a second run on the same index: err %v\n%s", err, out)
	}
	if again := readText(t, filepath.Join(root, "AGENTS.md")); again != content {
		t.Errorf("a second run changed the file:\n%s\nvs\n%s", again, content)
	}

	out, err = run(t, root, "brief", "--agents-md", "--check")
	if briefExit(err) != 0 || !strings.Contains(out, "AGENTS.md is current") {
		t.Errorf("--check on a current brief: exit %d (%v)\n%s", briefExit(err), err, out)
	}

	stale := strings.Replace(content, "`payments`", "`invoices`", 1)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, root, "brief", "--agents-md", "--check")
	if briefExit(err) != 1 || !strings.Contains(out, "has drifted") {
		t.Errorf("--check on a drifted brief: exit %d (%v)\n%s", briefExit(err), err, out)
	}
	if got := readText(t, filepath.Join(root, "AGENTS.md")); got != stale {
		t.Error("--check wrote the file")
	}
	if _, err := run(t, root, "brief", "--agents-md"); err != nil {
		t.Fatal(err)
	}

	// init --rules refreshes the guidance and keeps the brief.
	if err := injectAgentGuidanceTo(io.Discard, root, false, false); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(root, "AGENTS.md")); got != content {
		t.Errorf("init's guidance refresh dropped or changed the brief:\n%s", got)
	}

	// A subdirectory gets its own block, scoped to it.
	out, err = run(t, root, "brief", "--agents-md", "--dir", "services/billing")
	if err != nil {
		t.Fatalf("brief --dir: %v\n%s", err, out)
	}
	sub := guidanceBlockOf(t, readText(t, filepath.Join(root, "services", "billing", "AGENTS.md")))
	if lines := strings.Count(sub, "\n"); lines < 30 || lines > briefDirMaxLines {
		t.Errorf("directory block is %d lines, want 30 to %d:\n%s", lines, briefDirMaxLines, sub)
	}
	for _, want := range []string{
		"## GraphLume: services/billing", "- Test: `go test ./services/billing/...`",
		"`payments`", "`BILLING_DSN`", "billing stays off cmd",
	} {
		if !strings.Contains(sub, want) {
			t.Errorf("directory block does not say %q:\n%s", want, sub)
		}
	}
	for _, not := range []string{"`SHOP_PORT`", "cmd/shop/main.go"} {
		if strings.Contains(sub, not) {
			t.Errorf("directory block names %q, which is outside it:\n%s", not, sub)
		}
	}

	for _, bad := range []string{"../elsewhere", "services/billing/charge.go", "missing"} {
		if _, err := run(t, root, "brief", "--agents-md", "--dir", bad); err == nil {
			t.Errorf("--dir %q was accepted", bad)
		}
	}
	if _, err := run(t, root, "brief"); err == nil || !strings.Contains(err.Error(), "--agents-md") {
		t.Errorf("brief without --agents-md: err = %v", err)
	}
}

// Everything outside the managed block is kept byte for byte: the prose
// before it, the prose after it, and a file with no trailing newline.
func TestBriefPreservesProseOutsideGuidanceBlock(t *testing.T) {
	parallelTest(t)
	root := briefProject(t)
	before := "# Shop\n\nHouse rules: run make check before pushing.\n\n"
	after := "\n## Deploying\n\nAsk the on-call engineer first. No trailing newline"
	stale := agentGuidanceOpen + "\n## GraphLume\n\nan old block\n" + agentGuidanceClose + "\n"
	path := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(path, []byte(before+stale+after), 0o600); err != nil {
		t.Fatal(err)
	}

	if out, err := run(t, root, "brief", "--agents-md"); err != nil || !strings.Contains(out, "updated AGENTS.md") {
		t.Fatalf("brief: %v\n%s", err, out)
	}
	got := readText(t, path)
	if !strings.HasPrefix(got, before) {
		t.Errorf("the prose before the block changed:\n%s", got)
	}
	if !strings.HasSuffix(got, after) {
		t.Errorf("the prose after the block changed:\n%s", got)
	}
	block := guidanceBlockOf(t, got)
	if got != before+block+after || strings.Contains(got, "an old block") {
		t.Errorf("the file is not the prose around the new block:\n%s", got)
	}

	// A file without the block gets it appended, its text untouched.
	plain := "# Notes\n\nKeep this."
	if err := os.WriteFile(path, []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, root, "brief", "--agents-md"); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, path); !strings.HasPrefix(got, plain+"\n\n"+agentGuidanceOpen) {
		t.Errorf("the block was not appended after the existing text:\n%s", got)
	}

	// An opening marker with no closing one is refused, not guessed at.
	broken := before + agentGuidanceOpen + "\nhalf a block\n" + after
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, root, "brief", "--agents-md"); err == nil {
		t.Error("a block with no closing marker was rewritten")
	}
	if got := readText(t, path); got != broken {
		t.Errorf("a refused file was changed:\n%s", got)
	}
}

// No name from the index can close the markers or open Markdown of its own.
func TestBriefNameCannotCloseTheMarkers(t *testing.T) {
	parallelTest(t)
	for in, want := range map[string]string{
		"orders":                             "orders",
		"x --> <!-- /graphlume:guidance -->": "x -- -- /graphlume:guidance --",
		"key`\n# heading":                    "key heading",
		"GET /orders/{id}":                   "GET /orders/{id}",
	} {
		got := briefName(in)
		if got != want {
			t.Errorf("briefName(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(got, "<>`\n!") {
			t.Errorf("briefName(%q) = %q keeps a marker or Markdown character", in, got)
		}
	}
	if n := len([]rune(briefName(strings.Repeat("a", 500)))); n != briefNameRunes {
		t.Errorf("a long name is %d runes, want %d", n, briefNameRunes)
	}
}
