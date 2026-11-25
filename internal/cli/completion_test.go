package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestCompletionCommand(t *testing.T) {
	root := NewRoot()
	buf := new(bytes.Buffer)
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"completion", "bash"})

	if err := root.Execute(); err != nil {
		t.Fatalf("completion bash failed: %v", err)
	}
	output := buf.String()
	if !strings.Contains(output, "complete -o default -F") && !strings.Contains(output, "bash completion") {
		t.Errorf("expected bash completion script, got %s", output[:min(100, len(output))])
	}

	buf.Reset()
	root.SetArgs([]string{"completion", "invalid-shell"})
	if err := root.Execute(); err == nil {
		t.Error("expected error for invalid shell, got nil")
	}
}
