package parse

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestScanDefinitionsPerLanguage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		lang, src string
		want      map[string]model.EntityKind
	}{
		{"go", "package p\n// func Commented() {}\nfunc (s *S) Method() {}\nfunc Free() {}\ntype T struct{}\n",
			map[string]model.EntityKind{"Method": model.KindFunction, "Free": model.KindFunction, "T": model.KindClass}},
		{"python", "class A:\n    async def run(self):\n        pass\n# def nope():\n",
			map[string]model.EntityKind{"A": model.KindClass, "run": model.KindFunction}},
		{"typescript", "export async function load() {}\nexport default class Box {}\n  interface Shape {}\n",
			map[string]model.EntityKind{"load": model.KindFunction, "Box": model.KindClass, "Shape": model.KindInterface}},
		{"rust", "pub fn go() {}\npub(crate) struct S;\n// fn no()\n",
			map[string]model.EntityKind{"go": model.KindFunction, "S": model.KindClass}},
		{"java", "public final class Svc {\n  /* class Fake */\n}\ninterface Port {}\n",
			map[string]model.EntityKind{"Svc": model.KindClass, "Port": model.KindInterface}},
	}
	for _, c := range cases {
		got := map[string]model.EntityKind{}
		for _, s := range ScanDefinitions("f", c.lang, []byte(c.src)) {
			got[s.Name] = s.Kind
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v, want %v", c.lang, got, c.want)
			continue
		}
		for n, k := range c.want {
			if got[n] != k {
				t.Errorf("%s: %s = %q, want %q", c.lang, n, got[n], k)
			}
		}
	}
	if got := ScanDefinitions("f", "brainfuck", []byte("func X() {}")); got != nil {
		t.Errorf("a language with no rule yielded %v", got)
	}
}
