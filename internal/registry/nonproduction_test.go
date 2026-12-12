package registry

import (
	"context"
	"fmt"
	"testing"
)

// nonProductionCases are definitions a lookup by name should list after the
// production ones, and production definitions it must not demote.
var nonProductionCases = []struct {
	path, fqnRest string
	want          bool
}{
	{"internal/registry/query.go", "Registry.Find", false},
	{"internal/registry/query_test.go", "fakeRegistry.Find", true},
	{"internal/registry/query_test.go", "Find", true},
	{"src/test/java/com/pay/RepoTest.java", "RepoTest.Find", true},
	{"src/main/java/com/pay/Repo.java", "Repo.Find", false},
	{"web/src/repo.spec.ts", "Find", true},
	{"tests/accuracy/score.go", "Find", true},
	{"internal/parse/testdata/go/a.go", "Find", true},
	{"fixtures/payment-platform/src/Repo.java", "Repo.Find", true},
	{"internal/x/mocks/repo.go", "Repo.Find", true},
	{"internal/x/Mocks/repo.go", "Repo.Find", true},
	{"internal/x/repo_mock.go", "Repo.Find", true},
	{"internal/x/mock_repo.go", "Repo.Find", true},
	{"pkg/test_helpers.py", "Find", true},
	{"internal/x/fake.go", "FakeClock.Find", true},
	{"internal/x/clock.go", "mockClock.Find", true},
	{"internal/x/stubs.go", "stubIndex.Find", true},
	// Words that only start like a test word stay production.
	{"internal/x/latest/repo.go", "Repo.Find", false},
	{"internal/x/contest.go", "Faker.Find", false},
	{"internal/x/mockingbird.go", "Mockingbird.Find", false},
	{"internal/testing_tools/x.go", "Find", false},
	{"internal/x/stubborn.go", "Stubborn.Find", false},
}

func TestIsNonProductionDefinition(t *testing.T) {
	for _, tc := range nonProductionCases {
		if got := IsNonProductionDefinition(tc.path, tc.path+":"+tc.fqnRest); got != tc.want {
			t.Errorf("IsNonProductionDefinition(%q, %q) = %v, want %v", tc.path, tc.fqnRest, got, tc.want)
		}
	}
}

// TestNonProductionSQLAgreesWithGo keeps the ORDER BY expression and the Go
// predicate one rule: a lookup ordered in the store and one re-sorted in
// memory must put the same definitions last.
func TestNonProductionSQLAgreesWithGo(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	for _, tc := range nonProductionCases {
		var got int
		fqn := tc.path + ":" + tc.fqnRest
		qq := "WITH t(path, fqn) AS (SELECT ?, ?) SELECT " + nonProductionSQL("t.path", "t.fqn") + " FROM t"
		if err := r.db.QueryRowContext(ctx, qq, tc.path, fqn).Scan(&got); err != nil {
			t.Fatalf("%s: %v", qq, err)
		}
		if (got == 1) != IsNonProductionDefinition(tc.path, fqn) {
			t.Errorf("%q %q: SQL says %d, Go says %v", tc.path, tc.fqnRest, got, IsNonProductionDefinition(tc.path, fqn))
		}
	}
}

// TestSameNameLookupListsProductionFirst covers the order an exact, a
// qualified and a fuzzy lookup return same-named definitions in: production
// code first, then tests, fakes and fixtures, each group exported first and
// then by path.
func TestSameNameLookupListsProductionFirst(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	defs := []struct {
		path, rest string
		exported   int
	}{
		{"a/capability_test.go", "fakeRegistry.Find", 1},
		{"a/mocks/registry.go", "Registry.Find", 1},
		{"b/registry.go", "Registry.Find", 1},
		{"c/internal.go", "lower.Find", 0},
		{"fixtures/x/Registry.java", "Registry.Find", 1},
		{"c/service.go", "Service.Find", 1},
	}
	stmts := []string{`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`}
	for i, d := range defs {
		stmts = append(stmts,
			fmt.Sprintf(`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(%d,1,'%s','go','h%d')`, i+1, d.path, i),
			fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, exported, confidence, source)
				VALUES(%d,1,%d,'method','Find','%s:%s',1,%d,'high','tree-sitter')`, i+1, i+1, d.path, d.rest, d.exported))
	}
	for _, s := range stmts {
		if _, err := r.db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}

	paths := func(hits []SymbolHit) string {
		var out []string
		for _, h := range hits {
			out = append(out, h.FilePath)
		}
		return fmt.Sprint(out)
	}
	want := "[b/registry.go c/service.go c/internal.go a/capability_test.go a/mocks/registry.go fixtures/x/Registry.java]"
	got, err := r.FindSymbolsByNamePaged(ctx, 1, "Find", "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if paths(got) != want {
		t.Errorf("exact:\n got  %s\n want %s", paths(got), want)
	}
	// Paging follows the same order.
	page, err := r.FindSymbolsByNamePaged(ctx, 1, "Find", "", "", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if paths(page) != "[c/internal.go a/capability_test.go]" {
		t.Errorf("second page: %s", paths(page))
	}

	fz, _, err := r.FuzzySymbolsPaged(ctx, 1, "find", "", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	var fzHits []SymbolHit
	for _, h := range fz {
		fzHits = append(fzHits, h.SymbolHit)
	}
	if paths(fzHits) != want {
		t.Errorf("fuzzy:\n got  %s\n want %s", paths(fzHits), want)
	}

	q, _, err := r.SymbolCandidatesQualified(ctx, 1, "Registry.Find", 10)
	if err != nil {
		t.Fatal(err)
	}
	var qHits []SymbolHit
	for _, c := range q {
		qHits = append(qHits, c.SymbolHit)
	}
	if paths(qHits) != "[b/registry.go a/mocks/registry.go fixtures/x/Registry.java]" {
		t.Errorf("qualified: %s", paths(qHits))
	}
}
