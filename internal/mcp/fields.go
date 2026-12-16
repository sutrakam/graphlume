package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

type fieldsKey struct{}

// fieldsArg is embedded in list and read tool arguments so standalone tools
// in minimal, standard, and full profiles support field projection too.
type fieldsArg struct {
	Fields []string `json:"fields,omitempty" jsonschema:"Project only these item fields (e.g. symbol, path, line, why, excerpt)."`
}

func withFieldsArg(ctx context.Context, arg fieldsArg) (context.Context, error) {
	if len(arg.Fields) == 0 {
		return ctx, nil
	}
	parsed, err := parseFields(arg.Fields)
	if err != nil {
		return ctx, err
	}
	return withFields(ctx, parsed), nil
}

// validFieldAliases maps caller-facing field names (including common aliases)
// to canonical Item field keys.
var validFieldAliases = map[string]string{
	"kind":           "kind",
	"name":           "name",
	"symbol":         "name",
	"fqn":            "fqn",
	"path":           "path",
	"file":           "path",
	"line":           "line",
	"evidence":       "evidence",
	"confidence":     "confidence",
	"source":         "source",
	"why":            "why",
	"excerpt":        "excerpt",
	"discovery_mode": "discovery_mode",
	"note_state":     "note_state",
}

// withFields attaches a normalized field projection list to ctx.
func withFields(ctx context.Context, fields []string) context.Context {
	if len(fields) == 0 {
		return ctx
	}
	return context.WithValue(ctx, fieldsKey{}, slices.Clone(fields))
}

func fieldsFrom(ctx context.Context) []string {
	f, _ := ctx.Value(fieldsKey{}).([]string)
	return f
}

// parseFields normalizes and validates a caller's fields projection list.
// Comma-separated entries within a single string are also split for convenience.
func parseFields(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out []string
	seen := make(map[string]bool, len(raw))
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			key := strings.ToLower(strings.TrimSpace(part))
			if key == "" {
				continue
			}
			canon, ok := validFieldAliases[key]
			if !ok {
				return nil, fmt.Errorf("unknown field %q (valid: kind, name/symbol, fqn, path/file, line, evidence, confidence, source, why, excerpt)", key)
			}
			if canon == "evidence" {
				for _, sub := range []string{"path", "line"} {
					if !seen[sub] {
						seen[sub] = true
						out = append(out, sub)
					}
				}
				continue
			}
			if !seen[canon] {
				seen[canon] = true
				out = append(out, canon)
			}
		}
	}
	return out, nil
}

// applyFields strips unrequested fields from every Item in r when fields is non-empty.
func (r *Response) applyFields(fields []string) {
	if len(fields) == 0 || len(r.Items) == 0 {
		return
	}
	want := make(map[string]bool, len(fields))
	for _, f := range fields {
		want[f] = true
	}
	for i := range r.Items {
		it := &r.Items[i]
		if !want["kind"] {
			it.Kind = ""
		}
		if !want["name"] {
			it.Name = ""
		}
		if !want["fqn"] {
			it.FQN = ""
		}
		if !want["path"] {
			it.Path = ""
		}
		if !want["line"] {
			it.Line = 0
			it.EndLine = 0
		}
		if !want["confidence"] {
			it.Confidence = ""
		}
		if !want["source"] {
			it.Source = ""
		}
		if !want["why"] {
			it.Why = ""
		}
		if !want["excerpt"] {
			it.Excerpt = ""
		}
		if !want["discovery_mode"] {
			it.DiscoveryMode = ""
		}
		if !want["note_state"] {
			it.NoteState = ""
		}
	}
}
