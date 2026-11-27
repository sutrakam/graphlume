package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// tests prints the commands that run what it found, and --json carries them.
func TestTestsCommandPrintsMinimalRunCommands(t *testing.T) {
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
