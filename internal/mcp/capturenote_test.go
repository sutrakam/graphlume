package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
)

func seedCapture(kept []string, all bool) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedChargeSites(ctx, reg, runID)
		if err := reg.SetRunCapture(ctx, runID, kept, all); err != nil {
			panic(err)
		}
	}
}

// TestTablesOnAnIndexWithoutIOLeadsIncomplete: index.capture left the io
// family out, so the tables answer is empty because nothing was extracted,
// and its first line says so instead of reading as "no code touches a table".
func TestTablesOnAnIndexWithoutIOLeadsIncomplete(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedCapture([]string{config.CaptureFields}, false))
	text, res := answer(t, sess, "tables", map[string]any{})
	if res.IsError {
		t.Fatalf("tables failed:\n%s", text)
	}
	if first := firstLine(text); !strings.HasPrefix(first, leadIncomplete) || !strings.Contains(first, "index.capture leaves out io") {
		t.Errorf("first line does not say io was left out: %q", first)
	}
	if !strings.Contains(text, "table reads and writes") {
		t.Errorf("answer does not say which rows were left out:\n%s", text)
	}
}

// A graph query is judged by the tables and kinds it names.
func TestCaptureReadsOfSQL(t *testing.T) {
	parallelTest(t)
	for q, want := range map[string]string{
		"SELECT count(*) FROM data_access":               "io",
		"SELECT * FROM symbols WHERE kind = 'field'":     "fields",
		"SELECT name FROM symbols WHERE kind='function'": "",
	} {
		if got := strings.Join(captureReadsOfSQL(q), ","); got != want {
			t.Errorf("captureReadsOfSQL(%q) = %q, want %q", q, got, want)
		}
	}
}

// TestCaptureNoteOnlyForLeftOutFamilies guards the default and an answer
// that reads a family the run kept.
func TestCaptureNoteOnlyForLeftOutFamilies(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		name string
		kept []string
		all  bool
	}{
		{"every family", nil, true},
		{"io kept", []string{config.CaptureIO}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess := newGraphTestServer(t, seedCapture(tc.kept, tc.all))
			if text, _ := answer(t, sess, "tables", map[string]any{}); strings.Contains(text, "index.capture") {
				t.Errorf("capture note on an index that kept io:\n%s", text)
			}
		})
	}
}
