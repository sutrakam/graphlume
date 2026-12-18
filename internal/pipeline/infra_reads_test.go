package pipeline

import (
	"context"
	"slices"
	"testing"
)

// TestManifestKeyReferencesAreConfigUsages: a Terraform `var.x` and a Helm
// `.Values.a.b` are stored as configuration reads, attributed to the block or
// the environment variable they sit in, on the full path and after an
// incremental edit alike. Measured on terraform-aws-vpc before this: 443
// variables declared, 0 rows in config_usages.
func TestManifestKeyReferencesAreConfigUsages(t *testing.T) {
	const tf = "variable \"enable_nat\" {}\n\n" +
		"resource \"aws_nat_gateway\" \"this\" {\n  count = var.enable_nat ? 1 : 0\n}\n"
	h := newHarness(t, map[string]string{
		"main.tf":           tf,
		"chart/values.yaml": "frontend:\n  branding: false\n",
		"chart/Chart.yaml":  "name: shop\n",
		"chart/templates/frontend.yaml": "kind: Deployment\nspec:\n  env:\n" +
			"  - name: CYMBAL_BRANDING\n    value: {{ .Values.frontend.branding | quote }}\n",
		"main.go": "package main\n\nfunc main() {}\n",
	})
	usages := func() []string {
		rows, err := h.db.QueryContext(context.Background(), `
			SELECT f.path || ':' || u.start_line || ' ' || u.mechanism || ' ' || u.key_name ||
			       ' by ' || COALESCE(s.name, '-')
			  FROM config_usages u
			  JOIN files f ON f.id = u.file_id
			  LEFT JOIN symbols s ON s.id = u.src_symbol_id
			 WHERE u.index_run_id = ? ORDER BY 1`, h.runID)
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
	want := []string{
		"chart/templates/frontend.yaml:5 helm-values frontend.branding by CYMBAL_BRANDING",
		"main.tf:4 terraform-var enable_nat by aws_nat_gateway.this",
	}
	if got := usages(); !slices.Equal(got, want) {
		t.Fatalf("config usages after a full index:\n got %q\nwant %q", got, want)
	}

	// The template's environment variable is a declared key, at its own line.
	var line int
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT s.start_line FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = 'configuration' AND s.name = 'CYMBAL_BRANDING'
		   AND f.path = 'chart/templates/frontend.yaml'`, h.runID).Scan(&line); err != nil || line != 4 {
		t.Errorf("CYMBAL_BRANDING declared at line %d (%v), want 4", line, err)
	}

	h.write("main.tf", "variable \"enable_nat\" {}\nvariable \"azs\" {}\n\n"+
		"resource \"aws_eip\" \"nat\" {\n  count = var.enable_nat ? length(var.azs) : 0\n}\n")
	if stats := h.sync(); stats.Modified != 1 {
		t.Errorf("Modified = %d, want 1 (%+v)", stats.Modified, stats)
	}
	want = []string{
		"chart/templates/frontend.yaml:5 helm-values frontend.branding by CYMBAL_BRANDING",
		"main.tf:5 terraform-var azs by aws_eip.nat",
		"main.tf:5 terraform-var enable_nat by aws_eip.nat",
	}
	if got := usages(); !slices.Equal(got, want) {
		t.Fatalf("config usages after an incremental edit:\n got %q\nwant %q", got, want)
	}
}
