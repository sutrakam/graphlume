package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

type pagedDoc struct {
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
	Page      struct {
		Offset     int `json:"offset"`
		Limit      int `json:"limit"`
		Returned   int `json:"returned"`
		NextOffset int `json:"next_offset"`
	} `json:"page"`
	Tables    []json.RawMessage `json:"tables"`
	Endpoints []json.RawMessage `json:"endpoints"`
	Keys      []json.RawMessage `json:"keys"`
}

func pagedJSON(t *testing.T, root string, args ...string) pagedDoc {
	t.Helper()
	out, err := run(t, root, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	var d pagedDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v is not JSON: %v\n%s", args, err, out)
	}
	return d
}

// C-4: `db --json` on the private corpus was 304 KB. A page says how many rows exist and
// where the next page starts, the way the MCP tables tool does.
func TestDBJSONIsPaged(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t) // transactions, transaction_events, audit_log

	first := pagedJSON(t, root, "db", "--json", "--limit", "2")
	if len(first.Tables) != 2 || first.Total != 3 || !first.Truncated || first.Page.NextOffset != 2 {
		t.Fatalf("page 1 = %d rows, total %d, truncated %v, next %d; want 2, 3, true, 2",
			len(first.Tables), first.Total, first.Truncated, first.Page.NextOffset)
	}
	rest := pagedJSON(t, root, "db", "--json", "--limit", "2", "--offset", "2")
	if len(rest.Tables) != 1 || rest.Truncated || rest.Page.NextOffset != 0 {
		t.Errorf("page 2 = %d rows, truncated %v, next %d; want 1, false, 0",
			len(rest.Tables), rest.Truncated, rest.Page.NextOffset)
	}
	all := pagedJSON(t, root, "db", "--json", "--limit", "0")
	if len(all.Tables) != 3 || all.Truncated {
		t.Errorf("--limit 0 = %d rows, truncated %v; want every row", len(all.Tables), all.Truncated)
	}
	if def := pagedJSON(t, root, "db", "--json"); def.Page.Limit != defaultListLimit {
		t.Errorf("default limit = %d, want %d", def.Page.Limit, defaultListLimit)
	}
}

func TestAPIJSONIsPagedAndAnEmptyPageIsAnArray(t *testing.T) {
	parallelTest(t)
	root := apidbFixture(t) // one endpoint
	d := pagedJSON(t, root, "api", "--json", "--offset", "5")
	if d.Endpoints == nil || len(d.Endpoints) != 0 || d.Total != 1 || d.Truncated {
		t.Errorf("offset past the end = %v rows, total %d, truncated %v; want [], 1, false",
			d.Endpoints, d.Total, d.Truncated)
	}
	if _, err := run(t, root, "api", "--json", "--limit", "-1"); err == nil {
		t.Error("--limit -1 was accepted")
	}
}

func TestConfigJSONIsPagedAndKeepsItsTotals(t *testing.T) {
	parallelTest(t)
	root := writeFixture(t, map[string]string{".env": "A_ONE=1\nB_TWO=2\nC_THREE=3\n"})
	out, err := run(t, root, "config", "--json", "--limit", "1")
	if err != nil {
		t.Fatalf("config --json: %v\n%s", err, out)
	}
	var d struct {
		pagedDoc
		Summary struct {
			Keys int `json:"keys"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(d.Keys) != 1 || d.Total != 3 || !d.Truncated || d.Summary.Keys != 3 {
		t.Errorf("config page = %d keys, total %d, truncated %v, summary %d; want 1, 3, true, 3",
			len(d.Keys), d.Total, d.Truncated, d.Summary.Keys)
	}
	text, err := run(t, root, "config", "--all", "--limit", "1")
	if err != nil || !strings.Contains(text, "--offset 1") {
		t.Errorf("--all --limit 1 does not name the next page (err %v):\n%s", err, text)
	}
}
