package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// SchemaURL is where the generated schema is published; `graphlume init`
// writes it into .graphlume.yml as a yaml-language-server comment.
const SchemaURL = "https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/docs/reference/graphlume.schema.json"

// SchemaComment is the first line `graphlume init` puts in .graphlume.yml.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// schemaNode is a type's shape as the schema and the validator both see it,
// derived from the RepoConfig struct tags so neither can drift from the
// decoder.
type schemaNode struct {
	kind  string // object, array, string, boolean, integer, number, any
	props []schemaProp
	items *schemaNode
	// free: an object with keys the schema does not enumerate (a mapping from
	// glob to language, or a block that decodes itself).
	free bool
}

type schemaProp struct {
	name string
	node *schemaNode
}

var (
	yamlNodeType      = reflect.TypeOf(yaml.Node{})
	yamlUnmarshalerTy = reflect.TypeOf((*yaml.Unmarshaler)(nil)).Elem()
)

func buildSchema(t reflect.Type) *schemaNode {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == yamlNodeType {
		return &schemaNode{kind: "any"}
	}
	if reflect.PointerTo(t).Implements(yamlUnmarshalerTy) {
		// A type that decodes itself: its own error reports its keys.
		return &schemaNode{kind: "object", free: true}
	}
	switch t.Kind() {
	case reflect.Bool:
		return &schemaNode{kind: "boolean"}
	case reflect.String:
		return &schemaNode{kind: "string"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &schemaNode{kind: "integer"}
	case reflect.Float32, reflect.Float64:
		return &schemaNode{kind: "number"}
	case reflect.Slice, reflect.Array:
		return &schemaNode{kind: "array", items: buildSchema(t.Elem())}
	case reflect.Map:
		return &schemaNode{kind: "object", free: true}
	case reflect.Struct:
		n := &schemaNode{kind: "object"}
		collectProps(t, n)
		return n
	}
	return &schemaNode{kind: "any"}
}

func collectProps(t reflect.Type, n *schemaNode) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("yaml")
		if tag == "-" || (!f.IsExported() && !f.Anonymous) {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if strings.Contains(opts, "inline") {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				collectProps(ft, n)
			}
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		n.props = append(n.props, schemaProp{name: name, node: buildSchema(f.Type)})
	}
}

// RepoConfigSchema returns the JSON Schema (draft-07) of .graphlume.yml,
// generated from the RepoConfig struct. Output is deterministic.
func RepoConfigSchema() ([]byte, error) {
	root := buildSchema(reflect.TypeOf(RepoConfig{}))
	doc := schemaJSON(root)
	doc["$schema"] = "http://json-schema.org/draft-07/schema#"
	doc["$id"] = SchemaURL
	doc["title"] = "GraphLume project configuration (.graphlume.yml)"
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func schemaJSON(n *schemaNode) map[string]any {
	switch n.kind {
	case "any":
		return map[string]any{}
	case "array":
		return map[string]any{"type": "array", "items": schemaJSON(n.items)}
	case "object":
		out := map[string]any{"type": "object"}
		if n.free {
			return out
		}
		props := map[string]any{}
		for _, p := range n.props {
			props[p.name] = schemaJSON(p.node)
		}
		out["properties"] = props
		out["additionalProperties"] = false
		return out
	}
	return map[string]any{"type": n.kind}
}

// ConfigIssue is one problem ValidateRepoConfig found in a .graphlume.yml.
type ConfigIssue struct {
	Line    int    `json:"line"`
	Key     string `json:"key"`
	Message string `json:"message"`
}

func (i ConfigIssue) String() string { return fmt.Sprintf("line %d: %s", i.Line, i.Message) }

// ValidateRepoConfig checks a .graphlume.yml against the schema and returns
// every unknown key and wrong-typed value with its line, in document order.
// A document that is not valid YAML comes back as an error.
func ValidateRepoConfig(src []byte) ([]ConfigIssue, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil, nil
	}
	var issues []ConfigIssue
	validateNode(doc.Content[0], buildSchema(reflect.TypeOf(RepoConfig{})), "", &issues)
	sort.SliceStable(issues, func(a, b int) bool { return issues[a].Line < issues[b].Line })
	return issues, nil
}

var nodeKindWord = map[yaml.Kind]string{
	yaml.MappingNode: "a mapping", yaml.SequenceNode: "a list", yaml.ScalarNode: "a scalar",
}

func scalarWord(n *yaml.Node) string {
	switch n.Tag {
	case "!!int", "!!float":
		return "a number"
	case "!!bool":
		return "a boolean"
	case "!!null":
		return "null"
	}
	return "a string"
}

func validateNode(n *yaml.Node, s *schemaNode, path string, out *[]ConfigIssue) {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	if s.kind == "any" {
		return
	}
	bad := func(want string) {
		got := nodeKindWord[n.Kind]
		if n.Kind == yaml.ScalarNode {
			got = scalarWord(n)
		}
		*out = append(*out, ConfigIssue{Line: n.Line, Key: path,
			Message: fmt.Sprintf("%s: got %s, want %s", keyOrRoot(path), got, want)})
	}
	isNull := n.Kind == yaml.ScalarNode && n.Tag == "!!null"
	switch s.kind {
	case "object":
		if isNull {
			return
		}
		if n.Kind != yaml.MappingNode {
			bad("a mapping")
			return
		}
		if s.free {
			return
		}
		known := map[string]*schemaNode{}
		names := make([]string, 0, len(s.props))
		for _, p := range s.props {
			known[p.name] = p.node
			names = append(names, p.name)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			child := join(path, k.Value)
			sub, ok := known[k.Value]
			if !ok {
				*out = append(*out, ConfigIssue{Line: k.Line, Key: child,
					Message: fmt.Sprintf("%s: unknown key (want one of %s)", child, strings.Join(names, ", "))})
				continue
			}
			validateNode(v, sub, child, out)
		}
	case "array":
		if isNull {
			return
		}
		if n.Kind != yaml.SequenceNode {
			bad("a list")
			return
		}
		for i, e := range n.Content {
			validateNode(e, s.items, fmt.Sprintf("%s[%d]", path, i), out)
		}
	case "string":
		if isNull {
			return
		}
		// A bare true, 5 or 1.5 is a boolean or number to YAML; the loader
		// would coerce it, but it is almost always a mistake (an unquoted
		// version or flag), so it is reported.
		if n.Kind != yaml.ScalarNode || n.Tag == "!!bool" || n.Tag == "!!int" || n.Tag == "!!float" {
			bad("a string")
		}
	case "boolean":
		if isNull {
			return
		}
		if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
			bad("true or false")
		}
	case "integer":
		if isNull {
			return
		}
		if n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
			bad("a whole number")
		}
	case "number":
		if isNull {
			return
		}
		if n.Kind != yaml.ScalarNode || (n.Tag != "!!int" && n.Tag != "!!float") {
			bad("a number")
		}
	}
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func keyOrRoot(path string) string {
	if path == "" {
		return "the document"
	}
	return path
}
