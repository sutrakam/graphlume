package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/report"
)

// TestActionCommentIncludesVerifyFindings renders the sticky pull-request
// comment the Action posts from fixture impact, verify and hotspots output,
// byte for byte against a golden file (GRAPHLUME_UPDATE_GOLDEN=1 rewrites
// it). The comment carries verify's results as raw factors: broken callers
// counted by the confidence of the call, new table writes and configuration
// key names, untested changed symbols beside their file's commit count, the
// changed hotspots, policy and credential findings, and the commands that run
// the tests found. Rendering reads only the three files, so the same inputs
// give the same bytes.
func TestActionCommentIncludesVerifyFindings(t *testing.T) {
	root := isolate(t)
	fixture := func(name string) string { return filepath.Join("testdata", "pr-comment", name) }
	args := []string{"report", "pr",
		"--impact", fixture("impact.json"), "--verify", fixture("verify.json"), "--hotspots", fixture("hotspots.json")}

	got, err := run(t, root, args...)
	if err != nil {
		t.Fatalf("report pr: %v\n%s", err, got)
	}
	again, err := run(t, root, args...)
	if err != nil || again != got {
		t.Fatalf("report pr is not deterministic (err %v)", err)
	}

	golden := filepath.Join("testdata", "pr-comment", "comment.golden")
	if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (GRAPHLUME_UPDATE_GOLDEN=1 writes it): %v", err)
	}
	if got != string(want) {
		t.Errorf("comment differs from %s (GRAPHLUME_UPDATE_GOLDEN=1 rewrites it):\n%s", golden, got)
	}

	// The golden is reviewed once; these say what it must keep saying.
	for _, must := range []string{
		report.PRMarker,
		"| Change checks | **fail**: 3 fact(s), 6 lead(s), 1 unknown(s) |",
		"#### Broken callers",
		"exact (compiler-proven) 1, high 1, medium 1",
		"#### New database writes", "writes payments",
		"#### New configuration keys", "| SAVE\\_MODE |",
		"#### Untested changed symbols", "| Refund | store.go | 14 |",
		"#### Changed hotspots", "| store.go | 14 | 5321 | 9 | 22 |",
		"#### Policy violations and credential files", "secret\\_path",
		"#### Other findings", "unreached\\_test",
		"#### Tests to run", "go test -race . -run '^(TestPlace)$'", "(cd web && go test -race ./cart",
		"#### Not checked",
	} {
		if !strings.Contains(got, must) {
			t.Errorf("comment lacks %q", must)
		}
	}
	// Raw factors, not a verdict of the comment's own: the hotspot score is
	// relative to one repository and one window, and is not printed.
	if strings.Contains(got, "| 61 |") || strings.Contains(strings.ToLower(got), "hotspot score") {
		t.Error("comment prints the hotspot score")
	}
	// Repository text stays inert: no mention, no HTML, no link.
	for _, bad := range []string{"@maintainers", "<img", "](https://example.invalid)"} {
		if strings.Contains(got, bad) {
			t.Errorf("untrusted text %q reached the comment raw", bad)
		}
	}
	if len(got) > report.MaxPRCommentChars {
		t.Errorf("comment is %d characters, over the %d cap", len(got), report.MaxPRCommentChars)
	}
}
