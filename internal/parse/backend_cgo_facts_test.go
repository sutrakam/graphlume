//go:build cgo_parser

package parse

import (
	"context"
	"strings"
	"testing"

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
