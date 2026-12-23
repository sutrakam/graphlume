package registry

import "testing"

func TestImportPathOf(t *testing.T) {
	for _, tc := range []struct {
		dir     string
		modules map[string]string
		want    string
	}{
		{"a/b", map[string]string{"": "m"}, "m/a/b"},
		{".", map[string]string{"": "m"}, "m"},
		{"tools/x", map[string]string{"": "m", "tools": "m/tools"}, "m/tools/x"},
		{"x", map[string]string{"tools": "t"}, ""},
	} {
		if got := importPathOf(tc.dir, tc.modules); got != tc.want {
			t.Errorf("importPathOf(%q, %v) = %q, want %q", tc.dir, tc.modules, got, tc.want)
		}
	}
}
