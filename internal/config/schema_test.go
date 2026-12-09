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

func TestValidateRepoConfigStringFieldRejectsOtherScalars(t *testing.T) {
	for _, v := range []string{"true", "5", "1.5"} {
		issues, err := ValidateRepoConfig([]byte("project:\n  name: " + v + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(issues) != 1 || issues[0].Key != "project.name" || issues[0].Line != 2 {
			t.Errorf("name: %s -> %v", v, issues)
		}
	}
	for _, v := range []string{`"5"`, "demo", "null"} {
		if issues, _ := ValidateRepoConfig([]byte("project:\n  name: " + v + "\n")); len(issues) != 0 {
			t.Errorf("name: %s -> %v", v, issues)
		}
	}
}

func TestReadRepoConfigIsBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RepoConfigName)
	if b, ok, err := ReadRepoConfig(path); err != nil || ok || b != nil {
		t.Errorf("missing: %q %v %v", b, ok, err)
	}
	if err := os.WriteFile(path, []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := ReadRepoConfig(path); err != nil || !ok || string(b) != "a: 1\n" {
		t.Errorf("small: %q %v %v", b, ok, err)
	}
	if err := os.WriteFile(path, make([]byte, maxRepoConfigBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadRepoConfig(path); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("oversize err = %v", err)
	}
}
