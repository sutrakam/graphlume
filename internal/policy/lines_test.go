package policy

import (
	"strings"
	"testing"
)

func TestLinesStateEveryConfiguredRuleInCatalogueOrder(t *testing.T) {
	syms := 200
	p := Policy{
		MaxBlastRadius: &MaxBlastRadius{Symbols: &syms},
		ForbidEdge: []ForbidEdge{
			{Name: "handlers stay off the store", From: "internal/api/**", To: "internal/store/**", Kinds: []string{"IMPORTS", "CALLS"}, MinConfidence: "high"},
		},
		MaxOutDegree: &MaxOutDegree{Scope: "internal/service", Limit: 40, Severity: SeverityWarning},
		Acyclic:      &AcyclicPackages{Scope: "internal/**"},
	}
	var got []string
	for _, l := range p.Lines() {
		got = append(got, l.Line)
	}
	want := []string{
		"max_blast_radius: a change may put at most 200 symbols at risk, counting dependants at medium or above (error)",
		"max_out_degree: a definition in internal/service may depend on at most 40 others, counting edges at medium or above (warning)",
		`forbid_edge "handlers stay off the store": no CALLS/IMPORTS dependency from internal/api/** to internal/store/**, counting edges at high or above (error)`,
		"acyclic_packages: no dependency cycle between packages in internal/**, counting edges at medium or above (error)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Lines() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len((Policy{}).Lines()) != 0 {
		t.Error("an empty policy states rules")
	}
}

func TestGoverningKeepsRepositoryRulesAndMatchingScopes(t *testing.T) {
	p := Policy{
		NoNewCycles:  &NoNewCycles{},
		MaxOutDegree: &MaxOutDegree{Scope: "internal/api", Limit: 10},
		ForbidEdge:   []ForbidEdge{{From: "web/**", To: "db/**"}},
		Acyclic:      &AcyclicPackages{Scope: "internal/**"},
	}
	rules := func(file string) string {
		var out []string
		for _, l := range p.Governing(file) {
			out = append(out, l.Rule)
		}
		return strings.Join(out, ",")
	}
	cases := map[string]string{
		"internal/api/handler.go":     "no_new_cycles,max_out_degree,acyclic_packages",
		"internal/apikeys/keys.go":    "no_new_cycles,acyclic_packages",
		"./db/store.go":               "no_new_cycles,forbid_edge",
		"web/cart/cart.go":            "no_new_cycles,forbid_edge",
		"cmd/tool/main.go":            "no_new_cycles",
		"internal/api/v2/handlers.go": "no_new_cycles,max_out_degree,acyclic_packages",
	}
	for file, want := range cases {
		if got := rules(file); got != want {
			t.Errorf("Governing(%q) = %s, want %s", file, got, want)
		}
	}
}
