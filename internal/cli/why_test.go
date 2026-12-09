package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
