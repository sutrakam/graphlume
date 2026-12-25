package parse

import (
	"context"
	"strings"
	"testing"
)

func parseScript(t *testing.T, language, file, src string) *Result {
	t.Helper()
	p, err := parserForLanguage(language)
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Parse(context.Background(), file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status == StatusFailed {
		t.Fatalf("parse failed: %v", res.Err)
	}
	return res
}

// TestScriptOwners pins which object a method belongs to: the qualified name
// is what the resolver reads an owner from.
func TestScriptOwners(t *testing.T) {
	src := `function Shape() {}
Shape.prototype.area = function () { return 1; };
var app = module.exports = {};
app.init = function init() {};
exports.parse = function (s) { return s; };
other.thing = function () {};
function wrapper() { app.late = function () {}; Gadget.prototype.spin = function () {}; }
`
	res := parseScript(t, "javascript", "lib/shape.js", src)
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = strings.TrimPrefix(s.FQN, "")
	}
	for name, want := range map[string]string{
		"area": "lib/shape.js:Shape.area",
		"init": "lib/shape.js:app.init",
		"spin": "lib/shape.js:Gadget.spin",
	} {
		if got[name] != want {
			t.Errorf("%s has the qualified name %q, want %q", name, got[name], want)
		}
	}
	for _, name := range []string{"parse", "Shape"} {
		if q, ok := got[name]; ok && q != "" && strings.Contains(q, ".") {
			t.Errorf("%s is at the top level of its file and has the qualified name %q", name, q)
		}
	}
	for _, name := range []string{"thing", "late"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s is an assignment and defines nothing", name)
		}
	}
}

// TestCommonJSImportBindings pins the rows a `require` produces: one written in
// a function binds its name there and not in the whole file.
func TestCommonJSImportBindings(t *testing.T) {
	src := `'use strict';
var parse = require('./parse');
const { a, b: c } = require('./lib');
var q = require('./q').y;
var lazy;
function f() { var inner = require('./inner'); }
`
	res := parseScript(t, "javascript", "x.js", src)
	got := map[string]bool{}
	for _, imp := range res.Imports {
		got[imp.Path+"|"+imp.Alias] = true
		if inFunction := imp.Alias == "inner"; inFunction != (len(imp.Scopes) > 0) {
			t.Errorf("import row %s|%s holds in %v; only inner is bound in a function", imp.Path, imp.Alias, imp.Scopes)
		}
	}
	for _, want := range []string{
		"./inner|inner", "./parse|parse", "./parse|",
		"./lib|.a", "./lib|.c=b", "./lib|",
		"./q|.q=y", "./q|",
		"./inner|",
	} {
		if !got[want] {
			t.Errorf("missing import row %q; have %v", want, got)
		}
	}
	for _, unwanted := range []string{"./inner|.inner", "./lib|.b", "./lib|b"} {
		if got[unwanted] {
			t.Errorf("unexpected import row %q", unwanted)
		}
	}
}

// TestJSXAndNewReferences pins what a rendered component and a construction
// record: a call on the component, shaped like any other call.
func TestJSXAndNewReferences(t *testing.T) {
	src := `import { Button } from "./button";
export function Page() {
  const a = <Button variant="x" />;
  const b = <Foo.Bar>text</Foo.Bar>;
  const c = <Ctx.Provider value={1}><span /></Ctx.Provider>;
  const d = <div className="a"><svg:rect /></div>;
  const e = new Widget(1);
  const f = new ns.Gadget();
  return [a, b, c, d, e, f];
}
`
	res := parseScript(t, "tsx", "page.tsx", src)
	type ref struct{ kind, name, receiver, shape string }
	var got []ref
	for _, r := range res.References {
		got = append(got, ref{r.Kind, r.Name, r.Receiver, r.ReceiverKind})
	}
	want := []ref{
		{"reference.call", "Button", "", "bare"},
		{"reference.call", "Bar", "Foo", "name"},
		{"reference.jsx", "Ctx", "", ""},
		{"reference.call", "Widget", "", "bare"},
		{"reference.call", "Gadget", "ns", "name"},
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			found = found || g == w
		}
		if !found {
			t.Errorf("missing reference %+v; have %+v", w, got)
		}
	}
	for _, g := range got {
		switch g.name {
		case "div", "span", "svg", "rect", "Provider":
			t.Errorf("%q is HTML or a context's own part and records no reference; have %+v", g.name, g)
		}
	}
}

