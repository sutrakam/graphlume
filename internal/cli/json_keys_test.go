package cli

import (
	"encoding/json"
	"regexp"
	"testing"
)

// P-3: symbols[].FilePath and callers[].SrcID beside index_revision. Every
// key in these documents is snake_case; this pins it.
var notSnake = regexp.MustCompile(`"[A-Za-z0-9_]*[A-Z][A-Za-z0-9_]*":`)

func TestCLIJSONKeysAreSnakeCase(t *testing.T) {
	q := queryFixture(t)
	a := apidbFixture(t)
	for _, tc := range []struct {
		root string
		args []string
	}{
		{q, []string{"symbol", "Save", "--json"}},
		{q, []string{"callers", "Save", "--json"}},
		{q, []string{"callees", "Settle", "--json"}},
		{a, []string{"api", "--json"}},
		{a, []string{"db", "--json"}},
		{a, []string{"config", "--json"}},
	} {
		out, err := run(t, tc.root, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", tc.args, err, out)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("%v: not JSON", tc.args)
		}
		if m := notSnake.FindAllString(out, 5); len(m) > 0 {
			t.Errorf("%v: keys not snake_case: %v", tc.args, m)
		}
	}
}
