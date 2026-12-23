package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWhyExplainsARecordedCall: why names the edge's confidence, what
// produced it and where it is written.
func TestWhyExplainsARecordedCall(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { helper() }\n\nfunc helper() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "resolve", "--foreground"); err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	out, err := run(t, root, "why", "main", "helper")
	if err != nil {
		t.Fatalf("why: %v\n%s", err, out)
	}
	for _, want := range []string{"CALLS", "main.go:3"} {
		if !strings.Contains(out, want) {
			t.Errorf("why lacks %q:\n%s", want, out)
		}
	}
	none, err := run(t, root, "why", "helper", "main")
	if err != nil || !strings.Contains(none, "unresolved, not proof") {
		t.Errorf("no edge: %v\n%s", err, none)
	}
}

// TestLogsPrintsTheEndAndRefusesPaths: logs reads only plain names under
// .graphlume/logs.
func TestLogsPrintsTheEndAndRefusesPaths(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	dir := filepath.Join(root, IndexDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		b.WriteString("line ")
		b.WriteString(strings.Repeat("x", i%3))
		b.WriteString("\n")
	}
	b.WriteString("the last line\n")
	if err := os.WriteFile(filepath.Join(dir, "enrich.log"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "logs", "-n", "3")
	if err != nil || !strings.HasSuffix(strings.TrimSpace(out), "the last line") || strings.Count(out, "\n") != 3 {
		t.Errorf("logs -n 3: %v\n%q", err, out)
	}
	if _, err := run(t, root, "logs", "../../etc/passwd"); err == nil {
		t.Error("a path was accepted as a log name")
	}
}

// TestLogsHub: the portal's hub log and the network ledger live under the
// user's ~/.graphlume, not the project's index; logs reads them by name.
func TestLogsHub(t *testing.T) {
	root := isolateHome(t)
	userDir := filepath.Join(os.Getenv("HOME"), ".graphlume")
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "hub.log"), []byte("hub one\nhub two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "network.jsonl"), []byte("{\"host\":\"example.test\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, t.TempDir(), "logs", "hub", "-n", "1")
	if err != nil || strings.TrimSpace(out) != "hub two" {
		t.Errorf("logs hub: %v\n%q", err, out)
	}
	out, err = run(t, t.TempDir(), "logs", "network")
	if err != nil || !strings.Contains(out, "example.test") {
		t.Errorf("logs network: %v\n%q", err, out)
	}
	_ = root
}

// TestLogsFollowWaits: --follow on a log that does not exist yet waits for it
// to appear and prints what is written, instead of exiting.
func TestLogsFollowWaits(t *testing.T) {
	isolateHome(t)
	userDir := filepath.Join(os.Getenv("HOME"), ".graphlume")
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := NewRoot()
	out := &syncBuffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"--project", t.TempDir(), "--quiet", "logs", "hub", "--follow"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("logs --follow returned before the log existed: %v\n%s", err, out.String())
	case <-time.After(700 * time.Millisecond):
	}
	if err := os.WriteFile(filepath.Join(userDir, "hub.log"), []byte("late line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "late line") && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(out.String(), "late line") {
		t.Errorf("the line written after the wait was not printed: %q", out.String())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("logs --follow did not stop on cancel")
	}
}
