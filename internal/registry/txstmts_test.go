package registry

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// prepared runs fn in a write transaction and returns how many statements it prepared.
func preparedIn(t *testing.T, r *Registry, fn func(tx *sql.Tx) error) int64 {
	t.Helper()
	tx, err := r.db.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	before := stmtPrepares.Load()
	if err := fn(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return stmtPrepares.Load() - before
}

func countRows(t *testing.T, r *Registry, table string) int {
	t.Helper()
	var n int
	if err := r.db.QueryRowContext(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPerRowWritesPrepareOncePerStatement(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t) // a.go: Save, Load, Keep; b.go: Caller
	fileID := fileRowID(t, r, runID, "a.go")

	var refs []Reference
	for i := 0; i < 200; i++ {
		refs = append(refs, Reference{Name: fmt.Sprintf("n%d", i), Kind: "call", Receiver: "svc", Line: i + 1, Col: 1})
	}
	var imps []Import
	for i := 0; i < 50; i++ {
		imps = append(imps, Import{Path: fmt.Sprintf("lib/p%d", i), Line: i + 1})
	}
	if n := preparedIn(t, r, func(tx *sql.Tx) error { return replaceFileReferencesTx(ctx, tx, runID, fileID, refs, imps) }); n != 2 {
		t.Errorf("references: %d statements prepared for 250 rows, want 2", n)
	}

	var acc []TableAccess
	var use []ConfigUsage
	for i := 0; i < 100; i++ {
		acc = append(acc, TableAccess{Table: fmt.Sprintf("t%d", i), Access: "read", Verb: "select", Line: i + 1})
		use = append(use, ConfigUsage{Key: fmt.Sprintf("K%d", i), Mechanism: "env", Line: i + 1})
	}
	if n := preparedIn(t, r, func(tx *sql.Tx) error { return replaceFileAnalysisTx(ctx, tx, runID, fileID, acc, use) }); n != 2 {
		t.Errorf("analysis: %d statements prepared, want 2", n)
	}

	var calls []ClientCall
	for i := 0; i < 100; i++ {
		calls = append(calls, ClientCall{Method: "GET", Path: fmt.Sprintf("/x/%d", i), Client: "fetch", Line: i + 1, Confidence: model.ConfidenceMedium})
	}
	if n := preparedIn(t, r, func(tx *sql.Tx) error { return replaceFileCallsTx(ctx, tx, runID, fileID, calls) }); n != 1 {
		t.Errorf("client calls: %d statements prepared, want 1", n)
	}

	unit := func(name string) InfraUnitRecord {
		return InfraUnitRecord{
			InfraUnit: InfraUnit{Name: name, Type: "service", Format: "compose", Line: 1},
			Ports:     []InfraPort{{Container: 80, Line: 2}, {Container: 443, Line: 3}},
			Limits:    []InfraLimit{{Resource: "cpu", Limit: "1"}},
			EnvFrom:   []InfraEnvFrom{{Kind: "configMap", Name: "cfg", Line: 4}},
			Keys:      []InfraKey{{Name: "A", Line: 5}, {Name: "B", Line: 6}},
		}
	}
	sets := []InfraKeySetRecord{{Name: "cfg", Type: "configMap", Keys: []InfraKey{{Name: "X"}, {Name: "Y"}, {Name: "Z"}}}}
	probs := []InfraProblem{{Format: "compose", Reason: "r1", Line: 1}, {Format: "compose", Reason: "r2", Line: 2}}
	if n := preparedIn(t, r, func(tx *sql.Tx) error {
		return replaceFileInfraTx(ctx, tx, runID, fileID, []InfraUnitRecord{unit("web"), unit("db")}, sets, probs)
	}); n != 7 {
		t.Errorf("infra: %d statements prepared, want 7 (unit, port, limit, envFrom, unit key, set key, problem)", n)
	}
	if got := countRows(t, r, "infra_ports"); got != 4 {
		t.Errorf("infra_ports = %d, want 4", got)
	}
	if got := countRows(t, r, "infra_keys"); got != 7 {
		t.Errorf("infra_keys = %d, want 7", got)
	}

	before := stmtPrepares.Load()
	var rows []FileImportTargets
	for i := 0; i < 10; i++ {
		rows = append(rows, FileImportTargets{FileID: fileID, Targets: []int64{ids["Save"], ids["Load"]}})
	}
	if err := r.SetImportTargets(ctx, runID, rows); err != nil {
		t.Fatal(err)
	}
	if n := stmtPrepares.Load() - before; n != 2 {
		t.Errorf("import targets: %d statements prepared, want 2", n)
	}

	before = stmtPrepares.Load()
	var eps []DerivedEndpoint
	for i, p := range []string{"a.go", "b.go", "a.go", "b.go"} {
		eps = append(eps, DerivedEndpoint{Path: p, Line: 40 + i, Name: fmt.Sprintf("GET /d%d", i),
			FQN: fmt.Sprintf("%s:@derived/d%d", p, i), Confidence: model.ConfidenceHigh, Template: ids["Caller"]})
	}
	if _, err := r.ReplaceDerivedEndpoints(ctx, runID, "@derived", eps); err != nil {
		t.Fatal(err)
	}
	if n := stmtPrepares.Load() - before; n != 3 {
		t.Errorf("derived endpoints: %d statements prepared in the loop, want 3 (file id, symbol, edges)", n)
	}
}
