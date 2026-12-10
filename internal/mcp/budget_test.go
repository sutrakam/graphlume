package mcp

import (
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var tokenLineRe = regexp.MustCompile(`~(\d+) tokens \(estimate\)$`)

func rowLines(text string) []string {
	var rows []string
	for _, ln := range strings.Split(text, "\n") {
		if strings.HasPrefix(ln, "- ") {
			rows = append(rows, ln)
		}
	}
	return rows
}

func TestAnswerReportsTokenEstimate(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	for _, args := range []map[string]any{
		{"action": "search", "query": "entry"},
		{"action": "callers", "name": "middle"},
		{"action": "symbol", "name": "leaf"},
	} {
		text := resultText(callTool(t, fs.sess, "graphlume", args))
		last := strings.TrimRight(text, "\n")
		last = last[strings.LastIndex(last, "\n")+1:]
		m := tokenLineRe.FindStringSubmatch(last)
		if m == nil {
			t.Fatalf("%v: answer does not end with the token estimate; last line %q", args["action"], last)
		}
		n, _ := strconv.Atoi(m[1])
		if want := (len(text) + 3) / 4; n < want-1 || n > want+1 {
			t.Errorf("%v: estimate %d is not about len/4 = %d", args["action"], n, want)
		}
	}
}

func TestBudgetCutsByRankNotMidItem(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	base := map[string]any{"action": "impact", "name": "leaf"}
	full := resultText(callTool(t, fs.sess, "graphlume", base))
	all := rowLines(full)
	if len(all) < 2 {
		t.Skipf("fixture answered %d rows; need 2 or more\n%s", len(all), full)
	}
	// A budget that holds the header and one row, not two.
	budgeted := map[string]any{"action": "impact", "name": "leaf"}
	var got string
	for tokens := 1; tokens <= len(full)/4; tokens++ {
		budgeted["budget"] = tokens
		got = resultText(callTool(t, fs.sess, "graphlume", budgeted))
		if n := len(rowLines(got)); n > 0 && n < len(all) {
			break
		}
	}
	rows := rowLines(got)
	if len(rows) == 0 || len(rows) >= len(all) {
		t.Fatalf("no budget produced a partial answer (%d of %d rows)\n%s", len(rows), len(all), got)
	}
	for i, r := range rows {
		if r != all[i] {
			t.Errorf("row %d is not the ranking's row %d:\n got %q\nwant %q", i, i, r, all[i])
		}
	}
	if !strings.Contains(got, "INCOMPLETE") {
		t.Errorf("a cut answer does not say INCOMPLETE:\n%s", got)
	}
	if want := strconv.Itoa(len(all)-len(rows)) + " of " + strconv.Itoa(len(all)) + " rows were cut"; !strings.Contains(got, want) {
		t.Errorf("the count cut is not stated (%q):\n%s", want, got)
	}
	if !tokenLineRe.MatchString(strings.TrimRight(got, "\n")[strings.LastIndex(strings.TrimRight(got, "\n"), "\n")+1:]) {
		t.Errorf("a cut answer lost its token estimate:\n%s", got)
	}
}

func TestBudgetNeverDropsHeader(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	for _, action := range []string{"search", "callers", "callees", "impact"} {
		args := map[string]any{"action": action, "name": "middle", "query": "middle", "budget": 1}
		text := resultText(callTool(t, fs.sess, "graphlume", args))
		if !strings.Contains(text, "=== SYSTEM METADATA ===") || !strings.Contains(text, "index_revision:") {
			t.Errorf("%s: budget=1 dropped the header:\n%s", action, text)
		}
		if n := len(rowLines(text)); n != 0 {
			t.Errorf("%s: budget=1 left %d rows", action, n)
		}
	}
}
