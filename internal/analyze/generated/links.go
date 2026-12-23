package generated

import (
	"regexp"
	"strings"
)

// LinkKind is the relationship a Link records: the generated symbol was
// produced from the source declaration.
const LinkKind = "GENERATED_FROM"

// Link ties one generated symbol to the source declaration it came from.
type Link struct {
	Kind          string // always LinkKind
	Source        string // "GetUser" (sqlc query), "User" (message), "UserService.GetUser" (rpc)
	SourceKind    string // "sqlc_query", "proto_message" or "proto_rpc"
	SourceLine    int    // 1-based line in the source file
	Generated     string // generated type or method name
	GeneratedKind string // "type" or "method"
}

var (
	sqlcName  = regexp.MustCompile(`^\s*--\s*name:\s*(\w+)\s+:(one|many|exec|execrows|execresult|execlastid|batchexec|batchone|batchmany|copyfrom)\b`)
	goMethod  = regexp.MustCompile(`(?m)^func\s+\([^)]*\)\s+(\w+)\s*[\[(]`)
	goType    = regexp.MustCompile(`(?m)^type\s+(\w+)\s`)
	goIface   = regexp.MustCompile(`(?m)^\s+(\w+)\(`)
	protoDecl = regexp.MustCompile(`^\s*(message|service|enum)\s+(\w+)\s*\{?`)
	protoRPC  = regexp.MustCompile(`^\s*rpc\s+(\w+)\s*\(`)
)

// goNames reads the type and method names a generated Go file declares.
func goNames(goSrc []byte) (types, methods map[string]bool) {
	types, methods = map[string]bool{}, map[string]bool{}
	s := string(goSrc)
	for _, m := range goType.FindAllStringSubmatch(s, -1) {
		types[m[1]] = true
	}
	for _, m := range goMethod.FindAllStringSubmatch(s, -1) {
		methods[m[1]] = true
	}
	// Interface members, e.g. the generated client of a service.
	inIface := false
	for _, line := range strings.Split(s, "\n") {
		switch {
		case strings.HasPrefix(line, "type ") && strings.HasSuffix(strings.TrimSpace(line), "interface {"):
			inIface = true
		case inIface && strings.HasPrefix(line, "}"):
			inIface = false
		case inIface:
			if m := goIface.FindStringSubmatch(line); m != nil {
				methods[m[1]] = true
			}
		}
	}
	return types, methods
}

// SqlcLinks maps each "-- name: X :one" query of a sqlc query file to the
// generated Go method X. A query with no such method yields no link.
func SqlcLinks(querySQL, goSrc []byte) []Link {
	_, methods := goNames(goSrc)
	var out []Link
	for i, line := range strings.Split(string(querySQL), "\n") {
		m := sqlcName.FindStringSubmatch(line)
		if m == nil || !methods[m[1]] {
			continue
		}
		out = append(out, Link{Kind: LinkKind, Source: m[1], SourceKind: "sqlc_query",
			SourceLine: i + 1, Generated: m[1], GeneratedKind: "method"})
	}
	return out
}

// ProtoLinks maps proto messages to the generated Go types and rpcs to the
// generated Go methods. Nested messages are named Outer_Inner in Go.
func ProtoLinks(protoSrc, goSrc []byte) []Link {
	types, methods := goNames(goSrc)
	var out []Link
	var stack []string // names of open message/service/enum blocks
	var kinds []string
	for i, line := range strings.Split(string(protoSrc), "\n") {
		if j := strings.Index(line, "//"); j >= 0 {
			line = line[:j]
		}
		firstName, firstKind := "", "block"
		if m := protoDecl.FindStringSubmatch(line); m != nil && strings.Contains(line, "{") {
			firstName, firstKind = m[2], m[1]
		} else if m := protoRPC.FindStringSubmatch(line); m != nil && len(stack) > 0 && kinds[len(kinds)-1] == "service" {
			if methods[m[1]] {
				out = append(out, Link{Kind: LinkKind, Source: stack[len(stack)-1] + "." + m[1], SourceKind: "proto_rpc",
					SourceLine: i + 1, Generated: m[1], GeneratedKind: "method"})
			}
			firstName, firstKind = m[1], "rpc"
		}
		// Every brace opens or closes a frame, so option blocks and rpc
		// bodies never pop the enclosing message or service.
		first := true
		for _, c := range line {
			switch c {
			case '{':
				name, kind := "", "block"
				if first {
					name, kind = firstName, firstKind
					first = false
				}
				stack = append(stack, name)
				kinds = append(kinds, kind)
				if kind == "message" {
					if g := goTypeName(stack, kinds); types[g] {
						out = append(out, Link{Kind: LinkKind, Source: protoSource(stack, kinds), SourceKind: "proto_message",
							SourceLine: i + 1, Generated: g, GeneratedKind: "type"})
					}
				}
			case '}':
				if len(stack) > 0 {
					stack, kinds = stack[:len(stack)-1], kinds[:len(kinds)-1]
				}
			}
		}
	}
	return out
}

func goTypeName(stack, kinds []string) string {
	var parts []string
	for i, n := range stack {
		if kinds[i] == "message" {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, "_")
}

func protoSource(stack, kinds []string) string {
	var parts []string
	for i, n := range stack {
		if kinds[i] == "message" {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, ".")
}
