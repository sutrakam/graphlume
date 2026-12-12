// Package openapi reads an OpenAPI or Swagger description and reports the
// operations it declares: each path, method and operationId becomes a route
// whose evidence is the spec (Source "spec"), and operationIds are the key a
// generated client is bound to the server handler that serves it.
//
// It reads text only: the caller hands over the bytes of a file it already
// read through the bounded reader, and nothing here opens a path.
package openapi

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Source names the evidence of a route read from a spec.
const Source = "spec"

// MaxBytes bounds the spec a caller should hand over; a larger one is refused.
const MaxBytes = 8 << 20

// MaxOperations bounds how many operations one spec contributes.
const MaxOperations = 20000

// Operation is one declared endpoint.
type Operation struct {
	// Method is the uppercased HTTP verb.
	Method string
	// Path is the path template as written, e.g. /users/{id}.
	Path string
	// OperationID is the spec's operationId, empty when none is declared.
	OperationID string
	// Line is the 1-based line the operation's verb key is on.
	Line int
	// EndLine is the last line of the operation's block.
	EndLine int
	// Base is the path prefix the whole spec declares (Swagger basePath, or
	// the path of the first OpenAPI server URL), without a trailing slash. A
	// server answers the operation at Base+Path.
	Base string
	// Schemas are the named schemas the operation's request and responses
	// refer to, in file order.
	Schemas []Schema
	// Source is always "spec".
	Source string
	// Confidence is high: a spec states the endpoint outright. It says nothing
	// about whether a server implements it.
	Confidence model.Confidence
}

var verbs = map[string]bool{"get": true, "put": true, "post": true, "delete": true,
	"options": true, "head": true, "patch": true, "trace": true}

// IsSpecFile reports whether a repo-relative path names a spec by convention:
// openapi.{yaml,yml,json} or swagger.{yaml,yml,json}, in any directory.
func IsSpecFile(p string) bool {
	base := strings.ToLower(path.Base(strings.ReplaceAll(p, "\\", "/")))
	for _, stem := range []string{"openapi", "swagger"} {
		for _, ext := range []string{".yaml", ".yml", ".json"} {
			if base == stem+ext {
				return true
			}
		}
	}
	return false
}

// Parse reads a spec in YAML or JSON and returns its operations ordered by
// path then verb. A document that is not an OpenAPI or Swagger description
// (no top-level "openapi" or "swagger" key) is an error, so a stray file named
// openapi.json that holds something else yields no routes.
func Parse(data []byte) (ops []Operation, err error) {
	// yaml.v3 can panic on malformed input; a hostile or truncated spec in a
	// repository must not take the indexer down.
	defer func() {
		if r := recover(); r != nil {
			ops, err = nil, fmt.Errorf("openapi: malformed spec: %v", r)
		}
	}()
	if len(data) > MaxBytes {
		return nil, errors.New("openapi: spec too large")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("openapi: not a mapping document")
	}
	root := doc.Content[0]
	if value(root, "openapi") == nil && value(root, "swagger") == nil {
		return nil, errors.New("openapi: no openapi or swagger version key")
	}
	base := basePath(root)
	paths := value(root, "paths")
	if paths == nil || paths.Kind != yaml.MappingNode {
		return nil, nil
	}
	var out []Operation
	for i := 0; i+1 < len(paths.Content); i += 2 {
		p := paths.Content[i].Value
		item := paths.Content[i+1]
		if item.Kind != yaml.MappingNode || !strings.HasPrefix(p, "/") {
			continue
		}
		for j := 0; j+1 < len(item.Content); j += 2 {
			k := item.Content[j]
			v := item.Content[j+1]
			if !verbs[strings.ToLower(k.Value)] || v.Kind != yaml.MappingNode {
				continue
			}
			op := Operation{Method: strings.ToUpper(k.Value), Path: p, Line: k.Line,
				EndLine: lastLine(v, k.Line), Base: base, Schemas: schemasOf(v),
				Source: Source, Confidence: model.ConfidenceHigh}
			if id := value(v, "operationId"); id != nil && id.Kind == yaml.ScalarNode {
				op.OperationID = id.Value
			}
			out = append(out, op)
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Path != out[b].Path {
			return out[a].Path < out[b].Path
		}
		return out[a].Method < out[b].Method
	})
	// Cap after sorting so the survivors are the first by path and verb, not
	// by file order.
	if len(out) > MaxOperations {
		out = out[:MaxOperations]
	}
	return out, nil
}

func value(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// Ref is a symbol a caller found in the code: ID is the caller's own handle
// for it (a symbol id or qualified name), Name the identifier it is declared
// under.
type Ref struct {
	ID   string
	Name string
}

// Binding ties a generated client method to the server handler that serves
// the same operation.
type Binding struct {
	OperationID string
	Operation   Operation
	Client      Ref
	Handler     Ref
}

// NormalizeName folds an identifier so the spellings generators produce from
// one operationId compare equal: getUser, GetUser, get_user and get-user.
func NormalizeName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Bind pairs, for every operation that has an operationId, the client method
// and the server handler whose names match it. An operation is bound only when
// exactly one client and exactly one handler match: two handlers named like
// one operationId say nothing about which serves it, so it is left unbound.
// Bindings are ordered by path then verb.
func Bind(ops []Operation, clients, handlers []Ref) []Binding {
	byName := func(refs []Ref) map[string][]Ref {
		m := map[string][]Ref{}
		for _, r := range refs {
			if n := NormalizeName(r.Name); n != "" {
				m[n] = append(m[n], r)
			}
		}
		return m
	}
	cm, hm := byName(clients), byName(handlers)
	var out []Binding
	for _, op := range ops {
		n := NormalizeName(op.OperationID)
		if n == "" {
			continue
		}
		c, h := cm[n], hm[n]
		if len(c) != 1 || len(h) != 1 {
			continue
		}
		out = append(out, Binding{OperationID: op.OperationID, Operation: op, Client: c[0], Handler: h[0]})
	}
	return out
}
