package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// exitCodeRow matches one row of the top-level exit-code table in docs/CLI.md:
// `| 3 | Operational: no index, ... |`.
var exitCodeRow = regexp.MustCompile(`^\|\s*(\d+)\s*\|\s*(.+?)\s*\|\s*$`)

// docExitCodes returns the code -> meaning rows of the "## Exit codes" section
// of docs/CLI.md, stopping at the next level-2 heading or rule.
func docExitCodes(t *testing.T) map[int]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "CLI.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[int]string{}
	in := false
	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case line == "## Exit codes":
			in = true
			continue
		case in && (strings.HasPrefix(line, "## ") || line == "---"):
			return rows
		case !in:
			continue
		}
		m := exitCodeRow.FindStringSubmatch(line)
		if m == nil || m[1] == "Code" {
			continue
		}
		code, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("docs/CLI.md exit-code row %q: %v", line, err)
		}
		rows[code] = m[2]
	}
	return rows
}

// TestDocsExitCodesMatchCLI holds the exit-code table in docs/CLI.md to the
// constants in exitcodes.go: each code the CLI returns has one row, its
// meaning starts with the word the constant's comment names, and the table
// lists no other code.
func TestDocsExitCodesMatchCLI(t *testing.T) {
	want := map[int]struct {
		constant int
		meaning  string
	}{
		0: {0, "OK"},
		1: {exitCodeVerdict, "Verdict"},
		2: {exitCodeUsage, "Usage"},
		3: {exitCodeOperational, "Operational"},
		4: {exitCodeRefused, "Refused by policy"},
	}
	got := docExitCodes(t)
	for code, w := range want {
		if w.constant != code {
			t.Fatalf("exitcodes.go constant for code %d is %d; the table and the constants disagree", code, w.constant)
		}
		meaning, ok := got[code]
		if !ok {
			t.Errorf("docs/CLI.md exit-code table has no row for %d", code)
			continue
		}
		if !strings.HasPrefix(meaning, w.meaning) {
			t.Errorf("docs/CLI.md says %d is %q; want a meaning starting %q", code, meaning, w.meaning)
		}
	}
	for code := range got {
		if _, ok := want[code]; !ok {
			t.Errorf("docs/CLI.md exit-code table lists code %d, which the CLI never returns", code)
		}
	}
}

// TestVerifyHelpExitCodesMatchCLI holds the exit codes in verify's help text,
// and the comment in action.yml that states them, to the codes verify
// returns: 1 for a fact, 3 (operational) when nothing was verified.
func TestVerifyHelpExitCodesMatchCLI(t *testing.T) {
	long := newVerifyCmd(nil).Long
	unverified := regexp.MustCompile(`(?m)^\s*(\d+)\s+unverified\b`).FindStringSubmatch(long)
	if unverified == nil || unverified[1] != strconv.Itoa(exitCodeOperational) {
		t.Errorf("verify help gives unverified as %v; verify returns %d", unverified, exitCodeOperational)
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "2 when nothing was verified") {
		t.Error("action.yml says verify exits 2 when nothing was verified; it exits 3")
	}
}
