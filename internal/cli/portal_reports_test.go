package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/restapi"
)

// The portal's own reports are the commands' answers: the same JSON, or the
// command's own reason when it could not answer.
func TestPortalReportsAnswerFromTheCommands(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":     "module example.com/shop\n\ngo 1.22\n",
		"lib/lib.go": "package lib\n\n// Total adds.\nfunc Total(a, b int) int { return a + b }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"},
		{"note", "add", "lib/lib.go::Total", "--type", "gotcha", "overflows above 2^63"},
		{"note", "add", "lib/lib.go", "kept in one file"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	reports := newPortalReports(root)
	ask := func(name string, q url.Values, into any) error {
		t.Helper()
		rep, err := reports.report(context.Background(), name, q)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(rep)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, raw)
		}
		return nil
	}

	var langs struct {
		Typed []string `json:"typed"`
	}
	if err := ask("languages", nil, &langs); err != nil || !strings.Contains(strings.Join(langs.Typed, " "), "go") {
		t.Errorf("languages = %+v, %v", langs, err)
	}

	// Toolchain probes that hold every slot of theirs hold up nothing else.
	for range reportSlots {
		reports.probe.slots <- struct{}{}
	}

	var notes struct {
		Notes []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
			Path string `json:"path"`
			Name string `json:"name"`
		} `json:"notes"`
		More  bool     `json:"more"`
		Kinds []string `json:"kinds"`
	}
	if err := ask("notes", nil, &notes); err != nil || len(notes.Notes) != 2 || len(notes.Kinds) == 0 {
		t.Fatalf("notes = %+v, %v; want both notes", notes, err)
	}
	if err := ask("notes", url.Values{"type": {"gotcha"}}, &notes); err != nil || len(notes.Notes) != 1 {
		t.Fatalf("gotchas = %+v, %v; want one", notes, err)
	}
	if n := notes.Notes[0]; n.Path != "lib/lib.go" || n.Name != "Total" {
		t.Errorf("the note is about %q %q, want lib/lib.go Total", n.Path, n.Name)
	}
	// A value that looks like a flag is a word to search for, not a flag.
	if err := ask("notes", url.Values{"q": {"--help"}}, &notes); err != nil || len(notes.Notes) != 0 {
		t.Errorf("a search for --help = %+v, %v; want no note", notes, err)
	}

	for base, want := range map[string]string{"": "name the revision", "--sarif=x": "is not a revision", "nosuch": "is not a revision"} {
		var out map[string]any
		if err := ask("compat", url.Values{"base": {base}}, &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("compat --base %q: %v; want an error with %q", base, err, want)
		}
	}
	if _, err := reports.report(context.Background(), "index", nil); !errors.Is(err, restapi.ErrNoReport) {
		t.Errorf("a report that is no report: %v", err)
	}
}
