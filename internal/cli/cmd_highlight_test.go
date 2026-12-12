package cli

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

func chip(s string) string { return ansiBold + ansiBrightCyan + s + ansiReset }

// A command in a message becomes a chip that ends where the command does:
// prose after it is not swallowed, quotes around it are dropped.
func TestHighlightCommandsFindsTheCommandOnly(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct{ in, want string }{
		{"graphlume indexers list shows this again.", chip("graphlume indexers list") + " shows this again."},
		{"Raise it: 'graphlume indexers list' shows what", "Raise it: " + chip("graphlume indexers list") + " shows what"},
		{"run `graphlume index --full` now", "run " + chip("graphlume index --full") + " now"},
		{"see graphlume install --client <name>.", "see " + chip("graphlume install --client <name>") + "."},
		{"(graphlume enrich status)", "(" + chip("graphlume enrich status") + ")"},
		{"graphlume is ready", "graphlume is ready"},
		{"GraphLume's own bin directory", "GraphLume's own bin directory"},
		{"no command here", "no command here"},
	} {
		if got := highlightCommands(tc.in, ""); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
	// Already a chip: left alone.
	if in := "use " + chip("graphlume index"); highlightCommands(in, "") != in {
		t.Errorf("a chip was highlighted twice")
	}
	// Inside dim text the dim comes back after the chip.
	in := ansiDim + "(graphlume enrich status shows it)" + ansiReset
	if got := highlightCommands(in, ""); !strings.Contains(got, chip("graphlume enrich status")+ansiDim+" shows it)") {
		t.Errorf("the dim was not restored after the chip: %q", got)
	}
}

// JSON on a terminal is still data.
func TestLooksLikeJSON(t *testing.T) {
	parallelTest(t)
	if !looksLikeJSON([]byte("  {\"next\": \"graphlume index\"}")) || looksLikeJSON([]byte("Run graphlume index")) {
		t.Error("looksLikeJSON misjudged")
	}
}

// The resolved bar is green for the resolved share and yellow for the rest,
// 20 cells either way.
func TestShareBarColoursAndWidth(t *testing.T) {
	parallelTest(t)
	bar := renderShareBar(75, 100, 20, ansiGreen, ansiYellow)
	if !strings.HasPrefix(bar, ansiGreen+"███████████████") || !strings.Contains(bar, ansiYellow+"░") {
		t.Errorf("bar %q", bar)
	}
	if n := visibleWidth(bar); n != 20 {
		t.Errorf("bar is %d columns, want 20", n)
	}
}

// Off a terminal the new helpers keep the plain wording and add nothing.
func TestNoteAndBusyArePlainOffATerminal(t *testing.T) {
	parallelTest(t)
	var b bytes.Buffer
	noteLine(&b, "note: ", "x")
	b.WriteString(notePrefix(&b, "note: ") + warnPrefix(&b, "warning: ") + "\n")
	busy(&b, &Global{}, "working")()
	busyOn(&b, "working")()
	st := newBusySteps(&b, &Global{})
	st.step("one")
	st.stop()
	st.stop()
	if b.String() != "note: x\nnote: warning: \n" {
		t.Errorf("got %q", b.String())
	}
}

func TestMarkLinesSwapsPlainPrefixes(t *testing.T) {
	parallelTest(t)
	got := markLines("note: a\n  warning: b\nkeep note: c\n")
	want := ansiCyan + "ℹ" + ansiReset + " a\n  " + ansiYellow + "⚠" + ansiReset + " b\nkeep note: c\n"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// A warning logged at a terminal reads as a warning: mark, message, fields.
func TestHumanLogHandlerFormatsAWarning(t *testing.T) {
	parallelTest(t)
	var b bytes.Buffer
	log := slog.New(newHumanLogHandler(&b, slog.LevelWarn))
	log.Info("hidden")
	log.With("indexer", "scip-java").Warn("indexer subprocess failed", "exit_code", 1)
	want := ansiClear + ansiYellow + "⚠" + ansiReset + " Indexer subprocess failed " + dimText("(indexer=scip-java, exit_code=1)") + "\n"
	if b.String() != want {
		t.Errorf("got  %q\nwant %q", b.String(), want)
	}
}

// A language whose indexer ran and failed is reported as that failure, not
// as "install the indexer".
func TestFailedIndexerForFindsTheLanguagesRun(t *testing.T) {
	parallelTest(t)
	s := enrich.State{Steps: []enrich.Step{
		{Project: ".", Indexer: "scip-java", Status: "failed", Code: "compile_error"},
		{Project: "web", Indexer: "scip-typescript", Status: "done"},
	}}
	if f, ok := failedIndexerFor(s, "java"); !ok || f.Code != "compile_error" {
		t.Errorf("java: %+v %v", f, ok)
	}
	if _, ok := failedIndexerFor(s, "typescript"); ok {
		t.Error("a finished run was reported as failed")
	}
	if _, ok := failedIndexerFor(s, "css"); ok {
		t.Error("a language with no indexer matched")
	}
}
