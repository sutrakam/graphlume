package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeReportLog(t *testing.T) string {
	t.Helper()
	now := time.Now().UTC()
	recent := now.Add(-48 * time.Hour).Format(time.RFC3339)
	old := now.Add(-90 * 24 * time.Hour).Format(time.RFC3339)
	lines := []string{
		`{"time":"` + recent + `","token_name":"alice","repo":"api","tool":"search","outcome":"ok"}`,
		`{"time":"` + recent + `","token_name":"alice","repo":"api","tool":"search","outcome":"tool_error"}`,
		`{"time":"` + recent + `","token_name":"alice","repo":"web","tool":"context","outcome":"ok"}`,
		`{"time":"` + recent + `","token_name":"bob","repo":"api","tool":"search","outcome":"protocol_error"}`,
		`{"time":"` + recent + `","tool":"search","outcome":"ok"}`,
		`{"time":"` + old + `","token_name":"alice","repo":"api","tool":"search","outcome":"ok"}`,
		`not json`,
	}
	p := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestAuditReportCounts: per token, repo and tool, calls and errors are
// counted inside the --since window only, and a call with no token is named.
func TestAuditReportCounts(t *testing.T) {
	p := writeReportLog(t)
	out, err := runRoot(t, "audit", "report", "--since", "30d", "--format", "json", p)
	if err != nil {
		t.Fatalf("audit report: %v\n%s", err, out)
	}
	var rows []auditReportRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("not json: %v\n%s", err, out)
	}
	got := map[string][2]int64{}
	for _, r := range rows {
		got[r.Token+"|"+r.Repo+"|"+r.Tool] = [2]int64{r.Calls, r.Errors}
	}
	want := map[string][2]int64{
		"alice|api|search":            {2, 1},
		"alice|web|context":           {1, 0},
		"bob|api|search":              {1, 1},
		"(no token)|(unknown)|search": {1, 0},
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

// TestAuditReportCSV: the CSV has a header and one line per row.
func TestAuditReportCSV(t *testing.T) {
	p := writeReportLog(t)
	out, err := runRoot(t, "audit", "report", "--since", "30d", "--format", "csv", p)
	if err != nil {
		t.Fatalf("audit report: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if lines[0] != "token,repo,tool,calls,errors" {
		t.Errorf("header = %q", lines[0])
	}
	if len(lines) != 5 {
		t.Errorf("want header + 4 rows, got %d:\n%s", len(lines), out)
	}
	if !strings.Contains(out, "alice,api,search,2,1") {
		t.Errorf("missing alice row:\n%s", out)
	}
	if _, err := runRoot(t, "audit", "report", "--format", "xml", p); err == nil {
		t.Error("an unknown format must be refused")
	}
}

// TestAuditReportSkipsOversizedLine: a line over the bound, with or without a
// trailing newline, is skipped and the lines around it are still counted.
func TestAuditReportSkipsOversizedLine(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	ok := `{"time":"` + now + `","token_name":"alice","repo":"api","tool":"search","outcome":"ok"}`
	huge := `{"time":"` + now + `","tool":"` + strings.Repeat("x", maxAuditReportLineBytes+10) + `"}`
	in := ok + "\n" + huge + "\n" + ok + "\n" + huge // last one has no newline
	rows, err := buildAuditReport(strings.NewReader(in), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Calls != 2 {
		t.Fatalf("rows = %+v, want one row with 2 calls", rows)
	}
}

// CLI end-to-end M2: audit report FILE --json printed CSV.
func TestAuditReportHonoursJSON(t *testing.T) {
	p := writeReportLog(t)
	out, err := runRoot(t, "audit", "report", "--json", p)
	if err != nil {
		t.Fatalf("audit report --json: %v\n%s", err, out)
	}
	var rows []auditReportRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) == 0 {
		t.Fatalf("--json did not print JSON: %v\n%s", err, out)
	}
	if out, err := runRoot(t, "audit", "report", "--json", "--format", "csv", p); err == nil {
		t.Errorf("--json --format csv was accepted:\n%s", out)
	}
}
