package pipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

var goBuildTree = map[string]string{
	"go.mod": "module ex.com/tags\n\ngo 1.22\n",
	// The file the default build leaves out comes first by path.
	"trace/a_on.go":       "//go:build trace\n\npackage trace\n\ntype Span struct{ n int }\n\nfunc (s *Span) End() {}\n\nfunc Start() *Span { return &Span{} }\n",
	"trace/b_off.go":      "//go:build !trace\n\npackage trace\n\ntype Span struct{}\n\nfunc (s *Span) End() {}\n\nfunc Start() *Span { return &Span{} }\n",
	"trace/use.go":        "package trace\n\nfunc Here() { Start() }\n",
	"trace/use_traced.go": "//go:build trace\n\npackage trace\n\nfunc Traced() { Start() }\n",
	"app/app.go":          "package app\n\nimport \"ex.com/tags/trace\"\n\nfunc Run() { trace.Start() }\n\nfunc Hold(s *trace.Span) { s.End() }\n",
	// A platform decides, and nothing in the source says which.
	"conn/conn_linux.go":   "package conn\n\nfunc Dial() int { return 1 }\n",
	"conn/conn_windows.go": "package conn\n\nfunc Dial() int { return 2 }\n",
	"conn/use.go":          "package conn\n\nfunc Open() int { return Dial() }\n",
	// One definition only, built for a tag: nothing else answers to the name.
	"solo/solo.go": "//go:build trace\n\npackage solo\n\nfunc Only() {}\n",
	"solo/use.go":  "package solo\n\nfunc Use() { Only() }\n",
}

// TestGoCallsReachTheDefaultBuild: of two Go files that define one name under
// opposite build tags, a call reaches the one the default build holds.
func TestGoCallsReachTheDefaultBuild(t *testing.T) {
	got := langEdges(t, goBuildTree)
	for _, w := range []struct {
		src, dst string
		conf     model.Confidence
		says     string
	}{
		{"trace/use.go:Here", "trace/b_off.go:Start", model.ConfidenceHigh, "trace/a_on.go defines it too"},
		{"app/app.go:Run", "trace/b_off.go:Start", model.ConfidenceHigh, "trace/a_on.go defines it too"},
		{"app/app.go:Hold", "trace/b_off.go:Span.End", model.ConfidenceHigh, "trace/a_on.go defines it too"},
		// The caller is itself built with a tag.
		{"trace/use_traced.go:Traced", "trace/a_on.go:Start", model.ConfidenceMedium, "the build picks one"},
		{"conn/use.go:Open", "conn/conn_linux.go:Dial", model.ConfidenceMedium, "the build picks one"},
		{"solo/use.go:Use", "solo/solo.go:Only", model.ConfidenceHigh, ""},
	} {
		n := 0
		for _, e := range got {
			if e.Src != w.src || e.Kind != model.EdgeCalls {
				continue
			}
			n++
			if e.Dst != w.dst || e.Confidence != w.conf || !strings.Contains(e.Reason, w.says) {
				t.Errorf("%s calls %s at %s (%s), want %s at %s (%s)", w.src, e.Dst, e.Confidence, e.Reason, w.dst, w.conf, w.says)
			}
			if w.says == "" && strings.Contains(e.Reason, "build") {
				t.Errorf("%s: a definition with no twin is said to have one: %s", w.src, e.Reason)
			}
		}
		if n != 1 {
			t.Errorf("%s has %d calls bound, want 1", w.src, n)
		}
	}
}

// TestGoBuildTwinsAreNamed: the definition no call is recorded against is known
// to have a twin, and one that is alone in its package has none.
func TestGoBuildTwinsAreNamed(t *testing.T) {
	h := newHarness(t, goBuildTree)
	h.resolveAll()
	ctx := context.Background()
	for _, c := range []struct{ name, path, want string }{
		{"Dial", "conn/conn_windows.go", "conn/conn_linux.go:3"},
		{"Dial", "conn/conn_linux.go", "conn/conn_windows.go:3"},
		{"Start", "trace/a_on.go", "trace/b_off.go:9"},
		{"Only", "solo/solo.go", ""},
		{"Here", "trace/use.go", ""},
	} {
		defs, err := h.reg.FindSymbolsByName(ctx, h.runID, c.name, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, d := range defs {
			if d.FilePath != c.path {
				continue
			}
			found = true
			twins, err := h.reg.GoBuildTwins(ctx, h.runID, d.ID)
			if got := strings.Join(twins, " "); err != nil || got != c.want {
				t.Errorf("twins of %s in %s: %q, %v; want %q", c.name, c.path, got, err, c.want)
			}
		}
		if !found {
			t.Errorf("%s not found in %s", c.name, c.path)
		}
	}
}
