package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

// TestLeaderPassCarriesTheEngineAndTypeCheckSession: the lease holder's pass
// for another process's hint updates the index the way an edit check does:
// with the configured engine and Go type-check scope, and with the process's
// one type-check session, so the dependency packages an earlier update
// loaded are not loaded again.
func TestLeaderPassCarriesTheEngineAndTypeCheckSession(t *testing.T) {
	root := isolate(t)
	g := testGlobal(t, root)
	g.cfg.IncrementalEngine = string(pipeline.EngineV2)
	g.cfg.GoTypesScope = config.GoTypesScopeAffected
	r := &editRefresher{g: g}
	opts := r.leaderRefreshOptions("v-test", t.TempDir())
	if opts.Engine != pipeline.EngineV2 {
		t.Errorf("Engine = %q, want v2", opts.Engine)
	}
	if opts.GoTypesScope != config.GoTypesScopeAffected {
		t.Errorf("GoTypesScope = %q, want affected", opts.GoTypesScope)
	}
	if opts.GoTypes == nil || opts.GoTypes != goTypesSession() {
		t.Error("GoTypes is not the process's type-check session")
	}
	if opts.Batch != autoIndexBatch || opts.Budget != autoIndexBudget || opts.ResolveCap != autoIndexResolveCap {
		t.Errorf("pass caps %d/%v/%d changed", opts.Batch, opts.Budget, opts.ResolveCap)
	}
}
