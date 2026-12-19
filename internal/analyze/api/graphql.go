package api

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"strings"
	"unicode"

	"github.com/sutrakam/graphlume/pkg/model"
)

// GraphQL.
//
// One HTTP endpoint carries every operation, so the route that matters is the
// root field: a resolver for Query.getUser is a route "QUERY /graphql/getUser"
// whose handler is that resolver, and a client operation selecting getUser is
// a call to the same path, joined by BindClientCalls like any HTTP call.
//
// Routes are read from resolvers, not from the schema: a resolver names the
// function that runs, and the schema does not. Reading both would declare
// every field twice and leave each call ambiguous between the two.
//
// Field names are matched as GraphQL spells them. Python resolvers written in
// snake_case are camel-cased the way Strawberry and Graphene expose them
// (get_user -> getUser), and Go's gqlgen methods lower their first letter
// (GetUser -> getUser).

const (
	FrameworkGraphQL Framework = "graphql"
	ClientGraphQL    Client    = "graphql"
)

func gqlPath(field string) string { return "/graphql/" + field }

var (
	// NestJS: @Query(() => User) / @Mutation('createUser') then the method.
	gqlNameOption    = relazy.New(`\bname\s*:\s*['"](\w+)['"]`)
	gqlNestDecorator = relazy.New(`^\s*@(Query|Mutation|Subscription)\s*\(\s*(?:['"](\w+)['"]|[^)]*\bname\s*:\s*['"](\w+)['"])?`)
	// Spring for GraphQL: @QueryMapping / @MutationMapping("name") / @SubscriptionMapping.
	gqlSpringDecorator = relazy.New(`^\s*@(Query|Mutation|Subscription)Mapping\b(?:\s*\(\s*(?:(?:name|value)\s*=\s*)?"(\w+)")?`)
	// Ariadne: @query.field("getUser") / @mutation.field("x")
	gqlAriadne = relazy.New(`^\s*@(query|mutation|subscription)\.field\s*\(\s*["'](\w+)["']`)
	// gqlgen: func (r *queryResolver) GetUser(ctx ...
	gqlGen = relazy.New(`^\s*func\s*\(\s*\w+\s+\*?(query|mutation|subscription)Resolver\s*\)\s*(\w+)\s*\(`)
	// Strawberry / Graphene: class Query / class Mutation(graphene.ObjectType)
	// The root types, and the mixins they are built from (ReportsMutation, AuditDocsQuery).
	gqlPyRootClass  = relazy.New(`^class\s+\w*?(Query|Mutation|Subscription)\b`)
	gqlPyStrawberry = relazy.New(`^\s*@strawberry\.(field|mutation|subscription)\b`)
	gqlPyResolve    = relazy.New(`^\s*(?:async\s+)?def\s+resolve_(\w+)\s*\(`)
	// Apollo-style resolver maps: Query: { getUser: ..., createUser(parent, args) {...} }
	gqlJSRootMap = relazy.New(`\b(Query|Mutation|Subscription)\s*:\s*\{`)

	jsMethodName = relazy.New(`^\s*(?:(?:public|private|protected|static|async)\s+)*(\w+)\s*\(`)
	javaMethod   = relazy.New(`^\s*(?:(?:public|private|protected|static|final|suspend|fun)\s+)*(?:[\w<>\[\],.?]+\s+)?(\w+)\s*\(`)
	pyDefLine    = relazy.New(`^\s*(?:async\s+)?def\s+(\w+)\s*\(`)
)

func opVerb(kind string) string { return strings.ToUpper(kind) }

// gqlJSIdent is an entry's key or a handler named by reference.
var (
	gqlJSIdent      = relazy.New(`^(?:async\s+)?([A-Za-z_$][\w$]*)\s*`)
	gqlJSHandlerRef = relazy.New(`^[A-Za-z_$][\w$.]*$`)
)

type jsResolverEntry struct {
	kind, field, handler string
	line                 int
}

