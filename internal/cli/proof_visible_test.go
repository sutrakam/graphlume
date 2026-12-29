package cli

import (
	"strings"
	"testing"
)

// A TypeScript project indexed with no compiler indexer must say so, and
// name the install command. Nothing is downloaded.
func TestStatusSaysTypeScriptIsHeuristicWithoutAnIndexer(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"package.json": `{"name":"web","version":"1.0.0"}`,
		"src/app.ts": `export function greet(name: string): string {
  return "hi " + name
}
export function main() { return greet("world") }
`,
	})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init --index: %v\n%s", err, out)
	}
	out, err := run(t, root, "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	lower := strings.ToLower(out)
	if !strings.Contains(lower, "typescript") || !strings.Contains(lower, "heuristic") {
		t.Errorf("status does not say TypeScript is heuristic:\n%s", out)
	}
	if !strings.Contains(out, "graphlume indexers") && !strings.Contains(out, "indexers install") && !strings.Contains(out, "graphlume resolve") {
		t.Errorf("status does not name how to get compiler proof:\n%s", out)
	}

	callers, err := run(t, root, "callers", "greet")
	if err != nil {
		t.Fatalf("callers: %v\n%s", err, callers)
	}
	if strings.Contains(strings.ToLower(callers), "exact") && !strings.Contains(strings.ToLower(callers), "heuristic") {
		// An exact label on a heuristic TypeScript edge is the failure.
		if strings.Contains(callers, "exact") {
			t.Errorf("callers labelled a TypeScript edge exact without a compiler index:\n%s", callers)
		}
	}
}
