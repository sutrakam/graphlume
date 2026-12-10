package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/pattern"
)

// The pattern command prints matches, and with --rewrite the plan; it never
// writes a file.
func TestPatternCommandPlansAndNeverWrites(t *testing.T) {
	root := t.TempDir()
	src := "package a\n\nimport \"os\"\n\nfunc f(p string) {\n\tos.Remove(p)\n}\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cands := []pattern.Candidate{{Path: "a.go", Lang: "go"}, {Path: "b.py", Lang: "python"}}

	var out bytes.Buffer
	err := runPattern(context.Background(), &out, root, cands, patternOptions{snippet: "os.Remove($P);", lang: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "a.go:6") || !strings.Contains(out.String(), "1 match") {
		t.Fatalf("search output:\n%s", out.String())
	}

	out.Reset()
	err = runPattern(context.Background(), &out, root, cands, patternOptions{snippet: "os.Remove($P);", lang: "go", rewrite: "_ = os.Remove($P)"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "+\t_ = os.Remove(p)") || !strings.Contains(out.String(), "nothing written") {
		t.Fatalf("plan output:\n%s", out.String())
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != src {
		t.Fatal("the pattern command wrote a.go")
	}

	if err := runPattern(context.Background(), &out, root, cands, patternOptions{snippet: "os.Remove(", lang: "go"}); err == nil {
		t.Fatal("a snippet that does not parse was accepted")
	}
}