// TestStemName pins the rule that names an anonymous module.exports.
func TestStemName(t *testing.T) {
	for file, want := range map[string]string{
		"lib/view.js":                 "view",
		"/abs/lib/merge-options.js":   "mergeOptions",
		"router/index.js":             "router",
		"index.js":                    "index",
		"a/b/foo.config.js":           "fooConfig",
		"lib/9lives.js":               "",
		"C:\\proj\\lib\\thing.min.js": "thingMin",
	} {
		if got := stemName(file); got != want {
			t.Errorf("stemName(%q) = %q, want %q", file, got, want)
		}
	}
}

// TestScriptDestructuredAliases pins which names a top-level destructuring
// defines: one read from an object the repository does not define, that the
// file calls or exports. It is flagged an alias.
func TestScriptDestructuredAliases(t *testing.T) {
	src := `import { helpers } from './helpers'
const local = { run() {} }
const { assign, keys: listKeys, freeze } = Object
export const { parse } = JSON
const { now } = globalThis.performance
const { join } = require('path')
const { run } = local
const { fmt } = helpers
const { other } = Reflect
function f(assign) { assign(1) }
function g() { assign({}, {}); listKeys({}); now(); join('a'); run(); fmt() }
`
	for _, language := range []string{"javascript", "typescript", "tsx"} {
		res := parseScript(t, language, "src/a.ts", src)
		got := map[string]bool{}
		for _, s := range res.Symbols {
			if s.Kind == "constant" || s.Kind == "variable" {
				got[s.Name] = s.Alias
			}
		}
		for _, name := range []string{"assign", "listKeys", "parse", "now"} {
			if alias, ok := got[name]; !ok || !alias {
				t.Errorf("%s: %s is a destructured alias (defined %v, alias %v)", language, name, ok, alias)
			}
		}
		// freeze and other are never called or exported; join comes from a
		// require; run from an object the file defines; fmt from an import.
		for _, name := range []string{"freeze", "other", "join", "run", "fmt", "keys"} {
			if _, ok := got[name]; ok {
				t.Errorf("%s: %s is no definition", language, name)
			}
		}
	}
}

// TestScriptModuleSingletons pins the shared instance a module hands to other
// files: `const db = knex(cfg); module.exports = db` and `const prisma =
// global.prisma || new PrismaClient(); export default prisma` each define the
// name, so a lookup of it reaches the module and not a manifest key. A
// constant re-exporting what it required, a literal or object literal, and
// one no export names, define nothing.
func TestScriptModuleSingletons(t *testing.T) {
	cases := []struct {
		language, file, src string
		want, absent        []string
	}{
		{"javascript", "src/lib/db.js", "const knex = require(\"knex\")\nconst knexfile = require(\"../../knexfile\")\nconst db = knex(knexfile)\nconst unused = make()\n\nmodule.exports = db\n",
			[]string{"db"}, []string{"knex", "knexfile", "unused"}},
		{"typescript", "src/prisma/prisma-client.ts", "import { PrismaClient } from '@prisma/client';\nconst prisma = global.prisma || new PrismaClient();\nconst other = new PrismaClient();\nexport default prisma;\n",
			[]string{"prisma"}, []string{"other", "PrismaClient"}},
		{"javascript", "src/pool.js", "const pg = require('pg')\nconst pool = new pg.Pool()\nconst cache = new Map()\nconst again = require('./x')\nconst table = { a: 1 }\nconst limit = 5\nmodule.exports = { pool, cache: cache, again, table, limit }\nexports.extra = pool\n",
			[]string{"pool", "cache"}, []string{"pg", "again", "table", "limit"}},
		{"javascript", "src/svc.js", "const svc = createService()\nmodule.exports.svc = svc\n",
			[]string{"svc"}, nil},
	}
	for _, c := range cases {
		res := parseScript(t, c.language, c.file, c.src)
		got := map[string]string{}
		for _, s := range res.Symbols {
			got[s.Name] = string(s.Kind)
		}
		for _, name := range c.want {
			if got[name] != "constant" {
				t.Errorf("%s: %s is a module singleton and defines a constant, got %q (all: %v)", c.file, name, got[name], got)
			}
		}
		for _, name := range c.absent {
			if k, ok := got[name]; ok {
				t.Errorf("%s: %s is no definition, got %q", c.file, name, k)
			}
		}
	}
}
