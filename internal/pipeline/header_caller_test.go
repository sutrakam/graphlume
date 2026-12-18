package pipeline

import (
	"context"
	"strings"
	"testing"
)

// callerFixture holds the two shapes where the innermost definition by lines
// is not the caller, or was not named as it.
//
// app.py: Python runs a decorator expression, a default value and an
// annotation when the `def` statement runs, in the scope the statement is
// written in.
//
// nested.ts: a call in a function declared inside another, in an arrow or a
// function expression bound to a name, or in a method of a class or object
// declared in a function belongs to that inner definition; a call in an
// anonymous callback belongs to the nearest definition around it.
var callerFixture = map[string]string{
	"app.py": `def deco(arg=None):
    def wrap(fn):
        return fn
    return wrap


def make_name():
    return "x"


def default_value():
    return 1


@deco(make_name())
def with_args(x=default_value()) -> make_name():
    return default_value()


class Decorated:
    @deco(make_name())
    def method(self, x=default_value()):
        return make_name()


def outer():
    @deco(make_name())
    def inner(x=default_value()):
        return make_name()
    return inner
`,
	// A route decorator inside a function, and a route registered by a call:
	// the endpoint the route analyser makes for the line is not their caller.
	"web.py": `from flask import Flask


def make_app():
    app = Flask(__name__)

    @app.route(prefix("/"))
    def index():
        return prefix("x")

    return app


def prefix(p):
    return p
`,
	"nested.ts": `export function helper(): number {
  return 1;
}

export function other(): number {
  return 2;
}

export function outerDecl(): number {
  function innerDecl(): number {
    return helper();
  }
  const innerArrow = () => {
    return other();
  };
  const innerFn = function () {
    return helper();
  };
  [1, 2].forEach(() => {
    other();
  });
  return innerDecl() + innerArrow() + innerFn();
}

export function factory() {
  class Local {
    run(): number {
      return helper();
    }
  }
  const obj = {
    method() {
      return other();
    },
  };
  return [new Local(), obj];
}
`,
}

// callerEdited is the fixture with a comment added to the end of each file:
// every definition is where it was.
func callerEdited() map[string]string {
	out := map[string]string{}
	for p, body := range callerFixture {
		mark := "//"
		if strings.HasSuffix(p, ".py") {
			mark = "#"
		}
		out[p] = body + mark + " edited\n"
	}
	return out
}

// TestHeaderAndNestedCallsNameTheirCaller: the caller of a call written in a
// Python definition's header is the scope the definition is written in, the
// caller of a call in a nested TypeScript definition is that definition, and
// an index from scratch and a refresh of the same tree agree on both.
func TestHeaderAndNestedCallsNameTheirCaller(t *testing.T) {
	want := strings.Join(sameLineEdges(t, oracleFull(t, callerEdited(), false)), "\n  ")
	h := oracleFull(t, callerFixture, false)
	h.refreshTo(callerFixture, callerEdited(), false, nil)
	if got := strings.Join(sameLineEdges(t, h), "\n  "); got != want {
		t.Fatalf("a refresh differs from a full index of the same tree\nfull:\n  %s\nrefreshed:\n  %s", want, got)
	}
	top := "app.py:file:(top level of app.py)"
	for _, edge := range []string{
		// A decorator on a module-level function, and a call among its
		// arguments: the module.
		top + " -> app.py:function:deco @15:1 high",
		top + " -> app.py:function:make_name @15:6 high",
		// Its default value and its return annotation: the module too.
		top + " -> app.py:function:default_value @16:16 high",
		top + " -> app.py:function:make_name @16:36 high",
		// Its body: the function.
		"app.py:function:with_args -> app.py:function:default_value @17:11 high",
		// On a method: the class, which is what class-level code starts from.
		"app.py:class:Decorated -> app.py:function:deco @21:5 high",
		"app.py:class:Decorated -> app.py:function:make_name @21:10 high",
		"app.py:class:Decorated -> app.py:function:default_value @22:23 high",
		"app.py:function:method -> app.py:function:make_name @23:15 high",
		// On a nested function: the function it is written in.
		"app.py:function:outer -> app.py:function:deco @27:5 high",
		"app.py:function:outer -> app.py:function:make_name @27:10 high",
		"app.py:function:outer -> app.py:function:default_value @28:16 high",
		"app.py:function:inner -> app.py:function:make_name @29:15 high",

		"nested.ts:function:innerDecl -> nested.ts:function:helper @11:11 high",
		"nested.ts:function:innerArrow -> nested.ts:function:other @14:11 high",
		"nested.ts:function:innerFn -> nested.ts:function:helper @17:11 high",
		// An anonymous callback has no symbol: the function around it.
		"nested.ts:function:outerDecl -> nested.ts:function:other @20:4 high",
		"nested.ts:method:run -> nested.ts:function:helper @28:13 high",
		"nested.ts:method:method -> nested.ts:function:other @33:13 high",
	} {
		if !strings.Contains(want, edge) {
			t.Errorf("missing edge %q; edges:\n  %s", edge, want)
		}
	}
	if !strings.Contains(want, "web.py:function:make_app -> web.py:function:prefix @7:") {
		t.Errorf("the call in a route decorator inside make_app is not make_app's; edges:\n  %s", want)
	}
	// Every call edge starts from a definition whose lines hold the call, or
	// from the file; none starts from a route's endpoint.
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT sf.path || ':' || s.kind || ':' || s.name || '@' || s.start_line || '-' || s.end_line || ' -> ' || d.name || ' @' || e.evidence_line
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind IN ('CALLS','INSTANTIATES') AND s.kind <> 'file'
		   AND (s.kind = 'endpoint' OR e.evidence_line < s.start_line OR e.evidence_line > max(s.end_line, s.start_line))`, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var bad string
		if err := rows.Scan(&bad); err != nil {
			t.Fatal(err)
		}
		t.Errorf("the caller does not hold its call: %s", bad)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, edge := range []string{
		"app.py:function:with_args -> app.py:function:default_value @16",
		"app.py:function:with_args -> app.py:function:make_name @16",
		"app.py:function:method -> app.py:function:default_value @22",
		"app.py:function:inner -> app.py:function:default_value @28",
	} {
		if strings.Contains(want, edge) {
			t.Errorf("a call in a signature is attributed to the function it defines: %q", edge)
		}
	}
}
