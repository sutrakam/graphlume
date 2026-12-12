package pipeline

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestResolveAppliesTheCalibratedTier: with a table set, Resolve ends with the
// cell's tier on the resolver's edge; with none, the resolver's own tier stays.
func TestResolveAppliesTheCalibratedTier(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cal")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	util, _ := w.AddFile(ctx, &model.File{Path: "util.ts", Language: "typescript", ContentHash: "h1", ParseStatus: "ok"})
	app, _ := w.AddFile(ctx, &model.File{Path: "app.ts", Language: "typescript", ContentHash: "h2", ParseStatus: "ok"})
	for _, s := range []struct {
		file       int64
		path, name string
		start, end int
	}{{util, "util.ts", "target", 1, 5}, {app, "app.ts", "helper", 10, 20}} {
		if _, err := w.AddSymbol(ctx, &model.Symbol{FileID: s.file, Kind: model.KindFunction, Name: s.name,
			FQN: s.path + ":" + s.name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: s.start}, End: model.Position{Line: s.end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.AddReference(ctx, app, registry.Reference{Name: "target", Kind: "reference.call", Line: 12, ArgCount: model.ArityUnknown}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SetCalibration(nil) })

	edge := func() (tier, detail string) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT confidence, COALESCE(detail,'') FROM edges_v
			WHERE index_run_id = ? AND evidence_line = 12 AND source = 'source_code'`, run.ID).Scan(&tier, &detail); err != nil {
			t.Fatal(err)
		}
		return tier, detail
	}

	SetCalibration(nil)
	if _, err := Resolve(ctx, reg, run.ID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	own, detail := edge()
	want := "low"
	if own == "low" {
		want = "medium"
	}

	SetCalibration([]registry.TierOverride{{Language: "typescript", Reason: infer.ReasonKey(detail), Tier: want}})
	if _, err := Resolve(ctx, reg, run.ID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := edge(); got != want {
		t.Fatalf("calibrated tier = %q, want %q (resolver said %q, rule %q)", got, want, own, detail)
	}

	SetCalibration([]registry.TierOverride{{Language: "go", Reason: infer.ReasonKey(detail), Tier: "high"}})
	if _, err := Resolve(ctx, reg, run.ID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := edge(); got != want {
		t.Fatalf("another language's row changed the edge to %q", got)
	}
}
