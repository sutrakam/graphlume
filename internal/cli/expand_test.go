package cli

import (
	"encoding/json"
	"strings"
	"testing"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
)

// The query fixture's svc/repo.go holds Repo and Save and not the word
// "refund"; svc/unrelated.go holds Render and nothing else of these.

func TestSearchExpandFlag(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	raw, err := run(t, root, "--json", "search", "refund", "--expand", "Save,Repo,Render,OR")
	if err != nil {
		t.Fatalf("search --expand: %v\n%s", err, raw)
	}
	var got struct {
		Expand  []string `json:"expand"`
		Matches []struct {
			Path          string   `json:"path"`
			Why           string   `json:"why"`
			DiscoveryMode string   `json:"discovery_mode"`
			ExpandTerms   []string `json:"expand_terms"`
		} `json:"matches"`
		Notes []string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("search --expand --json is not JSON: %v\n%s", err, raw)
	}
	if strings.Join(got.Expand, ",") != "Render,Repo,Save" {
		t.Errorf("searched expand terms %q, want Render, Repo and Save", got.Expand)
	}
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], "1 search operators") {
		t.Errorf("notes %q do not say the operator was dropped", got.Notes)
	}
	paths := map[string]int{}
	for i, m := range got.Matches {
		paths[m.Path] = i
		if m.Path == "svc/repo.go" && (m.DiscoveryMode != devctx.DiscoveryModeAgentExpansion ||
			strings.Join(m.ExpandTerms, ",") != "Repo,Save") {
			t.Errorf("the expansion-only file is %+v, want discovery_mode agent_expansion and terms Repo and Save", m)
		}
	}
	if i, ok := paths["svc/payment.go"]; !ok || i != 0 {
		t.Errorf("the query's own match is not first: %+v", got.Matches)
	}
	if _, ok := paths["svc/repo.go"]; !ok {
		t.Errorf("the file two expand terms match is missing: %+v", got.Matches)
	}
	if _, ok := paths["svc/unrelated.go"]; ok {
		t.Errorf("a file one expand term matches was listed: %+v", got.Matches)
	}

	text, err := run(t, root, "search", "refund", "--expand", "Save,Repo")
	if err != nil {
		t.Fatalf("search --expand: %v\n%s", err, text)
	}
	if !strings.Contains(text, "[discovery_mode=agent_expansion]") || !strings.Contains(text, "or its expand terms") {
		t.Errorf("the human output does not tag the expansion lead:\n%s", text)
	}
}

func TestContextAndPromptExpandFlags(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	const task = "where do we charge the customer"

	raw, err := run(t, root, "--json", "context", task, "--expand", "Save,Repo")
	if err != nil {
		t.Fatalf("context --expand: %v\n%s", err, raw)
	}
	var pack devctx.Pack
	if err := json.Unmarshal([]byte(raw), &pack); err != nil {
		t.Fatalf("context --json is not JSON: %v\n%s", err, raw)
	}
	leads := 0
	for _, it := range pack.Items {
		if it.DiscoveryMode == devctx.DiscoveryModeAgentExpansion {
			leads++
			if it.Confidence != "" {
				t.Errorf("expansion lead %s carries confidence %q", it.Name, it.Confidence)
			}
		}
	}
	if leads == 0 {
		t.Errorf("context --expand found no expansion lead: %+v", pack.Items)
	}

	raw, err = run(t, root, "--json", "prompt", "--ground", "--mode", "always", "--timeout-ms", "5000",
		"--expand", "Save,Repo", task)
	if err != nil {
		t.Fatalf("prompt --expand: %v\n%s", err, raw)
	}
	var spec devctx.PromptSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatalf("prompt --json is not JSON: %v\n%s", err, raw)
	}
	grounded := false
	for _, s := range spec.Symbols {
		if s.DiscoveryMode == devctx.DiscoveryModeAgentExpansion && s.Confidence == "" {
			grounded = true
		}
	}
	if !grounded {
		t.Errorf("prompt --expand grounded no expansion lead: %+v (%s)", spec.Symbols, spec.Reason)
	}
}
