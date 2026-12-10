package api

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// ---------------------------------------------------------------- tRPC
//
// A tRPC router is an object of procedures: `name: publicProcedure....query(`
// or `.mutation(`, with sub-routers nested as `name: router({ ... })`. Each
// procedure is an endpoint named by its dotted path. The mount point lives in
// the server adapter in another file, so the path uses tRPC's conventional
// "/trpc/" prefix and the confidence is medium. A file with no tRPC import or
// factory is not read: `router({...})` alone proves nothing.

var (
	trpcProof     = relazy.New(`@trpc/|\binitTRPC\b|\bcreateTRPCRouter\b`)
	trpcRouterKey = relazy.New(`^(\w+)\s*:\s*(?:[\w.]*\.)?(?:router|createTRPCRouter)\s*\(\s*\{`)
	trpcRouterTop = relazy.New(`=\s*(?:[\w.]*\.)?(?:router|createTRPCRouter)\s*\(\s*\{`)
	trpcProcKey   = relazy.New(`^(\w+)\s*:\s*[\w.]*(?:[pP]rocedure)\b`)
	trpcVerb      = relazy.New(`\.\s*(query|mutation|subscription)\s*\(`)
)

type trpcFrame struct {
	name  string
	depth int
}

func trpcBraceDelta(s string) int {
	n := 0
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == '\\' {
				i++
			} else if c == q {
				q = 0
			}
		case c == '"' || c == '\'' || c == '`':
			q = c
		case c == '{':
			n++
		case c == '}':
			n--
		}
	}
	return n
}

func extractTRPC(lines []string) []Route {
	proven := false
	for _, l := range lines {
		if trpcProof.MatchString(l) {
			proven = true
			break
		}
	}
	if !proven {
		return nil
	}
	var out []Route
	var stack []trpcFrame
	depth := 0
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "//") {
			continue
		}
		after := depth + trpcBraceDelta(t)
		switch {
		case trpcRouterKey.MatchString(t):
			stack = append(stack, trpcFrame{trpcRouterKey.FindStringSubmatch(t)[1], depth + 1})
		case trpcRouterTop.MatchString(t):
			stack = append(stack, trpcFrame{"", depth + 1})
		case len(stack) > 0 && trpcProcKey.MatchString(t):
			name := trpcProcKey.FindStringSubmatch(t)[1]
			verb := ""
			for j := i; j < len(lines) && j < i+25; j++ {
				if j > i {
					nt := strings.TrimSpace(lines[j])
					if trpcProcKey.MatchString(nt) || trpcRouterKey.MatchString(nt) {
						break
					}
				}
				if m := trpcVerb.FindStringSubmatch(lines[j]); m != nil {
					verb = m[1]
					break
				}
			}
			method := map[string]string{"query": "GET", "mutation": "POST"}[verb]
			if method == "" {
				break
			}
			var path []string
			for _, f := range stack {
				if f.name != "" {
					path = append(path, f.name)
				}
			}
			path = append(path, name)
			out = append(out, Route{Method: method, Path: "/trpc/" + strings.Join(path, "."), Handler: name,
				Framework: FrameworkTRPC, Line: i + 1, Confidence: model.ConfidenceMedium})
		}
		depth = after
		for len(stack) > 0 && depth < stack[len(stack)-1].depth {
			stack = stack[:len(stack)-1]
		}
	}
	return out
}
