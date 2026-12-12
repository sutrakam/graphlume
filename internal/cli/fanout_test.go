package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Audit check 4: import fan-out is not certainty, and a call that more than
// one overload could take is ambiguous.

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, dir, step...); err != nil {
			t.Fatalf("%v: %v\n%s", step, err, out)
		}
	}
	return dir
}

// TestImpactOfAnExportImportedByManyFilesClaimsNothingExact: one module-level
// export read (never called) by 120 route files. The answer must hold no
// exact edge, no high risk, and no claim that it saw every use.
func TestImpactOfAnExportImportedByManyFilesClaimsNothingExact(t *testing.T) {
	parallelTest(t)
	files := map[string]string{"src/config.ts": "export const config = { port: 8080, name: \"svc\" };\n"}
	for i := 1; i <= 120; i++ {
		files[fmt.Sprintf("src/routes/r%d.ts", i)] = fmt.Sprintf(
			"import { config } from \"../config\";\n\nexport const route%d = { path: \"/r%d\", port: config.port };\n", i, i)
	}
	dir := writeTree(t, files)

	out, err := run(t, dir, "tool", "call", "impact", "name=config", "min_confidence=low")
	if err != nil {
		t.Fatalf("impact: %v\n%s", err, out)
	}
	for _, bad := range []string{"confidence=exact", "epistemic: exact", "Risk high", "risk high"} {
		if strings.Contains(out, bad) {
			t.Errorf("impact on an export imported by 120 files says %q:\n%s", bad, out)
		}
	}
	jsonOut, err := run(t, dir, "tool", "call", "impact", "name=config", "min_confidence=low", "--json")
	if err == nil && strings.Contains(jsonOut, `"confidence": "exact"`) {
		t.Errorf("impact --json lists an exact edge:\n%s", jsonOut)
	}
}

// TestCallsOfSameArityOverloadsAreAmbiguous: Java and C# types with two
// one-argument overloads, called with arguments whose types the resolver does
// not read. Asked about either overload, callers and impact open AMBIGUOUS,
// and no call is bound above low to either overload.
func TestCallsOfSameArityOverloadsAreAmbiguous(t *testing.T) {
	parallelTest(t)
	dir := writeTree(t, map[string]string{
		"java/app/Printer.java": `package app;

public class Printer {
    public void print(String text) { }

    public void print(Integer number) { }
}
`,
		"java/app/Report.java": `package app;

public class Report {
    public void run(Printer p, Object value) {
        p.print(value.toString());
        p.print(lookup());
    }

    private Integer lookup() { return 1; }
}
`,
		"cs/Printer.cs": `namespace Shop
{
    public class Printer
    {
        public void Print(string text) { }

        public void Print(int number) { }
    }

    public class Report
    {
        public void Run(Printer p, object value)
        {
            p.Print(value.ToString());
            p.Print(Lookup());
        }

        private int Lookup() { return 1; }
    }
}
`,
	})
	cases := []struct{ name, path, line string }{
		{"print", "java/app/Printer.java", "4"},
		{"print", "java/app/Printer.java", "6"},
		{"Print", "cs/Printer.cs", "5"},
		{"Print", "cs/Printer.cs", "7"},
	}
	for _, c := range cases {
		for _, tool := range []string{"callers", "impact"} {
			out, err := run(t, dir, "tool", "call", tool, "name="+c.name, "path="+c.path, "line="+c.line)
			if err != nil {
				t.Fatalf("%s %s:%s: %v\n%s", tool, c.path, c.line, err, out)
			}
			first := ""
			for _, l := range strings.Split(out, "\n") {
				if l != "" && !strings.HasPrefix(l, "===") {
					first = l
					break
				}
			}
			if !strings.HasPrefix(first, "AMBIGUOUS") {
				t.Errorf("%s on the overload at %s:%s does not open AMBIGUOUS: %q", tool, c.path, c.line, first)
			}
			if strings.Contains(out, "epistemic: exact") {
				t.Errorf("%s on the overload at %s:%s claims epistemic exact", tool, c.path, c.line)
			}
		}
	}
	db := corpusDB(t, dir)
	if n := scalar(t, db, `
		SELECT COUNT(*) FROM edges_v e JOIN symbols s ON s.id = e.dst_id
		 WHERE e.kind = 'CALLS' AND s.name IN ('print', 'Print') AND e.confidence <> 'low'`); n != 0 {
		t.Errorf("%d call(s) of an overload the call site cannot choose are bound above low", n)
	}
}
