package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/jsonschema"
)

// TestJSONOutputsCarrySchemaVersion: every --json document that is an object
// carries "schema_version" as its first key, whichever way it is built; a
// document a standard fixes (SARIF, CycloneDX) and a top-level list do not.
func TestJSONOutputsCarrySchemaVersion(t *testing.T) {
	parallelTest(t)
	type typed struct {
		Items []string `json:"items"`
	}
	for name, v := range map[string]any{
		"map":    map[string]any{"a": 1},
		"empty":  map[string]any{},
		"struct": typed{},
		"ptr":    &typed{},
	} {
		var buf bytes.Buffer
		if err := emitJSON(&buf, v); err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if doc["schema_version"] != float64(JSONSchemaVersion) {
			t.Errorf("%s: schema_version = %v\n%s", name, doc["schema_version"], buf.String())
		}
		if !strings.HasPrefix(buf.String(), "{\n  \"schema_version\"") && name != "empty" {
			t.Errorf("%s: schema_version is not the first key\n%s", name, buf.String())
		}
	}

	var buf bytes.Buffer
	if err := emitJSON(&buf, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "schema_version") {
		t.Errorf("a list gained a key: %s", buf.String())
	}
	buf.Reset()
	if err := emitStandardJSON(&buf, map[string]any{"version": "2.1.0"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "schema_version") {
		t.Errorf("a standard document gained a key: %s", buf.String())
	}

	buf.Reset()
	writeJSONError(&buf, errors.New("boom"))
	if !strings.Contains(buf.String(), `"schema_version": 1`) {
		t.Errorf("error document lacks schema_version: %s", buf.String())
	}

	root := isolate(t)
	gitRepo(t, root, map[string]string{"a.txt": "x\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"reload"}, {"--version"}, {"hooks"}} {
		cmd := NewRoot()
		var out, errb bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errb)
		executeRootArgs(context.Background(), cmd, append([]string{"--project", root, "--quiet", "--json"}, args...), &out, &errb)
		var doc map[string]any
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
		if doc["schema_version"] != float64(JSONSchemaVersion) {
			t.Errorf("%v: schema_version = %v", args, doc["schema_version"])
		}
	}

	// No command writes a --json document around emitJSON.
	enc := regexp.MustCompile(`json\.NewEncoder\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "commands.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if enc.Match(b) {
			t.Errorf("%s encodes a document with json.NewEncoder; use emitJSON (or emitStandardJSON)", f)
		}
	}
}

// TestSchemasMatchStructs: docs/reference/schemas holds one JSON Schema for
// each document in JSONDocuments, generated from its Go struct. Run
// `go run ./scripts/schemas` to refresh them after changing a struct.
func TestSchemasMatchStructs(t *testing.T) {
	docs := JSONDocuments()
	if len(docs) == 0 {
		t.Fatal("no documents registered")
	}
	dir := filepath.Join("..", "..", "docs", "reference", "schemas")
	for name, v := range docs {
		want, err := jsonschema.Render(name, v, JSONSchemaVersion)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := os.ReadFile(filepath.Join(dir, name+".schema.json"))
		if err != nil {
			t.Fatalf("%s: %v (run go run ./scripts/schemas)", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s.schema.json is out of step with its struct; run go run ./scripts/schemas", name)
		}
		if !strings.Contains(string(got), `"schema_version"`) {
			t.Errorf("%s: schema lacks schema_version", name)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := strings.TrimSuffix(e.Name(), ".schema.json")
		if _, ok := docs[n]; !ok && strings.HasSuffix(e.Name(), ".schema.json") {
			t.Errorf("%s has no registered document", e.Name())
		}
	}
}

// topLevelKeyCount counts how often key appears at the top level of the JSON
// object in doc; a decoded map would hide a duplicate.
func topLevelKeyCount(t *testing.T, doc, key string) (n int, isObject bool) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(doc))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return 0, false
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		if k == key {
			n++
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return n, true
}

// TestSchemaVersionIsTheDocumentVersionOnly: the commands that report the
// index database's version name it "index_schema_version", so "schema_version"
// appears once in their --json document and is the document's version.
func TestSchemaVersionIsTheDocumentVersionOnly(t *testing.T) {
	parallelTest(t)
	root := fixtureCopyHeuristic(t, "payment-platform")
	gitRepo(t, root, nil)
	scratch := t.TempDir()
	runs := [][]string{
		{"status"},
		{"index", "export", "--allow-dirty", "--out", filepath.Join(scratch, "export")},
		{"snapshot", "pack", "--allow-dirty", "--out", filepath.Join(scratch, "snap.tar.gz")},
		{"snapshot", "pull", "--force", "--from", filepath.Join(scratch, "snap.tar.gz")},
		{"index", "import", "--force", filepath.Join(scratch, "export")},
		{"init"},
	}
	for _, args := range runs {
		out, stderr, err := runSplit(t, root, append([]string{"--json"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s\n%s", args, err, out, stderr)
		}
		n, obj := topLevelKeyCount(t, out, "schema_version")
		if !obj || n != 1 {
			t.Errorf("%v: schema_version appears %d times (object %v)\n%s", args, n, obj, out)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if doc["schema_version"] != float64(JSONSchemaVersion) {
			t.Errorf("%v: schema_version = %v, want %d", args, doc["schema_version"], JSONSchemaVersion)
		}
		if _, ok := doc["index_schema_version"]; !ok && args[0] != "init" {
			t.Errorf("%v: no index_schema_version\n%s", args, out)
		}
	}
}
