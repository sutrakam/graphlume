package stacktrace

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The fuzz targets, one per runtime's parser and one for all of them at once,
// hold the same invariants: a trace is text someone pasted, so no input may
// panic; the same input gives the same parse; every frame points at a line of
// the input and repeats what that line says rather than inventing it; and the
// root is a section that holds frames.

func FuzzParseGo(f *testing.F)     { fuzzParser(f, ParseGo, Go) }
func FuzzParseJava(f *testing.F)   { fuzzParser(f, ParseJava, Java) }
func FuzzParsePython(f *testing.F) { fuzzParser(f, ParsePython, Python) }
func FuzzParseV8(f *testing.F)     { fuzzParser(f, ParseV8, JavaScript) }
func FuzzParse(f *testing.F)       { fuzzParser(f, Parse, "") }

var fuzzSeeds = []string{
	"",
	"\n\n",
	"goroutine 1 [running]:\nmain.main()\n\t/app/main.go:9 +0x2c\n",
	"main.(*T).m(...)\n",
	"created by main.main in goroutine 1\n\t/a.go:1\n",
	"\tat a.B.c(B.java:1)\n\t... 3 more\nCaused by: x\n\tat d.E.f(Native Method)\n",
	"\tat .(:)\n",
	"Traceback (most recent call last):\n  File \"a.py\", line 1, in <module>\n    x()\nE: y\n",
	"  | File \"\", line 0\n  [Previous line repeated 99999999999999999999 more times]\n",
	"    at f (/a.js:1:2)\n    at /b.js:3:4\n  [cause]: E\n    at g (eval at h (c.js:1:1), <anonymous>:1:1)\n",
	"    at async Promise.all (index 0)\n    at x (native)\n",
	"\xff\xfe at \x00(\n",
}

func fuzzParser(f *testing.F, parse func(string) (Trace, error), only Language) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	for _, name := range []string{"go_panic", "java_caused_by", "python_chained", "v8_node"} {
		if raw, err := os.ReadFile(filepath.Join("testdata", name+".txt")); err == nil {
			f.Add(string(raw))
		}
	}
	f.Fuzz(func(t *testing.T, src string) {
		tr, err := parse(src)
		if err != nil {
			if len(src) <= MaxInputBytes {
				t.Fatalf("input under the cap refused: %v", err)
			}
			return
		}
		again, _ := parse(src)
		if !reflect.DeepEqual(tr, again) {
			t.Fatal("the same input parsed two ways")
		}
		lines := strings.Split(strings.ToValidUTF8(src, "�"), "\n")
		if (tr.Root < 0) != (len(tr.Sections) == 0) || tr.Root >= len(tr.Sections) {
			t.Fatalf("root %d with %d sections", tr.Root, len(tr.Sections))
		}
		for _, s := range tr.Sections {
			if len(s.Frames) == 0 {
				t.Fatal("a section without frames was kept")
			}
			if len(s.Header) > maxHeaderBytes+len("…") {
				t.Fatalf("header of %d bytes", len(s.Header))
			}
			if s.Omitted < 0 {
				t.Fatalf("omitted %d", s.Omitted)
			}
			for _, fr := range s.Frames {
				if only != "" && fr.Language != only {
					t.Fatalf("the %s parser produced a %s frame", only, fr.Language)
				}
				if fr.Language != s.Language {
					t.Fatalf("a %s frame in a %s section", fr.Language, s.Language)
				}
				if fr.InputLine < 1 || fr.InputLine > len(lines) {
					t.Fatalf("frame on input line %d of %d", fr.InputLine, len(lines))
				}
				if fr.Line < 0 || fr.Column < 0 {
					t.Fatalf("negative position %d:%d", fr.Line, fr.Column)
				}
				// Go writes the file on the line after the function.
				written := lines[fr.InputLine-1]
				if fr.InputLine < len(lines) {
					written += "\n" + lines[fr.InputLine]
				}
				for _, part := range []string{fr.Function, fr.Class, fr.File} {
					if !strings.Contains(written, part) {
						t.Fatalf("frame field %q is not in the input it came from: %q", part, written)
					}
				}
			}
		}
	})
}
