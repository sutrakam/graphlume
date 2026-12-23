package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestALombokGetterIsNotBoundToAnotherClass: @Data generates getName() at
// compile time, so tree-sitter sees no such method on Person. A call
// p.getName() must not be bound to the getName() an unrelated class declares.
func TestALombokGetterIsNotBoundToAnotherClass(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	files := map[string]string{
		"src/main/java/demo/Person.java": "package demo;\n\nimport lombok.Data;\n\n@Data\npublic class Person {\n    private String name;\n}\n",
		"src/main/java/demo/Other.java":  "package demo;\n\npublic class Other {\n    public String getName() { return \"x\"; }\n}\n",
		"src/main/java/demo/Main.java":   "package demo;\n\npublic class Main {\n    void run() {\n        Person p = new Person();\n        p.getName();\n    }\n}\n",
	}
	for p, body := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "resolve", "--accuracy", "fast"); err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	out, err := run(t, root, "query", `SELECT d.fqn AS target, e.confidence AS conf FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id WHERE e.index_run_id = :run AND d.name = 'getName' AND s.name = 'run'`)
	if err != nil {
		t.Fatalf("query: %v\n%s", err, out)
	}
	if strings.Contains(out, "Other") && !strings.Contains(out, "low") {
		t.Errorf("p.getName() bound to Other.getName above low confidence:\n%s", out)
	}
}
