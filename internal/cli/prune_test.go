package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestOutlineJSONOfAnEmptyFile: an empty file saves nothing, reported as
// 0.0%, not the NaN% dividing by its length gave.
func TestOutlineJSONOfAnEmptyFile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "empty.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "--json", "outline", "empty.go")
	if err != nil {
		t.Fatalf("outline: %v\n%s", err, out)
	}
	var got struct {
		Saved string `json:"saved_tokens_pct"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.Saved != "0.0%" {
		t.Errorf("saved_tokens_pct = %q, want 0.0%%", got.Saved)
	}
}
