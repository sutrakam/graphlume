package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// # Schema fields
//
// Routes are a schema's root fields, read from the resolvers. The other fields
// a schema declares (Launch.isBooked, User.trips) are where a reader looks
// first ("where is Launch.isBooked declared"), and so are the root fields'
// own declarations. SchemaFields reads each field of a `type`, `interface`,
// `input` or `extend type` in SDL written in a gql`...`/graphql`...` template
// or call in JS or TS; a .graphql file is the GraphQL parser's. A resolver of the same
// Type.field, wherever it is written, is joined to it after the whole run is
// read (pipeline/graphqlfields.go).

// SchemaFieldDoc marks a symbol as a field a GraphQL schema declares.
const SchemaFieldDoc = "GraphQL schema field"

// SchemaField is one field a GraphQL schema declares.
type SchemaField struct {
	Type  string
	Field string
	// Returns is the field's type as written (`[Launch]!`).
	Returns string
	Line    int
}

var (
	sdlTypeHead = relazy.New(`(?m)^[ \t]*(?:extend[ \t]+)?(?:type|interface|input)[ \t]+([A-Za-z_]\w*)[^{\n]*\{`)
	sdlIdent    = relazy.New(`^[A-Za-z_]\w*`)
)

// SchemaFields returns the fields the SDL of one file declares.
func SchemaFields(path string, src []byte) []SchemaField {
	// A .graphql file's types are definitions of the GraphQL parser, and the
	// type names its fields use are references made by the type: a field
	// symbol there would take them from it (parse/lang_graphql.go).
	lang := languageOf(path)
	if lang != "js" {
		return nil
	}
	s := string(src)
	var out []SchemaField
	for _, r := range gqlRegions(lang, s) {
		out = append(out, sdlFields(s, r.text, r.offset)...)
	}
	return out
}

type gqlRegion struct {
	text   string
	offset int
}

// gqlRegions is the text that is plainly GraphQL: a whole GraphQL document,
// or the body of a gql/graphql tag or call.
func gqlRegions(lang, src string) []gqlRegion {
	if lang == "graphql" {
		return []gqlRegion{{src, 0}}
	}
	var regions []gqlRegion
	for _, tag := range []string{"gql`", "graphql`", "gql(", "graphql(", "gql(\"\"\"", "GraphQLRequest(", "Document("} {
		for from := 0; ; {
			i := strings.Index(src[from:], tag)
			if i < 0 {
				break
			}
			start := from + i + len(tag)
			end := strings.IndexAny(src[start:], "`")
			if strings.HasSuffix(tag, "(") || strings.HasSuffix(tag, `"""`) {
				end = closingQuoteOrParen(src[start:])
			}
			if end < 0 {
				break
			}
			regions = append(regions, gqlRegion{src[start : start+end], start})
			from = start + end
		}
	}
	return regions
}

// sdlFields reads the fields of each type in one SDL region.
func sdlFields(src, text string, offset int) []SchemaField {
	var out []SchemaField
	for _, m := range sdlTypeHead.FindAllStringSubmatchIndex(text, -1) {
		typ := text[m[2]:m[3]]
		body := text[m[1]:]
		depth, paren := 1, 0
		expect := true
		for i := 0; i < len(body) && depth > 0; i++ {
			c := body[i]
			switch {
			case strings.HasPrefix(body[i:], `"""`):
				if j := strings.Index(body[i+3:], `"""`); j >= 0 {
					i += j + 5
				} else {
					i = len(body)
				}
				continue
			case c == '"':
				if j := strings.IndexByte(body[i+1:], '"'); j >= 0 {
					i += j + 1
				}
				continue
			case c == '#':
				if j := strings.IndexByte(body[i:], '\n'); j >= 0 {
					i += j - 1
				} else {
					i = len(body)
				}
				continue
			case c == '(':
				paren++
			case c == ')':
				paren--
			case c == '{':
				depth++
			case c == '}':
				depth--
			case c == '\n' || c == ',':
				if paren == 0 && depth == 1 {
					expect = true
				}
			case paren == 0 && depth == 1 && expect && (c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'):
				name := sdlIdent.FindString(body[i:])
				rest := strings.TrimLeft(body[i+len(name):], " \t")
				if strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, ":") {
					ret := ""
					if k := strings.IndexByte(rest, ':'); k >= 0 && !strings.HasPrefix(rest, "(") {
						ret = fieldType(rest[k+1:])
					} else if p := closingParen(rest); p >= 0 {
						if after := strings.TrimLeft(rest[p+1:], " \t\n"); strings.HasPrefix(after, ":") {
							ret = fieldType(after[1:])
						}
					}
					line := strings.Count(src[:offset+m[1]+i], "\n") + 1
					out = append(out, SchemaField{Type: typ, Field: name, Returns: ret, Line: line})
				}
				expect = false
				i += len(name) - 1
			}
		}
	}
	return out
}

// fieldType is a field's type as written, up to the end of its line, a
// directive, a comment or the end of the type.
func fieldType(s string) string {
	s = strings.TrimLeft(s, " \t")
	end := strings.IndexAny(s, "\n,@#{}")
	if end < 0 {
		end = len(s)
	}
	return strings.TrimSpace(s[:end])
}

func closingParen(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
