package multirepo

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// PayloadTypeSource is an optional capability of a [MemberSource]: the names of
// the request and response types a call sends or a route accepts. A source
// that does not implement it simply yields no payload evidence, so every
// cross-language link then stays at the confidence route and method alone
// support.
//
// Both maps hold declared type names (`CreateOrderRequest`), keyed by the
// staged call id and by the endpoint symbol id respectively.
type PayloadTypeSource interface {
	CallPayloadTypes(ctx context.Context, runID int64) (map[int64][]string, error)
	EndpointPayloadTypes(ctx context.Context, runID int64) (map[int64][]string, error)
}

// CrossLanguageLink is one call that reaches exactly one route written in another
// language, with the evidence that decided how far to trust it.
type CrossLanguageLink struct {
	Call  ContractCall  `json:"call"`
	Route ContractRoute `json:"route"`
	// CallLanguage and RouteLanguage are the source families the two files are
	// written in ("typescript", "go", "java", "python").
	CallLanguage  string `json:"call_language"`
	RouteLanguage string `json:"route_language"`
	// Confidence is `high` only when route, method and payload type names all
	// match. Never `exact`: this is text matching across two repositories.
	Confidence model.Confidence `json:"confidence"`
	// Heuristic is true unless the compiler proved the link, which it never
	// does across a language boundary; it is always true here.
	Heuristic bool `json:"heuristic"`
	// Evidence lists what matched, one entry per fact.
	Evidence []string `json:"evidence"`
}

// fileLanguage names the source family of a file by extension, "" when the
// extension is not one this comparison reasons about.
func fileLanguage(file string) string {
	switch strings.ToLower(path.Ext(file)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte", ".astro":
		return "typescript"
	case ".go":
		return "go"
	case ".java", ".kt", ".kts":
		return "java"
	case ".py":
		return "python"
	}
	return ""
}

// normType reduces a type name to what is comparable across languages: the
// last segment of any qualifier, without generics, array marks or pointer
// sigils, case folded.
func normType(t string) string {
	t = strings.TrimSpace(t)
	if i := strings.IndexAny(t, "<["); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimLeft(t, "*&")
	if i := strings.LastIndexAny(t, "./:"); i >= 0 {
		t = t[i+1:]
	}
	return strings.ToLower(t)
}

// sharedTypes returns the type names (as written on the call side) that both
// sides declare.
func sharedTypes(callTypes, routeTypes []string) []string {
	have := map[string]bool{}
	for _, t := range routeTypes {
		if n := normType(t); n != "" {
			have[n] = true
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, t := range callTypes {
		n := normType(t)
		if n != "" && have[n] && !seen[n] {
			seen[n] = true
			out = append(out, strings.TrimSpace(t))
		}
	}
	sort.Strings(out)
	return out
}

// linkFor grades one matched call against the single route it reached. It
// returns false when the pair is not cross-language, or either language is not
// one this comparison names.
func linkFor(member string, c callRow, rt routeCandidate, callTypes, routeTypes []string) (CrossLanguageLink, bool) {
	cl, rl := fileLanguage(c.FilePath), fileLanguage(rt.endpoint.FilePath)
	if cl == "" || rl == "" || cl == rl {
		return CrossLanguageLink{}, false
	}
	l := CrossLanguageLink{
		Call: contractCall(member, c), Route: contractRoute(rt),
		CallLanguage: cl, RouteLanguage: rl, Heuristic: true,
		Evidence: []string{fmt.Sprintf("route: %q matches %q", c.Path, rt.endpoint.Signature)},
	}
	methodOK := canonMethod(c.Method) != "" && canonMethod(c.Method) == rt.method
	if methodOK {
		l.Evidence = append(l.Evidence, "method: "+strings.ToUpper(rt.method)+" on both sides")
	}
	shared := sharedTypes(callTypes, routeTypes)
	for _, t := range shared {
		l.Evidence = append(l.Evidence, "payload type: "+t+" on both sides")
	}
	switch {
	case methodOK && len(shared) > 0 && !c.Dynamic:
		l.Confidence = model.ConfidenceHigh
	case methodOK && !c.Dynamic:
		l.Confidence = model.ConfidenceMedium
	default:
		l.Confidence = model.ConfidenceLow
	}
	return l, true
}

// loadPayloadTypes reads the optional payload evidence of one member.
func loadPayloadTypes(ctx context.Context, m Member) (calls, endpoints map[int64][]string, err error) {
	src, ok := m.Source.(PayloadTypeSource)
	if !ok {
		return nil, nil, nil
	}
	if calls, err = src.CallPayloadTypes(ctx, m.RunID); err != nil {
		return nil, nil, fmt.Errorf("multirepo: member %q: read call payload types: %w", m.Name, err)
	}
	if endpoints, err = src.EndpointPayloadTypes(ctx, m.RunID); err != nil {
		return nil, nil, fmt.Errorf("multirepo: member %q: read endpoint payload types: %w", m.Name, err)
	}
	return calls, endpoints, nil
}
