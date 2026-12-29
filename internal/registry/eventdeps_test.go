package registry

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestEventEdgeFilesNamesTheFilesWhoseEdgesMeetAtATopicNode: a.go holds the
// topic node every publisher points at after unification; b.go's and c.go's
// edges meet there, d.go's goes elsewhere. Replacing a.go must read b.go and
// c.go again, and nothing else.
func TestEventEdgeFilesNamesTheFilesWhoseEdgesMeetAtATopicNode(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	stmts := []string{`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`}
	for i, p := range []string{"a.go", "b.go", "c.go", "d.go"} {
		id := i + 1
		stmts = append(stmts,
			fmt.Sprintf(`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(%d,1,'%s','go','h%d')`, id, p, id),
			fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
			             VALUES(%d,1,%d,'function','F%d','%s:F%d',1,'high','source_code')`, id, id, id, p, id))
	}
	stmts = append(stmts,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
		 VALUES(10,1,1,'event','orders','event:kafka:orders',5,'high','source_code')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
		 VALUES(11,1,4,'event','other','event:kafka:other',5,'high','source_code')`)
	for i, e := range []struct {
		src, dst int64
		file     string
	}{{1, 10, "a.go"}, {2, 10, "b.go"}, {3, 10, "c.go"}, {4, 11, "d.go"}} {
		stmts = append(stmts, fmt.Sprintf(`INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
			VALUES(1,%d,%d,'PUBLISHES','high','%s',%d,'source_code')`, e.src, e.dst, e.file, i+1))
	}
	for _, s := range stmts {
		if _, err := r.db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	got, err := r.EventEdgeFiles(ctx, 1, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[b.go c.go]" {
		t.Errorf("EventEdgeFiles(a.go) = %v, want [b.go c.go]", got)
	}
	if got, err := r.EventEdgeFiles(ctx, 1, []string{"b.go"}); err != nil || len(got) != 0 {
		t.Errorf("EventEdgeFiles(b.go) = %v, %v; b.go holds no topic node", got, err)
	}
}

// TestEventEdgeFilesReadsEdgesByTheirEnds: reading them by run alone walks
// every edge of the index on every update.
func TestEventEdgeFilesReadsEdgesByTheirEnds(t *testing.T) {
	r, _ := newTestRegistry(t)
	rows, err := r.db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+eventEdgeFilesSQL(1), 1, "event", "a.go")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	plan := ""
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"dst_id=?", "src_id=?"} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan does not search %q:\n%s", want, plan)
		}
	}
}

// TestOwedRouteLanguagesSurviveTheQueue: the languages come back as saved.
func TestOwedRouteLanguagesSurviveTheQueue(t *testing.T) {
	r, _ := newTestRegistry(t)
	if _, err := r.db.ExecContext(t.Context(), `INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`); err != nil {
		t.Fatal(err)
	}
	want := ResolveOwed{Binders: true, RouteMounts: RoutePython | RouteSwift}
	if err := r.ReplaceResolveQueue(t.Context(), 1, nil, want); err != nil {
		t.Fatal(err)
	}
	got, err := readOwed(t.Context(), r.db, 1)
	if err != nil || got != want {
		t.Errorf("read back %+v, %v; want %+v", got, err, want)
	}
}
