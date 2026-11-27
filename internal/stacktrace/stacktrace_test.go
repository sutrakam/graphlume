package stacktrace

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden parses under testdata")

// TestParseGoldens holds each runtime's parse to a reviewed golden: the
// sections, their headers, every frame's function, file, line and input line,
// and which section is the root cause.
func TestParseGoldens(t *testing.T) {
	for _, name := range []string{"go_panic", "java_caused_by", "python_chained", "v8_node"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			tr, err := Parse(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.MarshalIndent(tr, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			golden := filepath.Join("testdata", name+".golden.json")
			if *update {
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("parse of %s differs from %s:\n%s", name, golden, got)
			}
		})
	}
}

func TestParseGoPanic(t *testing.T) {
	tr := mustParse(t, "go_panic")
	if len(tr.Sections) != 2 || tr.Root != 0 {
		t.Fatalf("want two goroutines with the first as root, got %d sections, root %d", len(tr.Sections), tr.Root)
	}
	s := tr.Sections[0]
	if !strings.HasPrefix(s.Header, "panic: runtime error") || !strings.Contains(s.Header, "goroutine 7 [running]") {
		t.Errorf("the panicking goroutine's header should carry the panic and the goroutine: %q", s.Header)
	}
	want := []Frame{
		{Language: Go, Function: "testing.tRunner.func1.2", File: "/usr/local/go/src/testing/testing.go", Line: 1632, InputLine: 6},
		{Language: Go, Function: "panic", File: "/usr/local/go/src/runtime/panic.go", Line: 770, InputLine: 8},
		{Language: Go, Function: "github.com/acme/shop/internal/pay.(*Charger).Charge", File: "/go/src/github.com/acme/shop/internal/pay/charge.go", Line: 23, InputLine: 10},
		{Language: Go, Function: "github.com/acme/shop/internal/pay.Checkout.func1", File: "/home/runner/work/shop/shop/internal/pay/checkout.go", Line: 14, InputLine: 12},
	}
	for i, w := range want {
		if s.Frames[i] != w {
			t.Errorf("frame %d = %+v, want %+v", i, s.Frames[i], w)
		}
	}
	last := s.Frames[len(s.Frames)-1]
	if last.Function != "testing.(*T).Run" || last.Line != 1742 {
		t.Errorf("a created-by line is a frame of its own: %+v", last)
	}
}

func TestParseJavaCauseChain(t *testing.T) {
	tr := mustParse(t, "java_caused_by")
	if len(tr.Sections) != 3 {
		t.Fatalf("want the exception, its suppressed exception and its cause, got %d sections", len(tr.Sections))
	}
	if !tr.Sections[1].Suppressed || !tr.Sections[2].CausedBy {
		t.Errorf("sections are not marked: %+v", tr.Sections)
	}
	if tr.Root != 2 {
		t.Errorf("the root cause is the last Caused by, got section %d", tr.Root)
	}
	if tr.Sections[2].Omitted != 3 || tr.Sections[1].Omitted != 4 {
		t.Errorf("`... N more` is counted per section: %d, %d", tr.Sections[1].Omitted, tr.Sections[2].Omitted)
	}
	f := tr.Sections[0].Frames[2]
	if f.Class != "java.util.ArrayList" || f.Function != "java.util.ArrayList.forEach" {
		t.Errorf("the module prefix is part of no class: %+v", f)
	}
	if f := tr.Sections[0].Frames[3]; f.Class != "com.shop.Main" {
		t.Errorf("the class-loader prefix is part of no class: %+v", f)
	}
	if f := tr.Sections[2].Frames[3]; f.File != "" || f.Line != 0 || f.Class != "sun.reflect.NativeMethodAccessorImpl" {
		t.Errorf("a native frame has no file: %+v", f)
	}
	if f := tr.Sections[2].Frames[4]; f.File != "Proxy.java" || f.Line != 52 {
		t.Errorf("logback's jar suffix is not part of the location: %+v", f)
	}
}

func TestParsePythonInnermostFirst(t *testing.T) {
	tr := mustParse(t, "python_chained")
	if len(tr.Sections) != 2 || tr.Root != 0 {
		t.Fatalf("want two tracebacks with the first as root cause, got %d, root %d", len(tr.Sections), tr.Root)
	}
	if got := tr.Sections[0].Header; got != "AttributeError: 'NoneType' object has no attribute 'price'" {
		t.Errorf("Python names the exception after the frames: header %q", got)
	}
	inner := tr.Sections[1].Frames[0]
	if inner.Function != "total" || inner.Line != 22 {
		t.Errorf("the innermost frame comes first: %+v", inner)
	}
	if tr.Sections[1].Omitted != 2 {
		t.Errorf("a repeated line is counted as omitted: %d", tr.Sections[1].Omitted)
	}
	if n := len(tr.Sections[0].Frames); n != 2 {
		t.Errorf("source and caret lines are not frames: %d frames", n)
	}
}

func TestParseV8(t *testing.T) {
	tr := mustParse(t, "v8_node")
	if len(tr.Sections) != 2 || tr.Root != 1 || !tr.Sections[1].CausedBy {
		t.Fatalf("want the error and its [cause], the cause as root: %+v", tr)
	}
	fs := tr.Sections[0].Frames
	if fs[0].Function != "OrderService.place" || fs[0].File != "/app/src/orders/service.ts" || fs[0].Line != 42 || fs[0].Column != 17 {
		t.Errorf("frame 0 = %+v", fs[0])
	}
	if fs[1].Function != "Checkout" || fs[1].File != "webpack:///./src/checkout.ts" {
		t.Errorf("a source-map path is kept as written, and `new` is not part of the name: %+v", fs[1])
	}
	if fs[2].Function != "Promise.all" || fs[2].File != "" {
		t.Errorf("an async frame with no location: %+v", fs[2])
	}
	if fs[3].Function != "" || fs[3].File != "/app/src/server.js" {
		t.Errorf("an anonymous frame: %+v", fs[3])
	}
	if f := tr.Sections[1].Frames[1]; f.File != `C:\a\shop\src\db\pool.js` || f.Line != 3 {
		t.Errorf("a Windows path: %+v", f)
	}
}

// TestParseRefusesOverCap: the input cap is a refusal, not a silent cut.
func TestParseRefusesOverCap(t *testing.T) {
	big := strings.Repeat("x", MaxInputBytes+1)
	if _, err := Parse(big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("want ErrTooLarge, got %v", err)
	}
	if _, err := Parse(big[:MaxInputBytes]); err != nil {
		t.Errorf("input at the cap is accepted: %v", err)
	}
}

// TestParseSeparatesPastedTraces: two traces pasted one after the other are
// two sections, even in one language with no explicit header between them.
func TestParseSeparatesPastedTraces(t *testing.T) {
	tr, err := Parse("Error: a\n    at f (/x/a.js:1:1)\nError: b\n    at g (/x/b.js:2:2)\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Sections) != 2 || tr.Sections[1].Header != "Error: b" {
		t.Fatalf("want two sections, got %+v", tr.Sections)
	}
}

// TestParseWithoutFrames: text with no frame is an empty trace with no root,
// never an error.
func TestParseWithoutFrames(t *testing.T) {
	tr, err := Parse("just a log line\nanother one\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Sections) != 0 || tr.Root != -1 {
		t.Errorf("want no sections and root -1, got %+v", tr)
	}
}

func mustParse(t *testing.T, name string) Trace {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return tr
}
