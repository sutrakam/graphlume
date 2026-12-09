package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// tests prints the commands that run what it found, and --json carries them.
func TestTestsCommandPrintsMinimalRunCommands(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/shop\n\ngo 1.22\n",
		"orders/orders.go": `package orders

func Place(id string) string { return "placed " + id }
`,
		"orders/orders_test.go": `package orders

import "testing"

func TestPlaceSaysPlaced(t *testing.T) {
	if Place("1") != "placed 1" {
		t.Fatal("wrong")
	}
}
`,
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
	if !strings.Contains(out, "go test -race ./orders -run '^(TestPlaceSaysPlaced)$'") {
		t.Fatalf("no minimal run command:\n%s", out)
	}

	out, err = run(t, root, "--json", "tests", "Place")
	if err != nil {
		t.Fatalf("tests --json: %v\n%s", err, out)
	}
	var rep struct {
		Tests []json.RawMessage `json:"tests"`
		Plan  struct {
			Commands []struct {
				Runner  string `json:"runner"`
				Dir     string `json:"dir"`
				Command string `json:"command"`
				Signal  string `json:"signal"`
			} `json:"commands"`
		} `json:"plan"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(rep.Tests) == 0 || len(rep.Plan.Commands) != 1 {
		t.Fatalf("tests %d, commands %+v\n%s", len(rep.Tests), rep.Plan.Commands, out)
	}
	if c := rep.Plan.Commands[0]; c.Runner != "go" || c.Dir != "." || c.Signal != "graph" {
		t.Errorf("command = %+v", c)
	}
}

// tests --gaps lists what changing a symbol reaches that no test was found
// for, in queue order, and says which ordering keys it had.
func TestTestsGapsListsTheGapQueue(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/shop\n\ngo 1.22\n",
		"orders/orders.go": `package orders

func Place(id string) string { return "placed " + id }

func Checkout(id string) string { return Place(id) }

func Reorder(id string) string { return Place(id) + Checkout(id) }
`,
	})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "--json", "tests", "Place", "--gaps")
	if err != nil {
		t.Fatalf("tests --gaps: %v\n%s", err, out)
	}
	var rep struct {
		Queue struct {
			Entries []struct {
				Name string `json:"name"`
			} `json:"entries"`
			TraceLoaded bool   `json:"trace_loaded"`
			Order       string `json:"order"`
		} `json:"queue"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	var names []string
	for _, e := range rep.Queue.Entries {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "Checkout,Reorder" {
		t.Errorf("queue = %v, want Checkout (called by Reorder) then Reorder", names)
	}
	if rep.Queue.TraceLoaded || rep.Queue.Order == "" {
		t.Errorf("queue trace_loaded %t, order %q", rep.Queue.TraceLoaded, rep.Queue.Order)
	}

	out, err = run(t, root, "tests", "Place", "--gaps")
	if err != nil {
		t.Fatalf("tests --gaps: %v\n%s", err, out)
	}
	for _, want := range []string{"Checkout", "Reorder", "with no test found", "Trace data: not loaded", "Churn is not a key"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not say %q:\n%s", want, out)
		}
	}
}
