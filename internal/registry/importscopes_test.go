package registry

import (
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func TestImportScopesReadBackAsWritten(t *testing.T) {
	at := func(l1, c1, l2, c2 int) model.Range {
		return model.Range{Start: model.Position{Line: l1, Col: c1}, End: model.Position{Line: l2, Col: c2}}
	}
	for _, c := range []struct {
		text   string
		scopes []model.Range
	}{
		{"", nil},
		{"2:4-9:0", []model.Range{at(2, 4, 9, 0)}},
		{"2:4-9:0 12:0-31:17", []model.Range{at(2, 4, 9, 0), at(12, 0, 31, 17)}},
	} {
		if got := formatScopes(c.scopes); got != c.text {
			t.Errorf("formatScopes(%v) = %q, want %q", c.scopes, got, c.text)
		}
		if got := parseScopes(c.text); !reflect.DeepEqual(got, c.scopes) {
			t.Errorf("parseScopes(%q) = %v, want %v", c.text, got, c.scopes)
		}
	}
	for _, bad := range []string{"x", "2:4", "2:4-9", "2:4-9:0 7"} {
		if got := parseScopes(bad); got != nil {
			t.Errorf("parseScopes(%q) = %v, want the whole file", bad, got)
		}
	}
}
