package cli

import "testing"

func TestBulkRebuildIsForegroundOnly(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		name       string
		background bool
		want       bool
	}{
		{"foreground index rebuilds", false, true},
		{"background pass applies in slices", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &Global{background: tc.background}
			if got := g.mayBulkRebuild(); got != tc.want {
				t.Errorf("mayBulkRebuild = %v, want %v", got, tc.want)
			}
		})
	}
}
