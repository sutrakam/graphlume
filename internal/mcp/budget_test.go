package mcp

import (
	"context"
	"fmt"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// confTagRe: a row shows its confidence tag only when the rows differ in it.
var confTagRe = regexp.MustCompile(`  \[confidence=\w+(?: source=\w+)?\]`)

var tokenLineRe = regexp.MustCompile(`~(\d+) tokens \(estimate\)$`)

// rowLines is one line per row of an answer, in the order given.
//
// A callers or references answer names a file once for its rows, lists a
// caller's several lines on one row and marks the reason most rows share
// "(*)" (writeSiteRows). Those are undone here, so a row reads the same in a
// full answer and in one a budget cut, whichever of them grouped it: one line
// per site, with its path, its own line and its reason spelled out.
func rowLines(text string) []string {
	var rows []string
	why, file := "", ""
	for _, ln := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(ln, commonWhyMark+" = "):
			why = strings.TrimPrefix(ln, commonWhyMark+" = ")
			continue
		case strings.HasPrefix(ln, "=== "):
			file = ""
			continue
		case strings.HasPrefix(ln, "  - ") && file != "":
			ln = strings.Replace(strings.TrimPrefix(ln, "  "), "  :", "  "+file+":", 1)
		case strings.HasPrefix(ln, "- "):
			file = ""
		case ln != "" && !strings.HasPrefix(ln, " ") && strings.HasSuffix(ln, ":") && !strings.Contains(ln, " "):
			file = strings.TrimSuffix(ln, ":")
			continue
		default:
			continue
		}
		if why != "" && strings.HasSuffix(ln, "  "+commonWhyMark) {
			ln = strings.TrimSuffix(ln, commonWhyMark) + "(" + why + ")"
		}
		if m := siteListRE.FindStringSubmatchIndex(ln); m != nil {
			for _, line := range strings.Split(ln[m[2]:m[3]], ",") {
				rows = append(rows, ln[:m[2]]+line+ln[m[3]:])
			}
			continue
		}
		rows = append(rows, ln)
	}
	return rows
}

// siteListRE finds the line list of a row that stands for several sites.
var siteListRE = regexp.MustCompile(`:(\d+(?:,\d+)+)(?:  |$)`)

func TestAnswerReportsTokenEstimate(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	for _, args := range []map[string]any{
		{"action": "search", "query": "entry"},
		{"action": "callers", "name": "middle"},
		{"action": "symbol", "name": "leaf"},
	} {
		text := resultText(callTool(t, fs.sess, "graphlume", args))
		// The estimate is a metadata line, before the first section that
		// follows SYSTEM METADATA.
		meta := text
		if i := strings.Index(text, "\n=== "); i >= 0 {
			meta = text[:i]
		}
		var m []string
		for _, ln := range strings.Split(meta, "\n") {
			if m = tokenLineRe.FindStringSubmatch(ln); m != nil {
				break
			}
		}
		if m == nil {
			t.Fatalf("%v: the metadata carries no token estimate:\n%s", args["action"], text)
		}
		n, _ := strconv.Atoi(m[1])
		if want := (len(text) + 3) / 4; n < want-1 || n > want+1 {
			t.Errorf("%v: estimate %d is not about len/4 = %d", args["action"], n, want)
		}
	}
}

func TestBudgetCutsByRankNotMidItem(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedLongFan, withProfile(config.MCPCompact))
	base := map[string]any{"action": "callers", "name": "target", "limit": 40}
	full := resultText(callTool(t, fs.sess, "graphlume", base))
	all := rowLines(full)
	if len(all) < 2 {
		t.Fatalf("fixture answered %d rows; need 2 or more\n%s", len(all), full)
	}
	// A budget that holds the header and one row, not two.
	budgeted := map[string]any{"action": "callers", "name": "target", "limit": 40}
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
		if confTagRe.ReplaceAllString(r, "") != confTagRe.ReplaceAllString(all[i], "") {
			t.Errorf("row %d is not the ranking's row %d:\n got %q\nwant %q", i, i, r, all[i])
		}
	}
	if !strings.Contains(got, "INCOMPLETE") {
		t.Errorf("a cut answer does not say INCOMPLETE:\n%s", got)
	}
	if want := strconv.Itoa(len(all)-len(rows)) + " of " + strconv.Itoa(len(all)) + " rows were cut"; !strings.Contains(got, want) {
		t.Errorf("the count cut is not stated (%q):\n%s", want, got)
	}
	if !regexp.MustCompile(`(?m)^~\d+ tokens \(estimate\)$`).MatchString(got) {
		t.Errorf("a cut answer lost its token estimate:\n%s", got)
	}
}

