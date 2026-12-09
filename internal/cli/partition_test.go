package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

var partitionFixture = map[string]string{
	"go.mod": "module example.com/shop\n\ngo 1.22\n",
	"orders/place.go": `package orders

func Place(id string) string { return Validate(id) }

func Validate(id string) string { return id }
`,
	"billing/refund.go": `package billing

func Refund(id string) string { return "refunded " + id }
`,
	"web/cart.go": `package web

func Render(id string) string { return "cart " + id }
`,
}

// partition groups what must change together and keeps the rest apart; an
// explicit empty change set is a read one, and the report is deterministic.
func TestPartitionCommandGroupsCoupledTargets(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, partitionFixture)
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "--json", "partition", "Render", "Place", "Refund", "Validate", "--changed", "")
	if err != nil {
		t.Fatalf("partition: %v\n%s", err, out)
	}
	var rep struct {
		Partitions []struct {
			Members []struct {
				Name string `json:"name"`
			} `json:"members"`
			Couplings []struct {
				Reason string `json:"reason"`
			} `json:"couplings"`
		} `json:"partitions"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	var groups []string
	for _, p := range rep.Partitions {
		var names []string
		for _, m := range p.Members {
			names = append(names, m.Name)
		}
		groups = append(groups, strings.Join(names, "+"))
	}
	if got := strings.Join(groups, " | "); got != "Refund | Place+Validate | Render" {
		t.Fatalf("partitions = %s\n%s", got, out)
	}

	again, err := run(t, root, "--json", "partition", "Validate", "Refund", "Place", "Render", "--changed", "")
	if err != nil || again != out {
		t.Errorf("partition depends on argument order (err %v):\n%s\nvs\n%s", err, again, out)
	}

	text, err := run(t, root, "partition", "Render", "Place", "Refund", "Validate")
	if err != nil {
		t.Fatalf("partition: %v\n%s", err, text)
	}
	for _, want := range []string{"3 partition(s) for 4 target(s)", "same_file", "INDEPENDENCE UNPROVEN"} {
		if !strings.Contains(text, want) {
			t.Errorf("output does not say %q:\n%s", want, text)
		}
	}

	if _, err := run(t, root, "partition", "NoSuchSymbol"); err == nil ||
		!strings.Contains(err.Error(), "NoSuchSymbol") {
		t.Errorf("an unknown target: err = %v", err)
	}
}
