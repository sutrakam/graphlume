//go:build cgo_parser

package parse

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestCGOBackendFactsCarryReferencesAndImports(t *testing.T) {
	b, err := CGOBackend()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		lang, src string
		imports   []string
		calls     map[string]int // name -> line
		notACall  string         // a receiver that must not be a call
	}{
		{"go", "package p\n\nimport \"fmt\"\n\nfunc helper() {}\n\nfunc Run(reader R) {\n\thelper()\n\tfmt.Println(reader.Peek())\n}\n",
			[]string{"fmt"}, map[string]int{"helper": 8, "Println": 9, "Peek": 9}, "reader"},
		{"java", "package p;\nimport java.util.List;\nclass A {\n  void b(R reader) {\n    reader.peek();\n    new Box();\n  }\n}\n",
			[]string{"java.util.List"}, map[string]int{"peek": 5, "Box": 6}, "reader"},
		{"python", "import os\nfrom .helpers import h\n\ndef run(reader):\n    h()\n    reader.peek()\n",
			[]string{"os", ".helpers"}, map[string]int{"h": 5, "peek": 6}, "reader"},
		{"typescript", "import { x } from './x';\nfunction run(reader: R) {\n  x();\n  reader.peek();\n  new Box();\n}\n",
			[]string{"./x"}, map[string]int{"x": 3, "peek": 4, "Box": 5}, "reader"},
	}
	for _, c := range cases {
		f, err := b.Facts(context.Background(), c.lang, []byte(c.src))
		if err != nil {
			t.Fatalf("%s: %v", c.lang, err)
		}
		got := map[string]bool{}
		for _, i := range f.Imports {
			got[i.Path] = true
		}
		for _, want := range c.imports {
			if !got[want] {
				t.Errorf("%s: imports %v lack %q", c.lang, f.Imports, want)
			}
		}
		calls := map[string]int{}
		for _, r := range f.References {
			calls[r.Name] = r.Range.Start.Line
		}
		for name, line := range c.calls {
			if calls[name] != line {
				t.Errorf("%s: call %s at line %d, want %d (all: %v)", c.lang, name, calls[name], line, calls)
			}
		}
		if _, ok := calls[c.notACall]; ok {
			t.Errorf("%s: the receiver %q is reported as a call", c.lang, c.notACall)
		}
	}
}

func TestCGOFallbackReadsADeeplyNestedGoFile(t *testing.T) {
	if raceEnabled {
		t.Skip("wall-clock sensitive")
	}
	d := 4 * maxQueryDepth
	src := "package p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(" + strings.Repeat("g(", d) + strings.Repeat(")", d) + ") }\n"
	res, err := NewRegistry().ForLanguage("go").Parse(context.Background(), "deep.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != model.ParseReasonBudgetExceeded {
		t.Skipf("the pure-Go runtime read this file (reason %q); nothing to fall back from", res.Reason)
	}
	if res.RecoveredByBackend == 0 || len(res.Imports) == 0 || res.Imports[0].Path != "fmt" {
		t.Errorf("recovered=%d imports=%v err=%v", res.RecoveredByBackend, res.Imports, res.Err)
	}
}

// A query over the C runtime's tree stops when the context's deadline passes:
// the parse's timeout does not cover the query, and a deep tree's query has no clock of its
// own.
func TestCGOQueriesStopAtTheDeadline(t *testing.T) {
	b, err := CGOBackend()
	if err != nil {
		t.Fatal(err)
	}
	cb := b.(*cgoBackend)
	src := []byte("package p\n\nimport \"fmt\"\n\nfunc A() { fmt.Println() }\n")
	tree, cl, release, err := cb.parseTree(context.Background(), "go", src, MaxSourceBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	root := tree.RootNode()

	past, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := runTags(past, cl.query, root, src, "definition."); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("runTags past its deadline: err = %v", err)
	}
	if _, err := runImports(past, cl.imports, root, src); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("runImports past its deadline: err = %v", err)
	}

	ahead, cancel2 := context.WithTimeout(context.Background(), time.Minute)
	defer cancel2()
	defs, err := runTags(ahead, cl.query, root, src, "definition.")
	if err != nil || len(defs) != 1 {
		t.Errorf("runTags within its deadline = %v, %v", defs, err)
	}
	imps, err := runImports(ahead, cl.imports, root, src)
	if err != nil || len(imps) != 1 {
		t.Errorf("runImports within its deadline = %v, %v", imps, err)
	}
}

// A parse that runs out of time says so, does not crash, and leaves its
// pooled parser fit for the next file.
func TestCGOParseStopsAtTheDeadlineAndTheParserIsReusable(t *testing.T) {
	b, err := CGOBackend()
	if err != nil {
		t.Fatal(err)
	}
	d := 200000
	deep := []byte("package p\n\nfunc F() { _ = " + strings.Repeat("g(", d) + strings.Repeat(")", d) + " }\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := b.Facts(ctx, "go", deep); err == nil {
		t.Skip("the parse finished inside 1ms; nothing to stop")
	} else if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	for i := 0; i < 4; i++ {
		f, err := b.Facts(context.Background(), "go", []byte("package p\n\nfunc A() {}\n"))
		if err != nil || len(f.Symbols) != 1 || f.Symbols[0].Name != "A" || f.Symbols[0].Range.Start.Line != 3 {
			t.Fatalf("after a halted parse: %+v, %v", f, err)
		}
	}
}

// The C runtime used as the fallback reads a file up to the registry's
// configured size limit, not only up to the 2 MiB default.
func TestCGOFallbackHonoursTheConfiguredSizeLimit(t *testing.T) {
	b, err := CGOBackend()
	if err != nil {
		t.Fatal(err)
	}
	sb, ok := b.(sizedFactsBackend)
	if !ok {
		t.Fatal("the C runtime does not take a size limit")
	}
	var src strings.Builder
	src.WriteString("package p\n\nfunc A() {}\n")
	for src.Len() <= MaxSourceBytes {
		src.WriteString("// filler filler filler filler filler filler filler filler filler\n")
	}
	if _, err := b.Facts(context.Background(), "go", []byte(src.String())); err == nil {
		t.Fatal("the default limit no longer refuses a file over 2 MiB; the test needs a larger file")
	}
	f, err := sb.factsWithin(context.Background(), "go", []byte(src.String()), 4*MaxSourceBytes)
	if err != nil || len(f.Symbols) != 1 || f.Symbols[0].Name != "A" {
		t.Fatalf("facts = %+v, %v", f, err)
	}
	if _, err := sb.factsWithin(context.Background(), "go", []byte(src.String()), MaxSourceBytes); err == nil {
		t.Fatal("a file over the given limit was read")
	}
}
