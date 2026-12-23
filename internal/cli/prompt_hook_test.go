package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runHook runs the CLI with stdin as its standard input and keeps
// standard output and standard error apart, as a hook runner sees them.
func runHook(t *testing.T, projectRoot string, stdin io.Reader, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runHookContext(t, context.Background(), projectRoot, stdin, args...)
}

// runHookContext is runHook under ctx.
func runHookContext(t *testing.T, ctx context.Context, projectRoot string, stdin io.Reader, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := NewRoot()
	var out, errb bytes.Buffer
	root.SetIn(stdin)
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"--project", projectRoot, "--quiet"}, args...))
	err = root.ExecuteContext(ctx)
	return out.String(), errb.String(), err
}

// writeHookProject writes a small Go project with names a prompt can hit.
func writeHookProject(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"billing/charge.go": "package billing\n\n// ChargeCard charges a card once.\nfunc ChargeCard(amount int) error {\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n",
		"billing/refund.go": "package billing\n\nfunc RefundCard(amount int) error { return ChargeCard(-amount) }\n",
	}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestPromptHookGolden pins the --hook contract: the UserPromptSubmit JSON it
// reads on standard input, the JSON it writes on standard output, and the
// refusals, byte for byte. GRAPHLUME_UPDATE_GOLDEN=1 rewrites the golden file.
func TestPromptHookGolden(t *testing.T) {
	root := isolate(t)
	writeHookProject(t, root)
	for _, args := range [][]string{{"init"}, {"index", "--full"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	cases := []struct {
		name  string
		env   string
		stdin string
	}{
		{"grounded", "1", `{"session_id":"s1","transcript_path":"/t.jsonl","cwd":"/w","permission_mode":"default","hook_event_name":"UserPromptSubmit","prompt":"make ChargeCard retry on timeout"}`},
		{"grounding off", "0", `{"hook_event_name":"UserPromptSubmit","prompt":"make ChargeCard retry on timeout"}`},
		{"grounding left at the default", "", `{"hook_event_name":"UserPromptSubmit","prompt":"make ChargeCard retry on timeout"}`},
		{"no event name", "1", `{"prompt":"make ChargeCard retry on timeout"}`},
		{"empty prompt", "1", `{"hook_event_name":"UserPromptSubmit","prompt":""}`},
		{"another event", "1", `{"hook_event_name":"PreToolUse","prompt":"x"}`},
		{"no prompt field", "1", `{"hook_event_name":"UserPromptSubmit"}`},
		{"not JSON", "1", `fix ChargeCard`},
		{"empty input", "1", ""},
		{"whitespace only", "1", " \n\t"},
	}
	var b strings.Builder
	for _, c := range cases {
		t.Setenv("GRAPHLUME_PROMPT_GROUNDING", c.env)
		stdout, stderr, err := runHook(t, root, strings.NewReader(c.stdin), "prompt", "--hook", "--timeout-ms", "5000")
		b.WriteString("=== " + c.name + "\n")
		b.WriteString("--- stdin\n" + c.stdin + "\n")
		b.WriteString("--- stdout\n" + stdout)
		if stderr != "" {
			b.WriteString("--- stderr\n" + stderr)
		}
		if err != nil {
			b.WriteString("--- error\n" + err.Error() + "\n")
		}
		// Whatever --hook prints on standard output is one line of JSON.
		if stdout != "" {
			if strings.Count(stdout, "\n") != 1 || !json.Valid([]byte(stdout)) {
				t.Errorf("%s: standard output is not one line of JSON: %q", c.name, stdout)
			}
		}
		if err == nil && stdout == "" {
			t.Errorf("%s: success with nothing on standard output", c.name)
		}
	}
	got := strings.ReplaceAll(b.String(), root, "<ROOT>")

	golden := filepath.Join("testdata", "prompt_hook.golden")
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
		t.Errorf("prompt --hook output changed.\n--- got\n%s\n--- want\n%s", got, want)
	}
}

// A hook whose standard input stays open and silent is an error after the
// timeout, never a hang.
func TestPromptHookNeverWaitsForever(t *testing.T) {
	root := isolate(t)
	t.Setenv("GRAPHLUME_PROMPT_GROUNDING", "1")
	old := hookInputTimeout
	hookInputTimeout = 150 * time.Millisecond
	t.Cleanup(func() { hookInputTimeout = old })

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() }) // lets the abandoned reader finish
	start := time.Now()
	_, _, err := runHook(t, root, pr, "prompt", "--hook")
	if err == nil || !strings.Contains(err.Error(), "no input on standard input") {
		t.Fatalf("silent standard input: err = %v, want a timeout error", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("--hook waited %s on silent standard input", d)
	}
}

// A terminal (or any device) on standard input is refused at once: --hook
// never sits waiting for someone to type JSON.
func TestPromptHookRefusesADeviceAtOnce(t *testing.T) {
	root := isolate(t)
	t.Setenv("GRAPHLUME_PROMPT_GROUNDING", "1")
	dev, err := os.Open(os.DevNull)
	if err != nil {
		t.Skipf("no null device: %v", err)
	}
	defer func() { _ = dev.Close() }()
	start := time.Now()
	_, _, err = runHook(t, root, dev, "prompt", "--hook")
	if err == nil {
		t.Fatal("--hook accepted the null device as input")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("--hook took %s to refuse a device", d)
	}
}

// Input over the cap is refused rather than read without bound.
func TestPromptHookCapsItsInput(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	big := `{"hook_event_name":"UserPromptSubmit","prompt":"` + strings.Repeat("a", hookInputLimit) + `"}`
	_, _, err := runHook(t, root, strings.NewReader(big), "prompt", "--hook")
	if err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatalf("oversized input: err = %v, want a refusal", err)
	}
}

// Without --hook the task is a required argument, as before.
func TestPromptNeedsATaskWithoutHook(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "prompt"); err == nil {
		t.Fatalf("prompt with no task and no --hook succeeded:\n%s", out)
	}
}
