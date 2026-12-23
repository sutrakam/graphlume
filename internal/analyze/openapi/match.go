package openapi

import (
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Role says which side of an operation a schema is on.
type Role string

const (
	// RoleRequest is a schema the request body or a parameter refers to.
	RoleRequest Role = "request"
	// RoleResponse is a schema a response refers to.
	RoleResponse Role = "response"
)

// Schema is one named schema an operation refers to through $ref.
type Schema struct {
	Name string
	Role Role
	Line int
}

// maxSchemasPerOperation bounds what one operation contributes; a spec that
// names more schemas in one operation is generated output.
const maxSchemasPerOperation = 32

// basePath reads the prefix a spec puts in front of every path: Swagger's
// basePath, or the path of OpenAPI's first server URL. "" when none, or "/".
func basePath(root *yaml.Node) string {
	raw := ""
	if b := value(root, "basePath"); b != nil && b.Kind == yaml.ScalarNode {
		raw = b.Value
	} else if servers := value(root, "servers"); servers != nil && servers.Kind == yaml.SequenceNode && len(servers.Content) > 0 {
		if first := servers.Content[0]; first.Kind == yaml.MappingNode {
			if u := value(first, "url"); u != nil && u.Kind == yaml.ScalarNode {
				raw = u.Value
				if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
					raw = parsed.Path
				}
			}
		}
	}
	if strings.ContainsAny(raw, "{}") || !strings.HasPrefix(raw, "/") {
		// A templated server URL ({scheme}://{host}/v1) or a relative one says
		// nothing a route can be matched against.
		return ""
	}
	return strings.TrimRight(raw, "/")
}

// lastLine is the greatest line any node under n is on, at least from.
func lastLine(n *yaml.Node, from int) int {
	best := max(from, n.Line)
	for _, c := range n.Content {
		best = max(best, lastLine(c, best))
	}
	return best
}

// schemasOf collects the component schemas an operation refers to, each with
// the side it is on: under requestBody or parameters a request, under
// responses a response.
func schemasOf(op *yaml.Node) []Schema {
	var out []Schema
	var walk func(n *yaml.Node, role Role)
	walk = func(n *yaml.Node, role Role) {
		if len(out) >= maxSchemasPerOperation {
			return
		}
		switch n.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				r := role
				switch k.Value {
				case "requestBody", "parameters":
					if r == "" {
						r = RoleRequest
					}
				case "responses":
					if r == "" {
						r = RoleResponse
					}
				case "$ref":
					if name := schemaName(v.Value); name != "" && r != "" && v.Kind == yaml.ScalarNode {
						out = append(out, Schema{Name: name, Role: r, Line: v.Line})
					}
					continue
				}
				walk(v, r)
			}
		case yaml.SequenceNode:
			for _, c := range n.Content {
				walk(c, role)
			}
		}
	}
	walk(op, "")
	return out
}

// schemaName is the schema a local $ref names: #/components/schemas/X
// (OpenAPI 3) or #/definitions/X (Swagger 2). "" for any other reference.
func schemaName(ref string) string {
	for _, prefix := range []string{"#/components/schemas/", "#/definitions/"} {
		if name, ok := strings.CutPrefix(ref, prefix); ok && name != "" && !strings.Contains(name, "/") {
			return name
		}
	}
	return ""
}

// EncodeDoc writes what the link pass needs of an operation beyond its name:
// the spec's base path and its schemas, one per line ("base /v1",
// "request Order", "response User"). The index keeps it as the operation's
// doc, which is also what a reader is shown.
func EncodeDoc(op Operation) string {
	var lines []string
	if op.Base != "" {
		lines = append(lines, "base "+op.Base)
	}
	seen := map[Schema]bool{}
	for _, s := range op.Schemas {
		k := Schema{Name: s.Name, Role: s.Role}
		if seen[k] {
			continue
		}
		seen[k] = true
		lines = append(lines, string(s.Role)+" "+s.Name)
	}
	return strings.Join(lines, "\n")
}

// DecodeDoc reads what EncodeDoc wrote. Lines it did not write are ignored.
func DecodeDoc(doc string) (base string, schemas []Schema) {
	for _, line := range strings.Split(doc, "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || val == "" || strings.Contains(val, " ") {
			continue
		}
		switch key {
		case "base":
			base = val
		case string(RoleRequest), string(RoleResponse):
			schemas = append(schemas, Schema{Name: val, Role: Role(key)})
		}
	}
	return base, schemas
}

// Template folds a path so every parameter spelling compares equal:
// /users/{id}, /users/:id, /users/<int:id> and /users/[id] all become
// /users/{}. A trailing slash and a query string are dropped.
func Template(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.Trim(p, "/")
	if p == "" {
		return "/"
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if isParam(s) {
			segs[i] = "{}"
		}
	}
	return "/" + strings.Join(segs, "/")
}

func isParam(s string) bool {
	switch {
	case s == "*" || strings.HasPrefix(s, ":") || strings.HasPrefix(s, "*"):
		return true
	case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"),
		strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">"),
		strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
		return true
	}
	return false
}

// Route is a route found in the code, as the matcher needs it.
type Route struct {
	// ID is the caller's handle for the route (an endpoint symbol id).
	ID     int64
	Method string
	Path   string
	// File is the repository path the route is declared in, for scoping a
	// spec to the service it describes. Match does not read it.
	File string
}

// RouteMatch is a route that serves an operation.
type RouteMatch struct {
	Route Route
	// Confidence is high when method and path are written identically, medium
	// when the path matches only once parameters are folded (Template) or the
	// route answers any method.
	Confidence model.Confidence
	Exact      bool
}

// anyMethod reports whether a route's method answers every verb.
func anyMethod(m string) bool {
	switch strings.ToUpper(m) {
	case "ANY", "ALL", "*", "":
		return true
	}
	return false
}

// Match returns the routes that serve op, in the order given. A route serves
// it when the methods agree and its path equals the operation's path, with or
// without the spec's base path in front.
func Match(op Operation, routes []Route) []RouteMatch {
	var out []RouteMatch
	full := []string{op.Path}
	if op.Base != "" {
		full = append(full, op.Base+op.Path)
	}
	for _, r := range routes {
		methodExact := strings.EqualFold(r.Method, op.Method)
		if !methodExact && !anyMethod(r.Method) {
			continue
		}
		exact, templ := false, false
		for _, p := range full {
			if strings.TrimRight(r.Path, "/") == strings.TrimRight(p, "/") {
				exact = true
			}
			if Template(r.Path) == Template(p) {
				templ = true
			}
		}
		switch {
		case exact && methodExact:
			out = append(out, RouteMatch{Route: r, Confidence: model.ConfidenceHigh, Exact: true})
		case exact || templ:
			out = append(out, RouteMatch{Route: r, Confidence: model.ConfidenceMedium})
		}
	}
	return out
}

// Drift compares a spec with the code: the operations no route serves, and
// the routes no operation declares. With no operations there is no spec to
// drift from, and both are nil.
func Drift(ops []Operation, routes []Route) (specOnly []Operation, codeOnly []Route) {
	if len(ops) == 0 {
		return nil, nil
	}
	served := map[int64]bool{}
	for _, op := range ops {
		ms := Match(op, routes)
		if len(ms) == 0 {
			specOnly = append(specOnly, op)
		}
		for _, m := range ms {
			served[m.Route.ID] = true
		}
	}
	for _, r := range routes {
		if !served[r.ID] {
			codeOnly = append(codeOnly, r)
		}
	}
	return specOnly, codeOnly
}
