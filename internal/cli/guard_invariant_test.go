package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initGitRepoForGuard(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", "-A")
	runGit("commit", "-qm", "init")
}

func TestGuardDiffCLIE2E(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	initGitRepoForGuard(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.24\n",
		"pay/pack_test.go": `package pay

import "testing"

func TestPack(t *testing.T) {
	got := 42
	if got != 42 {
		t.Fatalf("want 42, got %d", got)
	}
}
`,
	})
	if _, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v", err)
	}

	// Clean working tree -> exit 0.
	out, code := exitCode(t, root, "guard", "diff", "--base", "HEAD")
	if code != 0 {
		t.Fatalf("clean guard diff exit = %d, want 0:\n%s", code, out)
	}

	// Introduce assertion erosion + t.Skip -> exit 2.
	if err := os.WriteFile(filepath.Join(root, "pay", "pack_test.go"), []byte(`package pay

import "testing"

func TestPack(t *testing.T) {
	t.Skip("skip")
}
`), 0o600); err != nil {
		t.Fatal(err)
	}

	out, code = exitCode(t, root, "guard", "diff", "--base", "HEAD", "--format", "json")
	if code != 1 {
		t.Fatalf("blocking guard diff exit = %d, want 1:\n%s", code, out)
	}
	var parsed guardDiffOutput
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal guard diff json: %v\n%s", err, out)
	}
	if parsed.BlockCount < 2 {
		t.Fatalf("block_count = %d, want >= 2: %+v", parsed.BlockCount, parsed)
	}

	// SARIF output also exits 2 and produces valid SARIF 2.1.0 JSON.
	sarifOut, sarifCode := exitCode(t, root, "guard", "diff", "--base", "HEAD", "--format", "sarif")
	if sarifCode != 1 {
		t.Fatalf("sarif guard diff exit = %d, want 1:\n%s", sarifCode, sarifOut)
	}
	if !strings.Contains(sarifOut, `"version": "2.1.0"`) {
		t.Fatalf("expected SARIF 2.1.0 output, got:\n%s", sarifOut)
	}
}

func TestInvariantCLIE2E(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	initGitRepoForGuard(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.24\n",
		"pay/pack.go": `package pay

func PackMessage(pin string) string {
	return "ok"
}
`,
	})
	if _, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v", err)
	}

	// Human add is immediately approved.
	out, err := run(t, root, "invariant", "add",
		"--target", "pay/pack.go::PackMessage",
		"--title", "Never log Field 52",
		"--body", "Use RedactField52() before logging.",
		"--severity", "block",
	)
	if err != nil {
		t.Fatalf("invariant add: %v\n%s", err, out)
	}
	if !strings.Contains(out, "[approved]") {
		t.Fatalf("expected [approved], got:\n%s", out)
	}

	// Pending add + review + approve.
	out, err = run(t, root, "--json", "invariant", "add",
		"--target", "pay/*",
		"--title", "Keep pure",
		"--body", "No network calls in pay package.",
		"--pending",
	)
	if err != nil {
		t.Fatalf("invariant add --pending: %v\n%s", err, out)
	}
	var added struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatalf("unmarshal add json: %v\n%s", err, out)
	}

	revOut, err := run(t, root, "invariant", "review")
	if err != nil {
		t.Fatalf("invariant review: %v\n%s", err, revOut)
	}
	if !strings.Contains(revOut, added.ID) {
		t.Fatalf("review queue missing %s:\n%s", added.ID, revOut)
	}

	if _, err := run(t, root, "invariant", "approve", added.ID); err != nil {
		t.Fatalf("invariant approve: %v", err)
	}

	listOut, err := run(t, root, "invariant", "list", "--status", "approved")
	if err != nil {
		t.Fatalf("invariant list: %v\n%s", err, listOut)
	}
	if !strings.Contains(listOut, "Never log Field 52") || !strings.Contains(listOut, "Keep pure") {
		t.Fatalf("list missing approved invariants:\n%s", listOut)
	}
}
