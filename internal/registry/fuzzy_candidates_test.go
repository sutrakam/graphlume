package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// TestFuzzyCandidateNamesKeepsTheirMeaning pins what the candidate fetch
// returns, so reading the names once instead of once per trigram changes
// nothing a caller sees: names sharing a trigram with the query, a short
// query's prefix matches, an unfolded row matched on its ASCII-lowered name,
// file rows and other kinds left out, and LIKE metacharacters plain.
func TestFuzzyCandidateNamesKeepsTheirMeaning(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	stmts := []string{`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1,1,'a.go','go','h')`}
	rows := []struct{ kind, name, fold string }{
		{"function", "FoldName", "foldname"},
		{"function", "Unfolded_Name", ""}, // no folded form: matched as lower(name)
		{"method", "Scaffold", "scaffold"},
		{"file", "folder.go", "folder.go"},
		{"type", "Us", "us"},
		{"type", "UserService", "userservice"},
		{"type", "a%b", "a%b"},
		{"type", "Zebra", "zebra"},
	}
	for i, s := range rows {
		stmts = append(stmts, fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, name_fold, fqn, start_line, exported, confidence, source)
			VALUES(%d,1,1,'%s','%s','%s','a.go:%s',%d,1,'high','tree-sitter')`, i+1, s.kind, s.name, s.fold, s.name, i+1))
	}
	for _, s := range stmts {
		if _, err := r.db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	for _, tc := range []struct{ q, kind, want string }{
		{"fold", "", "FoldName Scaffold Unfolded_Name"},
		{"fold", "method", "Scaffold"},
		{"us", "", "Us UserService"},
		{"a%", "", "a%b"},
		{"%", "", ""},
		{"zzz", "", ""},
	} {
		got, err := r.fuzzyCandidateNames(ctx, 1, tc.q, tc.kind)
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(got)
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%q kind %q: got %v, want %s", tc.q, tc.kind, got, tc.want)
		}
	}
}
