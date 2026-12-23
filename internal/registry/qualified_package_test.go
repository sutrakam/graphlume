package registry

import (
	"context"
	"fmt"
	"testing"
)

// TestSymbolCandidatesQualifiedReadsAPackageBeforeTheName covers a name
// written the way Go and Java code itself names a definition from another
// package: registry.FuzzyScore, com.pay.repository.TransactionRepository. The
// package is not in the FQN, which holds the file path and the owners, so it
// is matched against the directories the file sits in.
func TestSymbolCandidatesQualifiedReadsAPackageBeforeTheName(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	files := []string{
		"internal/registry/fuzzy.go",
		"internal/search/fuzzy.go",
		"src/main/java/com/pay/repository/TransactionRepository.java",
		"internal/oldregistry/score.go",
	}
	stmts := []string{`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1,'ready',1,0)`}
	for i, p := range files {
		stmts = append(stmts, fmt.Sprintf(`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(%d,1,'%s','go','h%d')`, i+1, p, i))
	}
	syms := []struct {
		file             int
		kind, name, rest string
	}{
		{1, "function", "FuzzyScore", "FuzzyScore"},
		{1, "method", "Lookup", "Registry.Lookup"},
		{2, "function", "FuzzyScore", "FuzzyScore"},
		{3, "class", "TransactionRepository", "TransactionRepository"},
		{3, "method", "TransactionRepository", "TransactionRepository.TransactionRepository"},
		{4, "function", "FuzzyScore", "FuzzyScore"},
	}
	for i, s := range syms {
		stmts = append(stmts, fmt.Sprintf(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, start_line, exported, confidence, source)
			VALUES(%d,1,%d,'%s','%s','%s:%s',%d,1,'high','tree-sitter')`, i+1, s.file, s.kind, s.name, files[s.file-1], s.rest, i+1))
	}
	for _, s := range stmts {
		if _, err := r.db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}

	for _, tc := range []struct {
		query string
		want  []string
	}{
		// The package is the directory the file is in, never a directory
		// that merely ends in the same letters (oldregistry).
		{"registry.FuzzyScore", []string{"internal/registry/fuzzy.go:FuzzyScore"}},
		{"search.FuzzyScore", []string{"internal/search/fuzzy.go:FuzzyScore"}},
		// A package of several segments matches the directories in order,
		// and names the class, not its constructor.
		{"com.pay.repository.TransactionRepository", []string{"src/main/java/com/pay/repository/TransactionRepository.java:TransactionRepository"}},
		{"repository.TransactionRepository", []string{"src/main/java/com/pay/repository/TransactionRepository.java:TransactionRepository"}},
		// A package and an owner.
		{"registry.Registry.Lookup", []string{"internal/registry/fuzzy.go:Registry.Lookup"}},
		// An owner spelled as a package matches nothing: the owner is checked.
		{"registry.Other.Lookup", nil},
		// Owner.member still answers as before, without a package.
		{"Registry.Lookup", []string{"internal/registry/fuzzy.go:Registry.Lookup"}},
		// A package that is no directory matches nothing.
		{"nowhere.FuzzyScore", nil},
		{"pay.repository.TransactionRepository", []string{"src/main/java/com/pay/repository/TransactionRepository.java:TransactionRepository"}},
		{"com.repository.TransactionRepository", nil},
	} {
		got, total, err := r.SymbolCandidatesQualified(ctx, 1, tc.query, 10)
		if err != nil {
			t.Fatalf("%s: %v", tc.query, err)
		}
		var fqns []string
		for _, c := range got {
			fqns = append(fqns, c.FQN)
		}
		if fmt.Sprint(fqns) != fmt.Sprint(tc.want) || total != len(tc.want) {
			t.Errorf("%s: got %v (total %d), want %v", tc.query, fqns, total, tc.want)
		}
	}
}
