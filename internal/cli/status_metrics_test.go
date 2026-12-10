package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/observe"
)

func TestStatusMetrics(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	for _, a := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, a...); err != nil {
			t.Fatalf("%v: %v\n%s", a, err, out)
		}
	}
	out, err := run(t, root, "status", "--metrics")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "No metrics recorded yet") {
		t.Errorf("before any call: %q", out)
	}

	m := observe.NewServeMetrics()
	m.SnapshotInto(filepath.Join(root, ".graphlume"))
	m.Call("app", "search", "", 30*time.Millisecond, false)
	m.Call("app", "search", "", 30*time.Millisecond, true)
	m.WatchUpdate("app", 150*time.Millisecond)
	if err := m.FlushSnapshot(); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, root, "status", "--metrics")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`graphlume_calls_total{repo="app",tool="search",token=""} 2`,
		`graphlume_call_errors_total{repo="app",tool="search",token=""} 1`,
		`graphlume_watch_updates_total{repo="app"} 1`,
		`graphlume_watch_lag_seconds{repo="app"} 0.15`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}