// jsResolverMapEntries reads Apollo-style resolver maps from the whole
// source: `Query: { a: () => x, b(_, {id}) { ... }, c: resolveC }`, on one
// line or many, standalone or inline in `resolvers: { Query: { ... } }`.
//
// The handler is what the entry runs: a method shorthand's own name (a
// definition in this file), or the function an entry names. An arrow or
// function expression has no name of its own, so its handler is left
// undetermined; naming it after the field bound it to a same-named method
// in another file.
func jsResolverMapEntries(src string) []jsResolverEntry {
	var out []jsResolverEntry
	for _, m := range gqlJSRootMap.FindAllStringSubmatchIndex(src, -1) {
		lineStart := strings.LastIndexByte(src[:m[0]], '\n') + 1
		if inString(src[lineStart:m[1]], m[0]-lineStart) {
			continue
		}
		if enclosingObjectKey(src, m[0]) == "typePolicies" {
			// Apollo Client's cache: `typePolicies: { Query: { fields: ... } }`
			// configures how the client caches a type, it resolves nothing.
			continue
		}
		kind := src[m[2]:m[3]]
		body := src[m[1]:] // just after the map's '{'
		depth, start := 1, 0
		var quote byte
		entry := func(text string, off int) {
			t := strings.TrimSpace(text)
			lead := len(text) - len(strings.TrimLeft(text, " \t\r\n"))
			im := gqlJSIdent.FindStringSubmatch(t)
			if im == nil || jsNotADecl[im[1]] {
				return
			}
			field := im[1]
			rest := strings.TrimSpace(t[len(im[0]):])
			handler := ""
			switch {
			case strings.HasPrefix(rest, "("):
				handler = field // method shorthand: field(parent, args) { ... }
			case strings.HasPrefix(rest, ":"):
				v := strings.TrimSpace(rest[1:])
				if vm := gqlJSHandlerRef.FindString(v); vm != "" && v != "async" && v != "function" {
					handler = lastIdent(vm)
				}
			default:
				return
			}
			line := strings.Count(src[:m[1]+off+lead], "\n") + 1
			out = append(out, jsResolverEntry{kind: kind, field: field, handler: handler, line: line})
		}
		for i := 0; i < len(body) && depth > 0; i++ {
			c := body[i]
			if quote != 0 {
				switch c {
				case '\\':
					i++
				case quote:
					quote = 0
				}
				continue
			}
			switch c {
			case '"', '\'', '`':
				quote = c
			case '/':
				if i+1 < len(body) && body[i+1] == '/' {
					if nl := strings.IndexByte(body[i:], '\n'); nl >= 0 {
						i += nl
					} else {
						i = len(body)
					}
				}
			case '{', '(', '[':
				depth++
			case '}', ')', ']':
				depth--
				if depth == 0 {
					entry(body[start:i], start)
				}
			case ',':
				if depth == 1 {
					entry(body[start:i], start)
					start = i + 1
				}
			}
		}
	}
	return out
}

// extractGraphQLResolvers reads resolver routes in any supported language.
func extractGraphQLResolvers(lang string, lines []string) []Route {
	var out []Route
	add := func(kind, field, handler string, line int) {
		if field == "" {
			return
		}
		out = append(out, Route{
			Method: opVerb(kind), Path: gqlPath(field), Handler: handler,
			Framework: FrameworkGraphQL, Line: line, Confidence: model.ConfidenceHigh,
		})
	}
	nextName := func(re *relazy.Regexp, from int) (string, int) {
		// A decorator's arguments can run over many lines.
		for j := from; j < len(lines) && j <= from+20; j++ {
			if strings.HasPrefix(strings.TrimSpace(lines[j]), "@") {
				continue
			}
			if m := re.FindStringSubmatch(lines[j]); m != nil {
				return m[1], j + 1
			}
		}
		return "", 0
	}

	switch lang {
	case "js":
		for i, line := range lines {
			if m := gqlNestDecorator.FindStringSubmatch(line); m != nil {
				// `@Query(() => String) getCat()`: the method can follow the
				// decorator on its own line.
				name, at := "", 0
				if at0 := strings.IndexByte(line, '@'); at0 >= 0 {
					deco := balancedSegment(line[at0:])
					if nm := jsMethodName.FindStringSubmatch(line[at0+len(deco):]); nm != nil && !jsNotADecl[nm[1]] {
						name, at = nm[1], i+1
					}
				}
				if name == "" {
					name, at = nextName(jsMethodName, i+1)
				}
				opt := ""
				if n := gqlNameOption.FindStringSubmatch(line); n != nil {
					opt = n[1]
				}
				field := firstNonEmpty(m[2], m[3], opt, name)
				add(m[1], field, name, at)
			}
		}
		for _, e := range jsResolverMapEntries(strings.Join(lines, "\n")) {
			add(e.kind, e.field, e.handler, e.line)
		}
	case "java":
		for i, line := range lines {
			if m := gqlSpringDecorator.FindStringSubmatch(line); m != nil {
				name, at := nextName(javaMethod, i+1)
				add(m[1], firstNonEmpty(m[2], name), name, at)
			}
		}
	case "python":
		root, rootIndent := "", -1
		for i, line := range lines {
			indent := len(line) - len(strings.TrimLeft(line, " \t"))
			if strings.TrimSpace(line) != "" && indent <= rootIndent {
				root, rootIndent = "", -1
			}
			if m := gqlPyRootClass.FindStringSubmatch(line); m != nil {
				root, rootIndent = m[1], indent
				continue
			}
			if m := gqlAriadne.FindStringSubmatch(line); m != nil {
				name, at := nextName(pyDefLine, i+1)
				add(m[1], m[2], name, at)
				continue
			}
			if root == "" {
				continue
			}
			if m := gqlPyStrawberry.FindStringSubmatch(line); m != nil {
				kind := root
				switch m[1] {
				case "mutation":
					kind = "Mutation" // the decorator says so, whatever the class is called
				case "subscription":
					kind = "Subscription"
				}
				if name, at := nextName(pyDefLine, i+1); name != "" {
					add(kind, camel(name), name, at)
				}
				continue
			}
			if m := gqlPyResolve.FindStringSubmatch(line); m != nil {
				add(root, camel(m[1]), "resolve_"+m[1], i+1)
			}
		}
	case "go":
		for i, line := range lines {
			if m := gqlGen.FindStringSubmatch(line); m != nil {
				add(m[1], lowerFirst(m[2]), m[2], i+1)
			}
		}
	}
	return out
}

