package mcp

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// frontdoorExample is one valid argument object for the front door: its
// action and the other arguments that action needs. The tool description
// renders every example compactly, so an agent sees a call that works for
// each action, and frontdoor_examples_test.go runs each one through the
// server's own argument handling.
type frontdoorExample struct {
	Action string
	Args   map[string]any
}

// frontdoorExamples holds one example per entry of frontdoorActions, in the
// same order.
var frontdoorExamples = []frontdoorExample{
	{"explore", map[string]any{"name": "Run"}},
	{"context", map[string]any{"query": "add retry"}},
	{"search", map[string]any{"query": "retry backoff"}},
	{"symbol", map[string]any{"name": "Run"}},
	{"callers", map[string]any{"name": "Run"}},
	{"callees", map[string]any{"name": "Run"}},
	{"references", map[string]any{"name": "Config"}},
	{"writers", map[string]any{"name": "Config.Port"}},
	{"impact", map[string]any{"name": "Run"}},
	{"tests", map[string]any{"name": "Run"}},
	{"diff", map[string]any{"diff": "<diff>"}},
	{"compress_diff", map[string]any{"diff": "<diff>"}},
	{"changes", map[string]any{"name": "main"}},
	{"compare", map[string]any{"name": "v1.0", "query": "HEAD"}},
	{"compat", map[string]any{"name": "v1.0", "query": "HEAD"}},
	{"implementations", map[string]any{"name": "Store"}},
	{"overview", nil},
	{"query", map[string]any{"query": "SELECT name FROM symbols_v"}},
	{"outline", map[string]any{"path": "main.go"}},
	{"skeleton", map[string]any{"path": "main.go"}},
	{"read_symbol", map[string]any{"name": "Run"}},
	{"sandbox_query", nil},
	{"handoff", map[string]any{"query": "finish refactor"}},
	{"pack", map[string]any{"query": "fix login"}},
	{"endpoints", map[string]any{"kind": "GET"}},
	{"outbound", nil},
	{"tables", nil},
	{"blindspots", nil},
	{"plan", map[string]any{"name": "Run"}},
	{"rename", map[string]any{"name": "Run", "new_name": "Start"}},
	{"config", map[string]any{"name": "PORT"}},
	{"patch", map[string]any{"path": "main.go", "content": "<file>", "dry_run": true}},
	{"paths", map[string]any{"name": "main", "query": "Run"}},
	{"flow_verdict", map[string]any{"name": "main", "query": "Exec"}},
	{"traceback", map[string]any{"content": "<trace>"}},
	{"mentions", map[string]any{"name": "Run"}},
	{"memory_search", map[string]any{"query": "retry"}},
	{"history", map[string]any{"name": "Run"}},
	{"projects", nil},
	{"estate", map[string]any{"name": "Run"}},
	{"pattern", map[string]any{"query": "fmt.Println($X)", "lang": "go"}},
	{"flows", map[string]any{"name": "main"}},
	{"gates", map[string]any{"path": "main.go", "line": 10}},
	{"flows_to", map[string]any{"path": "main.go", "line": 10}},
	{"shape_check", map[string]any{"name": "GET /users"}},
	{"api_impact", map[string]any{"query": "/users"}},
	{"index", map[string]any{"async": true}},
	{"status", nil},
	{"batch", map[string]any{"items": []any{map[string]any{"action": "callers", "args": map[string]any{"name": "F"}}}}},
	{"describe", map[string]any{"name": "callers"}},
}

// arguments is the example as the argument object a client sends.
func (e frontdoorExample) arguments() map[string]any {
	out := map[string]any{"action": e.Action}
	for k, v := range e.Args {
		out[k] = v
	}
	return out
}

// String renders the example as the description shows it: the action, then
// key=value for each other argument in name order. A string value is quoted
// only when it holds a space; other values are written as JSON.
func (e frontdoorExample) String() string {
	keys := make([]string, 0, len(e.Args))
	for k := range e.Args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(e.Action)
	for _, k := range keys {
		b.WriteString(" " + k + "=")
		if s, ok := e.Args[k].(string); ok && !strings.ContainsAny(s, " \"") {
			b.WriteString(s)
			continue
		}
		var v bytes.Buffer
		enc := json.NewEncoder(&v)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(e.Args[k])
		b.WriteString(strings.TrimSpace(v.String()))
	}
	return b.String()
}

// frontdoorExampleList is every example joined for the tool description.
func frontdoorExampleList() string {
	parts := make([]string, len(frontdoorExamples))
	for i, e := range frontdoorExamples {
		parts[i] = e.String()
	}
	return strings.Join(parts, "; ")
}
