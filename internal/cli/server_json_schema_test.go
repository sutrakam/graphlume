package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

// registrySchemaURL is the schema server.json names. The MCP Registry
// validates a publish against it, so a field it refuses is found here, before
// the release job runs.
const registrySchemaURL = "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json"

// registrySchemaCopy is that schema, downloaded once on 13 Dec 2026 so the test
// makes no network request.
// sha256: 3fba09590c99f61735d234822279f4223fab9e300c0a81e81c91ab62a4114de0
// Upstream: github.com/modelcontextprotocol/registry (Apache-2.0, MIT for older
// contributions). When server.json moves to a newer $schema, vendor that file
// beside this one and change both constants.
var registrySchemaCopy = filepath.Join("testdata", "mcp-registry", "server.schema-2025-12-11.json")

func TestServerJSONMatchesTheRegistrySchema(t *testing.T) {
	parallelTest(t)
	var doc map[string]any
	if err := json.Unmarshal([]byte(repoFile(t, "server.json")), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["$schema"] != registrySchemaURL {
		t.Fatalf("server.json names $schema %v; the vendored copy is %s. Vendor the new schema and update this test", doc["$schema"], registrySchemaURL)
	}
	raw, err := os.ReadFile(registrySchemaCopy)
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	rs, err := s.Resolve(&jsonschema.ResolveOptions{BaseURI: registrySchemaURL})
	if err != nil {
		t.Fatalf("resolve the registry schema: %v", err)
	}
	if err := rs.Validate(doc); err != nil {
		t.Errorf("server.json does not match the MCP Registry schema: %v", err)
	}
}

// The check must be able to fail: a description over the registry's
// 100-character limit and a missing version are both refused.
func TestServerJSONSchemaCheckCanFail(t *testing.T) {
	parallelTest(t)
	raw, err := os.ReadFile(registrySchemaCopy)
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	rs, err := s.Resolve(&jsonschema.ResolveOptions{BaseURI: registrySchemaURL})
	if err != nil {
		t.Fatal(err)
	}
	long := make([]byte, 101)
	for i := range long {
		long[i] = 'a'
	}
	for name, doc := range map[string]map[string]any{
		"description too long": {"name": "io.github.sutrakam/graphlume", "description": string(long), "version": "1.1.0"},
		"no version":           {"name": "io.github.sutrakam/graphlume", "description": "x"},
		"bad name":             {"name": "graphlume", "description": "x", "version": "1.1.0"},
	} {
		if rs.Validate(doc) == nil {
			t.Errorf("%s: the registry schema accepted it", name)
		}
	}
}
