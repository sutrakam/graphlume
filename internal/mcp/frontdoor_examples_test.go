package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// TestFrontdoorExamplesCoverEveryAction: one example per routed action, in
// the order the refusals list them, each shown in the tool description.
func TestFrontdoorExamplesCoverEveryAction(t *testing.T) {
	parallelTest(t)
	got := make([]string, len(frontdoorExamples))
	for i, e := range frontdoorExamples {
		got[i] = e.Action
	}
	if !slices.Equal(got, frontdoorActions) {
		t.Fatalf("examples name %v,\nwant one per action %v", got, frontdoorActions)
	}
	desc := toolDescriptions()["graphlume"]
	for _, e := range frontdoorExamples {
		if !strings.Contains(desc, e.String()) {
			t.Errorf("the description does not show the %s example %q", e.Action, e.String())
		}
	}
}

// TestFrontdoorExamplesAreValidCalls runs every example through the real
// front door, schema validation and dispatch included: none may be refused
// as a wrong or missing argument or an unknown action. An example may still
// find nothing in the fixture, or need a feature the fixture lacks; a path
// the fixture's index does not hold is such a miss, refused with its own
// message.
func TestFrontdoorExamplesAreValidCalls(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	for _, e := range frontdoorExamples {
		text := resultText(callTool(t, fs.sess, "graphlume", e.arguments()))
		refused := strings.Contains(text, "error_code: invalid_argument") && !strings.Contains(text, "is not a file in the index")
		if refused || strings.Contains(text, "Unknown action") {
			t.Errorf("example %q is refused:\n%s", e.String(), text)
		}
	}
}

// TestFrontdoorDescriptionCarriesSearchWords: a client that defers tools
// behind a search finds the front door by the words an agent asks with.
func TestFrontdoorDescriptionCarriesSearchWords(t *testing.T) {
	parallelTest(t)
	desc := strings.ToLower(toolDescriptions()["graphlume"])
	for _, w := range []string{"callers", "callees", "impact", "tests", "definition", "blast radius", "who calls", "what breaks"} {
		if !strings.Contains(desc, w) {
			t.Errorf("the front door's description lacks %q", w)
		}
	}
}
