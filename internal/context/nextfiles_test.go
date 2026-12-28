package context

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// writeTree writes files under a new directory and returns it.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestAPackNamesTheFilesTheBudgetCut: source files that ranked past the file
// budget are named by path; a test file is not among them.
func TestAPackNamesTheFilesTheBudgetCut(t *testing.T) {
	files := map[string]string{"go.mod": "module example.com/pay\n\ngo 1.22\n"}
	for i := range 6 {
		files[fmt.Sprintf("p%d/ledger.go", i)] = fmt.Sprintf(
			"package p%d\n\n// RefundLedger settles a refund ledger.\nfunc RefundLedger%d() int { return %d }\n", i, i, i)
	}
	files["p0/ledger_test.go"] = "package p0\n\nimport \"testing\"\n\nfunc TestRefundLedger(t *testing.T) { RefundLedger0() }\n"
	reg, g, run := indexFixture(t, writeTree(t, files))

	budget := DefaultBudget()
	budget.MaxFiles = 2
	pack, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{Task: "settle the refund ledger", Budget: budget})
	if err != nil {
		t.Fatal(err)
	}
	var note string
	for _, n := range pack.Notes {
		if _, after, ok := strings.Cut(n, "Next files by rank: "); ok {
			note = after
		}
	}
	if note == "" {
		t.Fatalf("the files past the budget are not named: %q", pack.Notes)
	}
	if strings.Contains(note, "_test.go") {
		t.Errorf("a test file is named among the source files: %q", note)
	}
	for _, it := range pack.Items {
		if strings.Contains(note, it.Path) {
			t.Errorf("%s is in the pack and among the files left out: %q", it.Path, note)
		}
	}

	budget.MaxFiles = 20
	pack, err = NewAssembler().Assemble(context.Background(), reg, g, run, Request{Task: "settle the refund ledger", Budget: budget})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range pack.Notes {
		if strings.Contains(n, "Next files by rank") {
			t.Errorf("nothing was cut, yet the pack names files left out: %q", n)
		}
	}
}

// TestOnlyTestsAreShownAsTests: a type named PromptSpec in Go code is a type,
// and a fixture type in a test file keeps its kind; the test beside it is a test.
func TestOnlyTestsAreShownAsTests(t *testing.T) {
	reg, g, run := indexFixture(t, writeTree(t, map[string]string{
		"go.mod":         "module example.com/p\n\ngo 1.22\n",
		"prompt.go":      "package p\n\n// PromptSpec is the prompt spec of a task.\ntype PromptSpec struct{ Goal string }\n\nfunc BuildPromptSpec() PromptSpec { return PromptSpec{} }\n",
		"prompt_test.go": "package p\n\nimport \"testing\"\n\n// promptSpecCase is one prompt spec case.\ntype promptSpecCase struct{ name string }\n\nfunc TestPromptSpec(t *testing.T) { _ = promptSpecCase{}; BuildPromptSpec() }\n",
	}))
	pack, err := NewAssembler().Assemble(context.Background(), reg, g, run, Request{Task: "prompt spec case"})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, it := range pack.Items {
		kinds[it.Name] = it.Kind
	}
	if k, ok := kinds["PromptSpec"]; !ok || k == string(model.KindTest) {
		t.Errorf("PromptSpec is shown as %q (in pack: %v), want a type", k, ok)
	}
	if k, ok := kinds["promptSpecCase"]; ok && k == string(model.KindTest) {
		t.Errorf("the fixture type promptSpecCase is shown as a test")
	}
	if k, ok := kinds["TestPromptSpec"]; !ok || k != string(model.KindTest) {
		t.Errorf("TestPromptSpec is shown as %q (in pack: %v), want test", k, ok)
	}
}

func TestATypeIsATestByNameOnlyWhereTestsAreTypes(t *testing.T) {
	for _, c := range []struct {
		lang, name string
		want       bool
	}{
		{"java", "CallbackControllerTest", true},
		{"c_sharp", "PaymentTests", true},
		{"java", "KeySpec", false},
		{"go", "SpeedTest", false},
		{"python", "PromptSpec", false},
	} {
		if got := isTestName(c.name) && testNamesTypes(c.lang, c.name); got != c.want {
			t.Errorf("%s %s: test = %v, want %v", c.lang, c.name, got, c.want)
		}
	}
}
