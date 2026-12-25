package registry

import (
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// formatScopes writes the parts of a file an import holds in as
// file_imports.scopes keeps them: "12:4-20:0", joined by spaces, each a start
// and an end as line:column. "" is the whole file.
func formatScopes(scopes []model.Range) string {
	if len(scopes) == 0 {
		return ""
	}
	b := make([]byte, 0, 16*len(scopes))
	pos := func(p model.Position) {
		b = strconv.AppendInt(b, int64(p.Line), 10)
		b = append(b, ':')
		b = strconv.AppendInt(b, int64(p.Col), 10)
	}
	for i, r := range scopes {
		if i > 0 {
			b = append(b, ' ')
		}
		pos(r.Start)
		b = append(b, '-')
		pos(r.End)
	}
	return string(b)
}

// parseScopes reads what formatScopes wrote. A part it cannot read leaves the
// import holding in the whole file, which is what a row without scopes says.
func parseScopes(s string) []model.Range {
	if s == "" {
		return nil
	}
	pos := func(s string) (model.Position, bool) {
		line, col, ok := strings.Cut(s, ":")
		l, err1 := strconv.Atoi(line)
		c, err2 := strconv.Atoi(col)
		return model.Position{Line: l, Col: c}, ok && err1 == nil && err2 == nil
	}
	parts := strings.Fields(s)
	out := make([]model.Range, 0, len(parts))
	for _, part := range parts {
		from, to, ok := strings.Cut(part, "-")
		start, ok1 := pos(from)
		end, ok2 := pos(to)
		if !ok || !ok1 || !ok2 {
			return nil
		}
		out = append(out, model.Range{Start: start, End: end})
	}
	return out
}
