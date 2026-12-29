package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability"
)

// A symbol with more covering tests than one page must not dump every row.
func TestCLITestsAnswerStaysInsideTheInlineBudget(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	var tests strings.Builder
	tests.WriteString("package orders\n\nimport \"testing\"\n\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&tests, "func TestPlaceCase%03d(t *testing.T) {\n\tif Place(\"%d\") == \"\" {\n\t\tt.Fatal(\"empty\")\n\t}\n}\n\n", i, i)
	}
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/shop\n\ngo 1.22\n",
		"orders/orders.go": `package orders

func Place(id string) string { return "placed " + id }
`,
		"orders/orders_test.go": tests.String(),
	})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	out, err := run(t, root, "tests", "Place")
	if err != nil {
		t.Fatalf("tests: %v\n%s", err, out)
	}
	if len(out) > capability.DefaultAnswerBytes {
		t.Fatalf("tests answer is %d bytes, want at most %d\n%s", len(out), capability.DefaultAnswerBytes, firstLinesCLI(out, 8))
	}
	if !strings.Contains(out, "80 test(s)") {
		t.Errorf("answer does not state the real total of 80:\n%s", firstLinesCLI(out, 12))
	}
	rows := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "TestPlaceCase") {
			rows++
		}
	}
	if rows == 0 || rows > capability.DefaultAnswerItems {
		t.Errorf("listed %d tests, want 1 to %d", rows, capability.DefaultAnswerItems)
	}
	if !strings.Contains(out, "--offset") {
		t.Errorf("truncated answer does not say how to read the next page:\n%s", firstLinesCLI(out, 20))
	}

	page2, err := run(t, root, "tests", "Place", "--offset", "50")
	if err != nil {
		t.Fatalf("tests --offset 50: %v\n%s", err, page2)
	}
	if !strings.Contains(page2, "TestPlaceCase050") && !strings.Contains(page2, "TestPlaceCase079") {
		t.Errorf("second page does not name a later test:\n%s", firstLinesCLI(page2, 20))
	}
}

func TestCLIPlanChangeAnswerStaysInsideTheInlineBudget(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	var src strings.Builder
	src.WriteString("package orders\n\nfunc Place(id string) string { return id }\n\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&src, "func Caller%03d() string { return Place(\"%d\") }\n", i, i)
	}
	writeFiles(t, root, map[string]string{
		"go.mod":           "module example.com/shop\n\ngo 1.22\n",
		"orders/orders.go": src.String(),
	})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "plan-change", "Place")
	if err != nil {
		t.Fatalf("plan-change: %v\n%s", err, out)
	}
	if len(out) > capability.DefaultAnswerBytes {
		t.Fatalf("plan-change answer is %d bytes, want at most %d\n%s", len(out), capability.DefaultAnswerBytes, firstLinesCLI(out, 8))
	}
	if !strings.Contains(out, "80 direct caller") {
		t.Errorf("plan does not state the real caller total:\n%s", firstLinesCLI(out, 12))
	}
}
