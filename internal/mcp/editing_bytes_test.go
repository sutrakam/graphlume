package mcp

import (
	"context"
	"os"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
)

// Audit 14: the symbol editors (replace_symbol_body, edit_symbol,
// insert_after_symbol, safe_delete_symbol) write only a file whose bytes are
// the bytes the index read, change nothing outside the symbol's span, give
// inserted text the file's own line ending, BOM and final newline state, and
// refuse a file that is not UTF-8 rather than mix encodings.
func TestSymbolEditorsKeepTheFilesOwnForm(t *testing.T) {
	parallelTest(t)
	const lf = "package calc\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n\nfunc Multiply(a, b int) int {\n\treturn a * b\n}\n"
	type form struct {
		name     string
		content  string
		eol      string
		bom      bool
		finalEOL bool
		refused  bool
	}
	forms := []form{
		{name: "LF", content: lf, eol: "\n", finalEOL: true},
		{name: "CRLF", content: strings.ReplaceAll(lf, "\n", "\r\n"), eol: "\r\n", finalEOL: true},
		{name: "no final newline", content: strings.TrimSuffix(lf, "\n"), eol: "\n"},
		{name: "BOM", content: "\xEF\xBB\xBF" + lf, eol: "\n", bom: true, finalEOL: true},
		{name: "Latin-1", content: strings.Replace(lf, "package calc\n\n", "package calc\n// caf\xE9\n", 1), eol: "\n", finalEOL: true, refused: true},
	}
	type op struct {
		name string
		call func(s *Server) (*sdk.CallToolResult, error)
		// check compares the written file with the original outside the span.
		check func(t *testing.T, f form, got string)
	}
	multiply := func(f form) int { return strings.Index(f.content, "func Multiply") }
	replaced := func(t *testing.T, f form, got string) {
		head := f.content[:strings.Index(f.content, "func Add(a, b int) int {")+len("func Add(a, b int) int {")]
		if !strings.HasPrefix(got, head) || !strings.HasSuffix(got, f.content[multiply(f):]) {
			t.Errorf("bytes outside the body changed:\n%q", got)
		}
		if !strings.Contains(got, "\t// two lines"+f.eol+"\treturn b + a") {
			t.Errorf("the new body is not there in the file's line ending:\n%q", got)
		}
	}
	ops := []op{
		{"replace_symbol_body", func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.replaceSymbolBody(context.Background(), nil, replaceSymbolBodyArgs{Name: "Add", NewBody: "\t// two lines\r\n\treturn b + a\n"})
			return res, err
		}, replaced},
		{"edit_symbol", func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.editSymbol(context.Background(), nil, batchEditItem{Name: "Add", Content: "\t// two lines\r\n\treturn b + a"}, false)
			return res, err
		}, replaced},
		{"insert_after_symbol", func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.insertAfterSymbol(context.Background(), nil, insertAfterSymbolArgs{Name: "Add", Code: "\nfunc Sub(a, b int) int {\r\n\treturn a - b\n}"})
			return res, err
		}, func(t *testing.T, f form, got string) {
			cut := strings.Index(f.content, "}"+f.eol+f.eol+"func Multiply") + 1 + len(f.eol)
			if !strings.HasPrefix(got, f.content[:cut]) || !strings.HasSuffix(got, f.content[cut:]) {
				t.Errorf("bytes outside the insertion changed:\n%q", got)
			}
			if !strings.Contains(got, "func Sub(a, b int) int {"+f.eol+"\treturn a - b"+f.eol+"}") {
				t.Errorf("the inserted code is not there in the file's line ending:\n%q", got)
			}
		}},
		{"safe_delete_symbol", func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.safeDeleteSymbol(context.Background(), nil, safeDeleteSymbolArgs{Name: "Multiply", Force: true})
			return res, err
		}, func(t *testing.T, f form, got string) {
			want := f.content[:multiply(f)]
			if !f.finalEOL {
				want = strings.TrimRight(want, "\n")
			}
			if got != want {
				t.Errorf("after the delete:\n%q\nwant\n%q", got, want)
			}
		}},
	}
	for _, f := range forms {
		for _, o := range ops {
			t.Run(f.name+"/"+o.name, func(t *testing.T) {
				srv, path := editFixtureWith(t, nil, []byte(f.content), "calc.go", fs.HashBytes([]byte(f.content)))
				res, err := o.call(srv)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := os.ReadFile(path)
				got := string(b)
				if f.refused {
					if res == nil || !res.IsError || got != f.content {
						t.Fatalf("a non-UTF-8 file was not refused untouched: %s\n%q", resultText(res), got)
					}
					return
				}
				if res != nil && res.IsError {
					t.Fatalf("%s failed: %s", o.name, resultText(res))
				}
				o.check(t, f, got)
				if lfs, crlfs := strings.Count(got, "\n"), strings.Count(got, "\r\n"); (f.eol == "\r\n" && lfs != crlfs) || (f.eol == "\n" && crlfs != 0) {
					t.Errorf("mixed line endings (%d LF, %d CRLF):\n%q", lfs, crlfs, got)
				}
				if strings.HasPrefix(got, "\xEF\xBB\xBF") != f.bom {
					t.Errorf("BOM kept: %t, want %t", !f.bom, f.bom)
				}
				if strings.HasSuffix(got, "\n") != f.finalEOL {
					t.Errorf("final newline: %t, want %t:\n%q", !f.finalEOL, f.finalEOL, got)
				}
			})
		}
	}
}

// A file the index does not hold, or holds with other bytes, is refused by
// every symbol editor and left untouched: no empty-hash bypass.
func TestSymbolEditorsRefuseAFileTheIndexDidNotRead(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		name, path, hash string
	}{
		{"hash differs", "calc.go", fs.HashBytes([]byte("package calc\n"))},
		{"empty hash", "calc.go", ""},
	}
	calls := map[string]func(s *Server) (*sdk.CallToolResult, error){
		"replace_symbol_body": func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.replaceSymbolBody(context.Background(), nil, replaceSymbolBodyArgs{Name: "Add", NewBody: "\treturn 0"})
			return res, err
		},
		"edit_symbol": func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.editSymbol(context.Background(), nil, batchEditItem{Name: "Add", Content: "\treturn 0"}, false)
			return res, err
		},
		"insert_after_symbol": func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.insertAfterSymbol(context.Background(), nil, insertAfterSymbolArgs{Name: "Add", Code: "var x = 1"})
			return res, err
		},
		"safe_delete_symbol": func(s *Server) (*sdk.CallToolResult, error) {
			res, _, err := s.safeDeleteSymbol(context.Background(), nil, safeDeleteSymbolArgs{Name: "Multiply", Force: true})
			return res, err
		},
	}
	for _, tc := range cases {
		for name, call := range calls {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				srv, path := editFixtureWith(t, nil, []byte(editInitialContent), tc.path, tc.hash)
				res, err := call(srv)
				if err != nil {
					t.Fatal(err)
				}
				if res == nil || !res.IsError {
					t.Fatalf("%s wrote a file the index did not read: %s", name, resultText(res))
				}
				if b, _ := os.ReadFile(path); string(b) != editInitialContent {
					t.Errorf("a refused edit changed the file: %q", b)
				}
			})
		}
	}
}
