package mcp

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// batchRef is an argument that stands for a field of a row an earlier item of
// the same batch answered with: "$hits.name", "$hits[2].path", or by the
// item's number, "$1.name". Without an index it is the first row.
var batchRef = regexp.MustCompile(`^\$([A-Za-z0-9_-]{1,32})(?:\[([0-9]{1,4})\])?\.([a-z]+)$`)

// batchAlias is what an item may be named with as. A number would be taken
// for an item's place.
var batchAlias = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,31}$`)

// batchRefFields are the fields of a row an argument can take.
const batchRefFields = "name, path, line, fqn or kind"

// batchAliases maps every name given with as to its item, or says what is
// wrong with one.
func batchAliases(items []batchItem) (map[string]int, string) {
	out := map[string]int{}
	for i, it := range items {
		if it.As == "" {
			continue
		}
		if !batchAlias.MatchString(it.As) {
			return nil, fmt.Sprintf("item %d: as must be a letter or _ and then letters, digits, _ or -", i+1)
		}
		if _, taken := out[it.As]; taken {
			return nil, fmt.Sprintf("item %d: another item has the same as", i+1)
		}
		out[it.As] = i
	}
	return out, ""
}

// fillBatchRefs returns an item's arguments with every reference replaced by
// the value it stands for, or why one cannot be. done holds the results of
// the items before it.
func fillBatchRefs(args map[string]any, aliases map[string]int, done []batchResult) (map[string]any, string) {
	out := make(map[string]any, len(args))
	for k, v := range args {
		filled, why := fillBatchRef(v, aliases, done)
		if why != "" {
			return nil, why
		}
		out[k] = filled
	}
	return out, ""
}

func fillBatchRef(v any, aliases map[string]int, done []batchResult) (any, string) {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			filled, why := fillBatchRef(e, aliases, done)
			if why != "" {
				return nil, why
			}
			out[i] = filled
		}
		return out, ""
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			filled, why := fillBatchRef(e, aliases, done)
			if why != "" {
				return nil, why
			}
			out[k] = filled
		}
		return out, ""
	case string:
		m := batchRef.FindStringSubmatch(v)
		if m == nil {
			return v, ""
		}
		at, named := aliases[m[1]]
		if !named {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				// Not a name this batch gave: text that happens to look like
				// a reference, such as a PHP or shell variable to search for.
				return v, ""
			}
			at = n - 1
		}
		if at < 0 || at >= len(done) {
			return nil, "it refers to an item that is not before it"
		}
		of := done[at]
		if of.resp == nil {
			return nil, fmt.Sprintf("item %d, which it refers to, failed", at+1)
		}
		row := 0
		if m[2] != "" {
			row, _ = strconv.Atoi(m[2])
		}
		if row >= len(of.resp.Items) {
			return nil, fmt.Sprintf("it refers to row %d of item %d, which has %d", row, at+1, len(of.resp.Items))
		}
		return batchRefField(of.resp.Items[row], m[3], at+1)
	}
	return v, ""
}

func batchRefField(it Item, field string, n int) (any, string) {
	var s string
	switch field {
	case "name":
		s = it.Name
	case "path":
		s = it.Path
	case "fqn":
		s = it.FQN
	case "kind":
		s = it.Kind
	case "line":
		if it.Line > 0 {
			return it.Line, ""
		}
	default:
		return nil, "a reference takes " + batchRefFields
	}
	if strings.TrimSpace(s) == "" {
		return nil, fmt.Sprintf("the row of item %d it refers to has no %s", n, field)
	}
	return s, ""
}
