package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// indexMany commits one run holding every file in bodies, each with one method
// named after its index ("settle0", "settle1", ...) spanning the whole file.
func (f *dedupFixture) indexMany(t *testing.T, bodies []string) {
	t.Helper()
	ctx := context.Background()
	run, err := f.reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range bodies {
		path := fmt.Sprintf("svc/Ledger%d.java", i)
		file := model.File{Path: path, Language: "java", ContentHash: fmt.Sprintf("h%d-%d", i, len(body)), ParseStatus: "ok"}
		fileID, err := w.AddFile(ctx, &file)
		if err != nil {
			t.Fatal(err)
		}
		n := strings.Count(body, "\n")
		sym := model.Symbol{
			FileID: fileID, Kind: model.KindMethod, Name: fmt.Sprintf("settle%d", i),
			FQN: fmt.Sprintf("svc.Ledger%d#settle%d", i, i), Exported: true,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: n}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		if _, err := w.AddSymbol(ctx, &sym); err != nil {
			t.Fatal(err)
		}
		if err := w.IndexFileText(ctx, fileID, path, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
}

// noteLine returns the rendered line carrying the changed-since-sent note.
func noteLine(text string) string {
	for _, ln := range strings.Split(text, "\n") {
		if strings.Contains(ln, changedMark) {
			return ln
		}
	}
	return ""
}

func TestChangedSinceSentNote(t *testing.T) {
	parallelTest(t)
	f := newDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	sess := f.connect(t)
	callTool(t, sess, "definition", map[string]any{"name": dedupSymbol})

	f.index(t, dedupPath, ledgerBody("rewritten", 14), 1, 14, dedupSymbol)
	got := resultText(callTool(t, sess, "callers", map[string]any{"name": dedupSymbol}))
	line := noteLine(got)
	if line == "" {
		t.Fatalf("lines sent earlier changed in the index and the answer did not say so:\n%s", got)
	}
	if !strings.Contains(line, dedupPath+":1-14") {
		t.Errorf("the note does not name the changed range:\n%s", line)
	}
}

func TestNoNoteWhenUnchanged(t *testing.T) {
	parallelTest(t)
	f := newDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	sess := f.connect(t)
	callTool(t, sess, "definition", map[string]any{"name": dedupSymbol})

	// The revision moves, the file does not.
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	got := resultText(callTool(t, sess, "definition", map[string]any{"name": dedupSymbol}))
	if strings.Contains(got, changedMark) {
		t.Errorf("an unchanged range was reported as changed:\n%s", got)
	}
	if !strings.Contains(got, pointerMark) {
		t.Errorf("an unchanged range across a new revision was no longer deduplicated:\n%s", got)
	}
}

func TestChangedNoteOncePerChange(t *testing.T) {
	parallelTest(t)
	f := newDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	sess := f.connect(t)
	callTool(t, sess, "definition", map[string]any{"name": dedupSymbol})

	f.index(t, dedupPath, ledgerBody("rewritten", 14), 1, 14, dedupSymbol)
	if got := resultText(callTool(t, sess, "callers", map[string]any{"name": dedupSymbol})); !strings.Contains(got, changedMark) {
		t.Fatalf("the first call after the change carried no note:\n%s", got)
	}
	// Same change, another revision: already reported.
	f.index(t, dedupPath, ledgerBody("rewritten", 14), 1, 14, dedupSymbol)
	if got := resultText(callTool(t, sess, "callers", map[string]any{"name": dedupSymbol})); strings.Contains(got, changedMark) {
		t.Errorf("the same change was reported twice:\n%s", got)
	}

	// Served again, then changed again: that is a new change, reported once.
	callTool(t, sess, "definition", map[string]any{"name": dedupSymbol})
	f.index(t, dedupPath, ledgerBody("third-version", 14), 1, 14, dedupSymbol)
	if got := resultText(callTool(t, sess, "callers", map[string]any{"name": dedupSymbol})); !strings.Contains(got, changedMark) {
		t.Errorf("a second, new change was not reported:\n%s", got)
	}
}

func TestChangedNoteBounded(t *testing.T) {
	parallelTest(t)
	f := newDedupFixture(t)
	const files = 8
	bodies := make([]string, files)
	for i := range bodies {
		bodies[i] = ledgerBody("original", 14)
	}
	f.indexMany(t, bodies)
	sess := f.connect(t)
	for i := 0; i < files; i++ {
		callTool(t, sess, "definition", map[string]any{"name": fmt.Sprintf("settle%d", i)})
	}

	for i := range bodies {
		bodies[i] = ledgerBody("rewritten", 14)
	}
	f.indexMany(t, bodies)
	got := resultText(callTool(t, sess, "callers", map[string]any{"name": "settle0"}))
	line := noteLine(got)
	if line == "" {
		t.Fatalf("no note for %d changed ranges:\n%s", files, got)
	}
	if n := strings.Count(line, ".java:"); n == 0 || n > maxChangedListed {
		t.Errorf("the note lists %d ranges, want 1..%d:\n%s", n, maxChangedListed, line)
	}
	if !strings.Contains(line, fmt.Sprintf("%d more", files-maxChangedListed)) {
		t.Errorf("the note does not count the ranges it left out:\n%s", line)
	}
	if limit := f.srv.limits.MaxTotalBytes; limit > 0 && len(got) > limit {
		t.Errorf("the answer is %d bytes, over the %d-byte cap", len(got), limit)
	}
}

func TestChangedNoteIsPerSession(t *testing.T) {
	parallelTest(t)
	f := newDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	sent := f.connect(t)
	other := f.connect(t)
	callTool(t, sent, "definition", map[string]any{"name": dedupSymbol})
	callTool(t, other, "callers", map[string]any{"name": dedupSymbol})

	f.index(t, dedupPath, ledgerBody("rewritten", 14), 1, 14, dedupSymbol)
	if got := resultText(callTool(t, other, "callers", map[string]any{"name": dedupSymbol})); strings.Contains(got, changedMark) {
		t.Errorf("a session that was never sent the lines was told they changed:\n%s", got)
	}
	if got := resultText(callTool(t, sent, "callers", map[string]any{"name": dedupSymbol})); !strings.Contains(got, changedMark) {
		t.Errorf("the session that was sent the lines was not told they changed:\n%s", got)
	}
}
