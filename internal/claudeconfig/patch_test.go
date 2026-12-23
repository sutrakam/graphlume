package claudeconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeJSONUntouchedOutsideKey(t *testing.T) {
	var b strings.Builder
	b.WriteString("{\n  \"zeta\": 1.0,\n  \"projects\": {\n")
	for i := 0; i < 2000; i++ {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString(`    "/p/` + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + `": {"allowedTools": [], "n": 1e3, "deep": {"a": {"b": [1, 2, 3]}}}`)
	}
	b.WriteString("\n  },\n  \"mcpServers\": {\n    \"other\": {\"command\": \"x\"}\n  },\n  \"tail\": true\n}\n")
	in := b.String()

	out, err := SetNested([]byte(in), "mcpServers", "graphlume", map[string]any{"command": "graphlume", "args": []string{"serve"}})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	i := strings.Index(in, "    \"other\"")
	if !strings.HasPrefix(got, in[:i]) {
		t.Fatal("bytes before the mcpServers members changed")
	}
	if !strings.HasSuffix(got, "\n  },\n  \"tail\": true\n}\n") || !strings.Contains(got, `"other": {"command": "x"},`+"\n"+`    "graphlume": {`) {
		t.Fatalf("unexpected tail:\n%s", got[i:])
	}
	back, removed, err := RemoveNested(out, "mcpServers", "graphlume")
	if err != nil || !removed || string(back) != in {
		t.Fatalf("remove did not restore the file: removed=%v err=%v", removed, err)
	}
	// Replacing an existing entry changes only that value.
	again, err := SetNested(out, "mcpServers", "graphlume", map[string]any{"command": "g2"})
	if err != nil || !strings.Contains(string(again), `"command": "g2"`) || !strings.HasPrefix(string(again), in[:i]) {
		t.Fatalf("replace: %v", err)
	}
}

func TestLargeIntegerPreserved(t *testing.T) {
	in := `{"id": 12345678901234567890123, "f": 1.50, "mcpServers": {}}`
	out, err := SetNested([]byte(in), "mcpServers", "graphlume", map[string]any{"command": "g"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), `{"id": 12345678901234567890123, "f": 1.50, "mcpServers": {`) {
		t.Fatalf("number literals changed: %s", out)
	}
	fresh, err := SetNested(nil, "mcpServers", "graphlume", map[string]any{"command": "g"})
	if err != nil || !strings.Contains(string(fresh), `"graphlume"`) {
		t.Fatalf("fresh: %v %s", err, fresh)
	}
	if _, err := SetNested([]byte(`{"mcpServers": []}`), "mcpServers", "g", map[string]any{}); err == nil {
		t.Fatal("a non-object key must be refused")
	}
	if _, err := SetNested([]byte(`{// c`+"\n"+`}`), "mcpServers", "g", map[string]any{}); err == nil {
		t.Fatal("comments must be refused")
	}
}

func TestConcurrentClientWriteRetried(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	if err := os.WriteFile(path, []byte(`{"a": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func() ([]byte, error) { return ReadFile(path) }
	change := func(c bool) func([]byte) ([]byte, error) {
		return func(b []byte) ([]byte, error) {
			return SetNested(b, "mcpServers", "graphlume", map[string]any{"command": "g"})
		}
	}
	write := func(b []byte) error { return os.WriteFile(path, b, 0o600) }

	// The client writes once while the edit is computed: the edit is redone
	// on the new contents.
	n := 0
	_, _, err := Apply(path, read, func(b []byte) ([]byte, error) {
		if n++; n == 1 {
			if err := os.WriteFile(path, []byte(`{"a": 1, "client": "wrote this"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return change(true)(b)
	}, write)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "wrote this") || !strings.Contains(string(got), `"graphlume"`) || n != 2 {
		t.Fatalf("the client's write was lost or the edit not retried (n=%d): %s", n, got)
	}

	// A client that keeps writing: fail, and write nothing.
	m := 0
	_, _, err = Apply(path, read, func(b []byte) ([]byte, error) {
		m++
		if err := os.WriteFile(path, []byte(strings.Repeat(" ", m)+`{"a": 1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		return []byte(`{"b": 2}`), nil
	}, write)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
	if got, _ := os.ReadFile(path); strings.Contains(string(got), `"b"`) {
		t.Fatal("wrote over a file that kept changing")
	}
}
