package registry

import (
	"context"
	"fmt"
	"testing"
)

func seedPrefixNames(t *testing.T, r *Registry, names []string) {
	t.Helper()
	ctx := context.Background()
	stmts := []string{`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1,1,'a.go','go','h')`}
	for i, n := range names {
		stmts = append(stmts, fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, name_fold, fqn, start_line, exported, confidence, source)
			VALUES(%d,1,1,'function','%s',lower('%s'),'a.go:%s',%d,1,'high','tree-sitter')`, i+1, n, n, n, i+1))
	}
	for _, s := range stmts {
		if _, err := r.db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func TestSymbolPrefixSearch(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	seedPrefixNames(t, r, []string{"GetUser", "GetOrder", "getAccount", "GetItem", "SetUser", "ForgetIt", "Get_Raw", "GetXYZ"})

	got, more, err := r.SymbolsByPrefix(ctx, 1, "get", "", "", 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !more {
		t.Fatalf("first page: %d rows, more=%v; want 3 and more", len(got), more)
	}
	for _, h := range got {
		if len(h.Name) < 3 || (h.Name[:3] != "Get" && h.Name[:3] != "get") {
			t.Errorf("%s does not start with get", h.Name)
		}
	}
	rest, more2, err := r.SymbolsByPrefix(ctx, 1, "get", "", "", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 3 || more2 {
		t.Fatalf("second page: %d rows, more=%v; want the last 3, no more", len(rest), more2)
	}
	seen := map[int64]bool{}
	for _, h := range append(got, rest...) {
		if seen[h.ID] {
			t.Errorf("%s appears on two pages", h.Name)
		}
		seen[h.ID] = true
	}
	if seen[5] || seen[6] {
		t.Errorf("a name that merely contains get matched")
	}

	// LIKE metacharacters in the query are plain letters.
	none, _, err := r.SymbolsByPrefix(ctx, 1, "%", "", "", 5, 0)
	if err != nil || len(none) != 0 {
		t.Errorf("percent matched %d rows: %v", len(none), err)
	}
	under, _, err := r.SymbolsByPrefix(ctx, 1, "Get_", "", "", 5, 0)
	if err != nil || len(under) != 1 || under[0].Name != "Get_Raw" {
		t.Errorf("underscore: %+v, %v", under, err)
	}
}

func TestSymbolFuzzyPaged(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	seedPrefixNames(t, r, []string{"TransactionService", "TransactionRepo", "TransactionLog", "Transaction", "UserService"})

	page1, more, err := r.FuzzySymbolsPaged(ctx, 1, "Transactio", "", "", 2, 0)
	if err != nil || len(page1) != 2 || !more {
		t.Fatalf("page 1: %+v more=%v err=%v", page1, more, err)
	}
	page2, more2, err := r.FuzzySymbolsPaged(ctx, 1, "Transactio", "", "", 2, 2)
	if err != nil || len(page2) == 0 {
		t.Fatalf("page 2: %+v err=%v", page2, err)
	}
	if more2 {
		t.Errorf("four names, two pages: the second has no more")
	}
	if page1[0].ID == page2[0].ID {
		t.Errorf("pages overlap")
	}
}
