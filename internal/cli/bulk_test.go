package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestBulkRebuildIsForegroundUnlessAllowed(t *testing.T) {
	cases := []struct {
		name       string
		background bool
		allow      bool
		want       bool
	}{
		{"foreground index rebuilds", false, false, true},
		{"background pass applies in slices", true, false, false},
		{"background pass rebuilds when allowed", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &Global{background: tc.background}
			cfg := config.Config{Freshness: config.FreshnessUserConfig{BackgroundBulkRebuild: tc.allow}}
			if got := g.mayBulkRebuild(cfg); got != tc.want {
				t.Errorf("mayBulkRebuild = %v, want %v", got, tc.want)
			}
		})
	}
}
