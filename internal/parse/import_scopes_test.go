package parse

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// scopedRows lists the rows of a result as "path alias scopes".
func scopedRows(res *Result) string {
	var out []string
	for _, i := range res.Imports {
		s := i.Path + " " + i.Alias
		for _, r := range i.Scopes {
			s += fmt.Sprintf(" %d:%d-%d:%d", r.Start.Line, r.Start.Col, r.End.Line, r.End.Col)
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// TestImportScopes pins the part of the file an import is recorded to hold in.
func TestImportScopes(t *testing.T) {
	const vue = "<script>\nfunction f() {\n  const { send } = require('./a')\n  send()\n}\n</script>\n"
	for _, c := range []struct{ name, file, src, want string }{
		{"python", "m.py", "from a import x\n\ndef f():\n    if x:\n        from b import y as z\n    return z()\n",
			"a \na .x\nb  4:4-6:14\nb .z=y 4:4-6:14"},
		{"rust", "m.rs", "use a::x;\nfn f() {\n    x();\n    use b::y;\n}\n", "a::x \nb::y  2:7-5:1"},
		{"lua", "m.lua", "local a = require(\"a\")\nlocal function f()\n  g = require(\"g\")\n  local b = require(\"b\")\n  b.y()\nend\n",
			"a a\nb b 4:21-5:7\ng "},
		{"two in one name", "m.py", "def f():\n    import a\n\ndef g():\n    import a\n", "a  2:4-2:12 5:4-5:12"},
		{"one of them in the file", "m.py", "import a\n\ndef g():\n    import a\n", "a "},
		{"javascript", "m.js", "function f() {\n  { const { send } = require('./a'); send() }\n}\n", "./a \n./a .send 2:2-2:45"},
		{"vue", "m.vue", vue, "./a \n./a .send 2:13-5:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, err := NewRegistry().ForFile(c.file).Parse(context.Background(), c.file, []byte(c.src))
			if err != nil {
				t.Fatal(err)
			}
			if got := scopedRows(res); got != c.want {
				t.Errorf("import rows:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

// TestImportScopesOfAUTF16File: a file decoded from UTF-16 keeps its positions
// in the file's own bytes, an import's scope like every other.
func TestImportScopesOfAUTF16File(t *testing.T) {
	src := "def f():\n    from b import y\n    return y()\n"
	text, offsets, ok := DecodeUTF16(encodeUTF16(src, false, true))
	if !ok {
		t.Fatal("not read as UTF-16")
	}
	res, err := NewRegistry().ForFile("m.py").Parse(context.Background(), "m.py", text)
	if err != nil {
		t.Fatal(err)
	}
	offsets.Remap(res)
	if got, want := scopedRows(res), "b  2:8-3:28\nb .y 2:8-3:28"; got != want {
		t.Errorf("import rows:\n%s\nwant:\n%s", got, want)
	}
}