var (
	// gql`...`, graphql(`...`), gql(""" ... """), and plain strings holding
	// an operation: the keyword, an optional name and variables, then `{`.
	gqlOperation = relazy.New(`(?s)\b(query|mutation|subscription)\b\s*(\w+)?\s*(\([^)]*\))?\s*\{`)
	gqlFieldName = relazy.New(`^\s*(?:\w+\s*:\s*)?([A-Za-z_]\w*)`)
)

// extractGraphQLOperations reads the root fields each client operation
// selects. It looks only inside text that is plainly GraphQL — a gql/graphql
// tag or call, or a .graphql/.gql file — so a SQL `query {` or an unrelated
// `mutation` word in code is not read as one.
func extractGraphQLOperations(lang string, src string) []Call {
	var regions []struct {
		text   string
		offset int
	}
	if lang == "graphql" {
		regions = append(regions, struct {
			text   string
			offset int
		}{src, 0})
	} else {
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
				regions = append(regions, struct {
					text   string
					offset int
				}{src[start : start+end], start})
				from = start + end
			}
		}
	}
	var out []Call
	for _, r := range regions {
		for _, m := range gqlOperation.FindAllStringSubmatchIndex(r.text, -1) {
			kind := r.text[m[2]:m[3]]
			body := r.text[m[1]:]
			for _, f := range rootFields(body) {
				line := 1 + strings.Count(src[:r.offset+m[0]], "\n")
				c := newCall(opVerb(kind), gqlPath(f), false, ClientGraphQL, line)
				out = append(out, c)
			}
		}
	}
	return out
}

// rootFields reads the field names at depth one of a selection set that has
// just been opened.
func rootFields(body string) []string {
	var out []string
	depth, paren := 1, 0
	expectField := true
	for i := 0; i < len(body) && depth > 0; i++ {
		c := body[i]
		switch {
		case c == '(':
			paren++
		case c == ')':
			paren--
		case paren > 0:
		case c == '{':
			depth++
			expectField = false
		case c == '}':
			depth--
			expectField = depth == 1
		case c == '#':
			for i < len(body) && body[i] != '\n' {
				i++
			}
		case depth == 1 && expectField && (unicode.IsLetter(rune(c)) || c == '_'):
			if m := gqlFieldName.FindStringSubmatch(body[i:]); m != nil {
				if m[1] != "fragment" && m[1] != "on" && !strings.HasPrefix(body[i:], "...") {
					out = append(out, m[1])
				}
				i += len(m[0]) - 1
				expectField = false
			}
		case depth == 1 && (c == '\n' || c == ',' || c == ' '):
			// A field ends at white space once its arguments and selection
			// have closed; the next identifier at this depth is a new field.
			if !expectField && i+1 < len(body) {
				rest := strings.TrimLeft(body[i:], " \t\r\n,")
				if rest != "" && rest[0] != '{' && rest[0] != '(' && rest[0] != '@' {
					expectField = true
				}
			}
		}
	}
	return out
}

func closingQuoteOrParen(s string) int {
	if strings.HasPrefix(strings.TrimSpace(s), `"""`) || strings.HasPrefix(s, "\n") {
		if i := strings.Index(s, `"""`); i >= 0 {
			if j := strings.Index(s[i+3:], `"""`); j >= 0 {
				return i + 3 + j
			}
		}
	}
	depth := 1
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

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func camel(snake string) string {
	parts := strings.Split(snake, "_")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// enclosingObjectKey is the property name whose object literal holds offset
// at: `typePolicies` for a Query written inside `typePolicies: { ... }`, ""
// when the innermost brace is not a property's value. Braces in strings and
// comments are not told apart; a stray one only makes the answer "".
func enclosingObjectKey(src string, at int) string {
	depth := 0
	for i := at - 1; i >= 0; i-- {
		switch src[i] {
		case '}':
			depth++
		case '{':
			if depth > 0 {
				depth--
				continue
			}
			k := strings.TrimRight(src[:i], " \t\r\n")
			if !strings.HasSuffix(k, ":") {
				return ""
			}
			k = strings.TrimRight(strings.TrimSuffix(k, ":"), " \t\r\n")
			k = strings.Trim(k[max(0, len(k)-64):], "'\"")
			return lastPathIdent(k)
		}
	}
	return ""
}
