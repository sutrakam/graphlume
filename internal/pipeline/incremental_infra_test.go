package pipeline

import (
	"context"
	"slices"
	"testing"
)

func TestIncrementalUpdateReplacesAFilesDeploymentUnits(t *testing.T) {
	h := newHarness(t, map[string]string{
		"docker-compose.yml": "services:\n  api:\n    image: shop/api:1\n",
		"main.go":            "package main\n\nfunc main() {}\n",
	})
	units := func() []string {
		rows, err := h.db.QueryContext(context.Background(),
			`SELECT name FROM infra_units WHERE index_run_id = ? ORDER BY name`, h.runID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			out = append(out, n)
		}
		return out
	}
	if got := units(); !slices.Contains(got, "api") {
		t.Fatalf("setup: infra units %v; want the api service", got)
	}

	h.write("docker-compose.yml", "services:\n  worker:\n    image: shop/worker:1\n")
	if stats := h.sync(); stats.Modified != 1 {
		t.Errorf("Modified = %d, want 1 (%+v)", stats.Modified, stats)
	}
	got := units()
	if !slices.Contains(got, "worker") || slices.Contains(got, "api") {
		t.Errorf("after the edit, infra units = %v; want worker and not api", got)
	}
}