func TestBudgetNeverDropsHeader(t *testing.T) {
	parallelTest(t)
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

func nextCursorOf(text string) string {
	for _, ln := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(ln, "next_cursor: "); ok {
			return strings.Fields(rest)[0]
		}
	}
	return ""
}

// A paged answer cut by budget continues after the last row kept, so the cut
// rows can still be fetched, and the paging sentence names what was returned.
func TestBudgetCutRealignsPageCursor(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedLongFan, withProfile(config.MCPCompact))
	call := func(args map[string]any) string {
		args["action"], args["name"] = "callers", "target"
		return resultText(callTool(t, fs.sess, "graphlume", args))
	}
	base := map[string]any{"limit": 20}
	full := call(base)
	all := rowLines(full)
	if len(all) < 3 {
		t.Fatalf("fixture answered %d rows; need 3 or more\n%s", len(all), full)
	}
	var got string
	var rows []string
	var used int
	for tokens := 1; tokens <= len(full)/4; tokens++ {
		used = tokens
		args := map[string]any{"limit": 20, "budget": tokens}
		got = call(args)
		if rows = rowLines(got); len(rows) > 0 && len(rows) < len(all) {
			break
		}
	}
	if len(rows) == 0 || len(rows) >= len(all) {
		t.Fatalf("no budget produced a partial answer\n%s", got)
	}
	if want := "showing rows 1-" + strconv.Itoa(len(rows)); !strings.Contains(got, want) {
		t.Errorf("paging sentence does not describe the kept rows (%q):\n%s", want, got)
	}
	cur := nextCursorOf(got)
	if cur == "" {
		t.Fatalf("a cut paged answer has no cursor to fetch the cut rows:\n%s", got)
	}
	next := call(map[string]any{"limit": 20, "budget": used, "cursor": cur})
	nrows := rowLines(next)
	if len(nrows) == 0 || confTagRe.ReplaceAllString(nrows[0], "") != confTagRe.ReplaceAllString(all[len(rows)], "") {
		t.Errorf("cursor does not continue after the last kept row (want %q):\n%s", all[len(rows)], next)
	}
}

func TestBudgetCutsContext(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	args := map[string]any{"action": "context", "name": "middle"}
	full := resultText(callTool(t, fs.sess, "graphlume", args))
	all := rowLines(full)
	if len(all) < 2 {
		t.Fatalf("fixture answered %d rows; need 2 or more\n%s", len(all), full)
	}
	var got string
	var rows []string
	for tokens := 1; tokens <= len(full)/4; tokens++ {
		args["budget"] = tokens
		got = resultText(callTool(t, fs.sess, "graphlume", args))
		if rows = rowLines(got); len(rows) < len(all) {
			break
		}
	}
	if len(rows) >= len(all) || !strings.Contains(got, "INCOMPLETE") || !strings.Contains(got, "index_revision:") {
		t.Errorf("context did not honour budget (%d of %d rows):\n%s", len(rows), len(all), got)
	}
}

// seedFan is one target called by six symbols: rows enough to cut one at a time.
func seedFan(ctx context.Context, reg *registry.Registry, runID int64) {
	seedFanNames(ctx, reg, runID, []string{"callerA", "callerB", "callerC", "callerD", "callerE", "callerF"})
}

// seedLongFan is one target called by forty long-named symbols in one file.
// A callers answer names the file once and marks the shared reason, so a row
// is short; the rows together must still outweigh what saying "cut" costs
// (the note, the lead, the paging line), or no budget leaves a partial answer.
func seedLongFan(ctx context.Context, reg *registry.Registry, runID int64) {
	names := make([]string, 40)
	for i := range names {
		names[i] = fmt.Sprintf("reconcileSettlementBatchForMerchant%02d", i)
	}
	seedFanNames(ctx, reg, runID, names)
}

func seedWideFan(ctx context.Context, reg *registry.Registry, runID int64) {
	seedFanNames(ctx, reg, runID, []string{
		"callerA", "callerB", "callerC", "callerD", "callerE", "callerF",
		"callerG", "callerH", "callerI", "callerJ", "callerK", "callerL",
	})
}

func seedFanNames(ctx context.Context, reg *registry.Registry, runID int64, names []string) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/fan.go", Language: "go", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 4000}
	fid, _ := w.AddFile(ctx, &f)
	sym := func(name string, line int) int64 {
		sy := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: "svc." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &sy)
		return id
	}
	target := sym("target", 1)
	var callers []int64
	for i, n := range names {
		callers = append(callers, sym(n, 10+10*i))
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	var edges []model.Edge
	for i, c := range callers {
		edges = append(edges, model.Edge{SrcID: c, DstID: target, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: f.Path, Range: model.Range{Start: model.Position{Line: 11 + 10*i}},
				Source: model.SourceSourceCode, Detail: "same package"}})
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, edges)
}
