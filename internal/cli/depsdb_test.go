package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/deps"
)

// npmDepsFixture is an indexed TypeScript project that declares, locks,
// installs and imports @acme/payments 2.3.1, and declares lodash without
// installing it.
func npmDepsFixture(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	files := map[string]string{
		"package.json":      `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0", "lodash": "4.17.21"}}`,
		"package-lock.json": `{"lockfileVersion": 3, "packages": {"": {}, "node_modules/@acme/payments": {"version": "2.3.1"}, "node_modules/lodash": {"version": "4.17.21"}}}`,
		"node_modules/@acme/payments/package.json": `{"name": "@acme/payments", "version": "2.3.1", "types": "index.d.ts"}`,
		"node_modules/@acme/payments/index.d.ts": "/** Payments is the client. */\nexport declare class Payments {\n  constructor(apiKey: string);\n}\n" +
			"/** createClient makes a client. */\nexport declare function createClient(apiKey: string): Payments;\n",
		"src/app.ts": "import { createClient } from \"@acme/payments\";\nimport chunk from \"lodash/chunk\";\n\n" +
			"export function checkout(key: string) {\n  const c = createClient(key);\n  return chunk([c], 1);\n}\n",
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
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

// TestDepsWarmLookupStatusPrune drives the deps.db commands end to end: a
// lookup before any fill only reads and says so, warm fills what is
// imported and pinned and reports what is not on disk, lookup then answers
// from the pinned version, status and doctor state the size against the
// cap, and prune --all empties it.
func TestDepsWarmLookupStatusPrune(t *testing.T) {
	parallelTest(t)
	root := npmDepsFixture(t)
	db := deps.Path(root)

	out, err := run(t, root, "deps", "lookup", "@acme/payments", "createClient")
	if err != nil {
		t.Fatalf("lookup before warm: %v\n%s", err, out)
	}
	if !strings.Contains(out, "not indexed") || !strings.Contains(out, "deps warm") {
		t.Fatalf("lookup before warm:\n%s", out)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("a lookup created deps.db: %v", err)
	}

	out, err = run(t, root, "deps", "warm")
	if err != nil {
		t.Fatalf("warm: %v\n%s", err, out)
	}
	for _, want := range []string{"1 indexed", "@acme/payments", "2.3.1", "NOT AVAILABLE LOCALLY", "lodash", "never runs npm"} {
		if !strings.Contains(out, want) {
			t.Errorf("warm does not say %q:\n%s", want, out)
		}
	}

	out, err = run(t, root, "deps", "lookup", "@acme/payments", "createClient")
	if err != nil {
		t.Fatalf("lookup: %v\n%s", err, out)
	}
	for _, want := range []string{"@acme/payments 2.3.1 (npm", "export declare function createClient(apiKey: string): Payments",
		"// createClient makes a client.", "[high]"} {
		if !strings.Contains(out, want) {
			t.Errorf("lookup does not say %q:\n%s", want, out)
		}
	}
	out, err = run(t, root, "--json", "deps", "lookup", "@acme/payments/sub", "Payments")
	if err != nil {
		t.Fatalf("lookup --json: %v\n%s", err, out)
	}
	var ans struct {
		Status, Package, Version string
		Symbols                  []struct{ Name, Signature, Confidence string }
	}
	if err := json.Unmarshal([]byte(out), &ans); err != nil {
		t.Fatalf("lookup --json is not JSON: %v\n%s", err, out)
	}
	if ans.Status != "found" || ans.Package != "@acme/payments" || ans.Version != "2.3.1" ||
		len(ans.Symbols) != 1 || ans.Symbols[0].Confidence != "high" {
		t.Fatalf("lookup --json = %+v", ans)
	}

	out, err = run(t, root, "deps", "status")
	if err != nil || !strings.Contains(out, "1 package(s)") || !strings.Contains(out, "of the 50.0 MiB cap") {
		t.Fatalf("status: %v\n%s", err, out)
	}
	out, err = run(t, root, "doctor")
	if err != nil || !strings.Contains(out, "deps.db") || !strings.Contains(out, "1 package(s)") {
		t.Fatalf("doctor: %v\n%s", err, out)
	}

	out, err = run(t, root, "deps", "prune")
	if err != nil || strings.Contains(out, "removed") || !strings.Contains(out, "1 package(s)") {
		t.Fatalf("prune keeps what is still selected: %v\n%s", err, out)
	}
	out, err = run(t, root, "deps", "prune", "--all")
	if err != nil || !strings.Contains(out, "removed  npm @acme/payments 2.3.1") || !strings.Contains(out, "0 package(s)") {
		t.Fatalf("prune --all: %v\n%s", err, out)
	}
}

// TestDoctorWarnsWhenDepsDBIsOverTheCap: a cap lowered below what deps.db
// already holds is a warning with the remedy, not a silent overrun.
func TestDoctorWarnsWhenDepsDBIsOverTheCap(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	src := filepath.Join(t.TempDir(), "pkg")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "index.d.ts"), []byte("export declare function f(): void;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := deps.Open(ctx, deps.Path(root))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Fill(ctx, deps.Selection{Candidates: []deps.Candidate{{Ecosystem: deps.EcosystemNPM,
		ImportPath: "p", Module: "p", Version: "1.0.0", Dir: src}}}, deps.FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.RepoRoot = root
	if c := depsDoctorCheck(ctx, cfg); c.Status != "ok" {
		t.Fatalf("under the cap: %+v", c)
	}
	// What a cap lowered below the stored bytes looks like: zero bytes of
	// room, which no real setting allows, stands in for it.
	cfg.DepsMaxMB = 0
	if c := depsDoctorCheck(ctx, cfg); c.Status != "warn" || !strings.Contains(c.Remedy, "deps prune") {
		t.Fatalf("over the cap: %+v", c)
	}
}
