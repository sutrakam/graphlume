package api

import (
	"regexp"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Fetch-wrapper consumers.
//
//	const api = (path, opts) => fetch(BASE + path, opts);
//	api('/users');
//
// A call site whose first argument is a literal is a request the wrapper
// makes; its base URL is not visible here, so it is medium confidence. A call
// site whose first argument is not a literal cannot be proven to be a request
// to any path: it is counted as unverified, never dropped, so coverage is not
// overstated.

var jsWrapperDef = relazy.New(`^(?:export\s+)?(?:async\s+)?(?:function\s+([a-zA-Z_$][\w$]*)\s*\(\s*([a-zA-Z_$][\w$]*)[^)]*\)|(?:const|let|var)\s+([a-zA-Z_$][\w$]*)\s*=\s*(?:async\s*)?\(\s*([a-zA-Z_$][\w$]*)[^)]*\)\s*=>)`)

// FetchWrapperConsumers returns the calls made through fetch wrappers in one
// JS/TS file and the number of consumers whose target could not be read.
func FetchWrapperConsumers(src []byte) (calls []Call, unverified int) {
	calls, unread := fetchWrapperConsumers(src)
	return calls, len(unread)
}

// fetchWrapperConsumers is FetchWrapperConsumers with each consumer whose
// target could not be read kept as a call: Dynamic, with no path invented,
// as ExtractCalls keeps `fetch(url)`.
func fetchWrapperConsumers(src []byte) (calls, unread []Call) {
	lines := strings.Split(string(src), "\n")
	wrappers := map[string]int{} // name -> definition line
	for i, line := range lines {
		m := jsWrapperDef.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		name, param := m[1], m[2]
		if name == "" {
			name, param = m[3], m[4]
		}
		for k := i; k < len(lines) && k < i+8; k++ {
			if loc := jsFetchCall.FindStringSubmatchIndex(lines[k]); loc != nil {
				if regexp.MustCompile(`\b` + regexp.QuoteMeta(param) + `\b`).MatchString(lines[k][loc[1]:]) {
					wrappers[name] = i
				}
				break
			}
		}
	}
	if len(wrappers) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(wrappers))
	for n := range wrappers {
		names = append(names, regexp.QuoteMeta(n))
	}
	call := regexp.MustCompile(`(?:^|[^\w$.])(` + strings.Join(names, "|") + `)\s*\(`)
	for i, line := range lines {
		if isComment(line) {
			continue
		}
		loc := call.FindStringSubmatchIndex(line)
		if loc == nil || wrappers[line[loc[2]:loc[3]]] == i && jsWrapperDef.MatchString(strings.TrimSpace(line)) {
			continue
		}
		rest := line[loc[1]:]
		lit, dyn := literalArg(rest)
		method, _ := fetchMethod(lines, i, rest)
		if lit == "" {
			unread = append(unread, newCall(method, "", true, ClientFetch, i+1))
			continue
		}
		c := newCall(method, lit, dyn, ClientFetch, i+1)
		c.Confidence = model.ConfidenceMedium
		calls = append(calls, c)
	}
	return calls, unread
}
