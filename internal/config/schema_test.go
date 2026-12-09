package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigSchemaMatchesStructs(t *testing.T) {
	want, err := RepoConfigSchema()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "graphlume.schema.json"))
	if err != nil {
		t.Fatalf("read the committed schema: %v (regenerate with: go run ./scripts/schemas)", err)
	}
	if string(got) != string(want) {
		t.Fatal("docs/reference/graphlume.schema.json is stale; regenerate with: go run ./scripts/schemas")
	}
	for _, key := range []string{`"max_file_bytes"`, `"incremental_engine"`, `"language_overrides"`, `"additionalProperties": false`} {
		if !strings.Contains(string(want), key) {
			t.Errorf("schema lacks %s", key)
		}
	}
}

func TestValidateRepoConfigIssues(t *testing.T) {
	src := "project:\n  name: x\nindex:\n  max_file_bytes: lots\n  bogus: 1\nlanguages: go\n"
	issues, err := ValidateRepoConfig([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{4: "index.max_file_bytes", 5: "index.bogus", 6: "languages"}
	if len(issues) != len(want) {
		t.Fatalf("issues = %v", issues)
	}
	for _, i := range issues {
		if want[i.Line] != i.Key {
			t.Errorf("line %d: key %q, want %q", i.Line, i.Key, want[i.Line])
		}
	}
	if ok, _ := ValidateRepoConfig([]byte("# nothing\n")); len(ok) != 0 {
		t.Errorf("empty config has issues: %v", ok)
	}
}
