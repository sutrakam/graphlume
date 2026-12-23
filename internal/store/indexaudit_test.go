package store

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The index audit: every secondary index of the latest schema must earn its
// pages. An index is kept when the plan of some recorded statement uses it, a
// foreign-key check needs it (a parent delete looks its children up through
// it), it enforces uniqueness, or the source names it in an INDEXED BY hint.
//
// testdata/queryplans.txt holds the recorded statements and their plans. To
// regenerate it, run scripts/indexaudit-capture.sh: it runs the reader
// packages' tests with GRAPHLUME_SQL_CAPTURE set and then this test with
// -update, which plans the captured statements against a fresh schema.
// -update alone re-plans the statements already in the file.
//
// The file also records a fingerprint of the SQL the captured packages write
// (queryPlansFingerprintPrefix). The plan check above only re-plans what is
// recorded, so a statement that was rewritten or added since the last capture
// would never be seen; TestQueryPlansFollowTheSQLInTheSource fails when the
// fingerprint no longer matches, and only a full capture rewrites it.

var updateQueryPlans = flag.Bool("update", false, "rewrite testdata/queryplans.txt")

// EnvIndexAuditCapture names the capture directory -update reads statements from.
const EnvIndexAuditCapture = "GRAPHLUME_INDEXAUDIT_CAPTURE"

const queryPlansPath = "testdata/queryplans.txt"

const queryPlansHeader = `# queryplans.txt: the statements GraphLume's readers and writers run, each
# with its EXPLAIN QUERY PLAN against a freshly migrated index. TestEveryIndexIsUsed
# requires every secondary index to appear in one of these plans (or be unique,
# or be named by an INDEXED BY hint). Regenerate with scripts/indexaudit-capture.sh;
# re-plan only with: go test ./internal/store -run TestEveryIndexIsUsed -update
# Sites starting "fk " are not captured: they are the child lookup SQLite runs
# for each foreign key when a parent row is deleted.
`

type plannedQuery struct {
	site string
	sql  string
	plan []string
}

var usedIndexRe = regexp.MustCompile(`USING (?:COVERING )?INDEX (\w+)`)

// auditedStatement reports whether a captured statement is one whose plan can
// show an index: a query or a DML statement with a WHERE.
func auditedStatement(q string) bool {
	u := strings.ToUpper(strings.TrimSpace(q))
	for _, kw := range []string{"SELECT ", "WITH ", "DELETE ", "UPDATE ", "INSERT ", "REPLACE "} {
		if strings.HasPrefix(u, kw) {
			return strings.HasPrefix(kw, "SELECT") || strings.HasPrefix(kw, "WITH") || strings.Contains(u, " WHERE ") || strings.Contains(u, " SELECT ")
		}
	}
	return false
}

func readQueryPlans(t *testing.T) []plannedQuery {
	t.Helper()
	f, err := os.Open(queryPlansPath)
	if err != nil {
		t.Fatalf("%v: run scripts/indexaudit-capture.sh to create it", err)
	}
	defer func() { _ = f.Close() }()
	var out []plannedQuery
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "### "):
			out = append(out, plannedQuery{site: strings.TrimPrefix(l, "### ")})
		case strings.HasPrefix(l, "#") || l == "":
		case len(out) == 0:
			t.Fatalf("%s: a line before the first ### site: %q", queryPlansPath, l)
		case strings.HasPrefix(l, "  "):
			out[len(out)-1].plan = append(out[len(out)-1].plan, strings.TrimPrefix(l, "  "))
		default:
			out[len(out)-1].sql = l
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// capturedStatements reads every statements-*.jsonl in dir, leaving out the
// ones a test function ran and the ones that cannot show an index.
func capturedStatements(t *testing.T, dir string) []plannedQuery {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "statements-*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no statements-*.jsonl in %s (%v)", dir, err)
	}
	bySQL := map[string]string{}
	for _, fn := range files {
		b, err := os.ReadFile(fn) //nolint:gosec // G304: a capture directory the developer names
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
			var q struct {
				Site string `json:"site"`
				SQL  string `json:"sql"`
				Test bool   `json:"test"`
			}
			if err := json.Unmarshal([]byte(line), &q); err != nil {
				t.Fatalf("%s: %v", fn, err)
			}
			if q.Test || strings.Contains(q.Site, ".Test") || !auditedStatement(q.SQL) {
				continue
			}
			if s, ok := bySQL[q.SQL]; !ok || q.Site < s {
				bySQL[q.SQL] = q.Site
			}
		}
	}
	var out []plannedQuery
	for q, s := range bySQL {
		out = append(out, plannedQuery{site: s, sql: q})
	}
	return out
}

// fkProbes is, for each foreign key of the schema, the lookup SQLite makes in
// the child table when a parent row is deleted or its key changes.
func fkProbes(t *testing.T, ctx context.Context, db *DB) []plannedQuery {
	t.Helper()
	rows, err := db.QueryContext(ctx, `
		SELECT m.name, f.id, f."table", f."from"
		FROM sqlite_master m, pragma_foreign_key_list(m.name) f
		WHERE m.type = 'table'
		ORDER BY m.name, f.id, f.seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	type key struct {
		child  string
		id     int
		parent string
	}
	cols := map[key][]string{}
	var order []key
	for rows.Next() {
		var k key
		var col string
		if err := rows.Scan(&k.child, &k.id, &k.parent, &col); err != nil {
			t.Fatal(err)
		}
		if _, ok := cols[k]; !ok {
			order = append(order, k)
		}
		cols[k] = append(cols[k], col)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var out []plannedQuery
	for _, k := range order {
		var where []string
		for _, c := range cols[k] {
			where = append(where, fmt.Sprintf(`"%s" = ?`, c))
		}
		out = append(out, plannedQuery{
			site: fmt.Sprintf("fk %s(%s) -> %s", k.child, strings.Join(cols[k], ", "), k.parent),
			sql:  fmt.Sprintf(`SELECT 1 FROM "%s" WHERE %s`, k.child, strings.Join(where, " AND ")),
		})
	}
	return out
}

func writeQueryPlans(t *testing.T, qs []plannedQuery, fingerprint string) {
	t.Helper()
	var b strings.Builder
	b.WriteString(queryPlansHeader)
	b.WriteString(queryPlansFingerprintPrefix + fingerprint + "\n")
	for _, q := range qs {
		fmt.Fprintf(&b, "\n### %s\n%s\n", q.site, q.sql)
		for _, l := range q.plan {
			fmt.Fprintf(&b, "  %s\n", l)
		}
	}
	if err := os.WriteFile(queryPlansPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// secondaryIndexes lists the schema's explicit indexes, and which are UNIQUE.
func secondaryIndexes(t *testing.T, ctx context.Context, db *DB) map[string]bool {
	t.Helper()
	rows, err := db.QueryContext(ctx, `
		SELECT m.name, l."unique"
		FROM sqlite_master m JOIN pragma_index_list(m.tbl_name) l ON l.name = m.name
		WHERE m.type = 'index' AND m.sql IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		var u bool
		if err := rows.Scan(&n, &u); err != nil {
			t.Fatal(err)
		}
		out[n] = u
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEveryIndexIsUsed keeps the schema free of indexes nothing reads through:
// each one costs pages and a write per row.
func TestEveryIndexIsUsed(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	var qs []plannedQuery
	switch dir := os.Getenv(EnvIndexAuditCapture); {
	case *updateQueryPlans && dir != "":
		qs = capturedStatements(t, dir)
	default:
		for _, q := range readQueryPlans(t) {
			if !strings.HasPrefix(q.site, "fk ") {
				qs = append(qs, q)
			}
		}
	}
	qs = append(qs, fkProbes(t, ctx, db)...)

	var kept []plannedQuery
	for _, q := range qs {
		plan, err := explain(ctx, db, q.sql)
		if err != nil {
			if *updateQueryPlans {
				continue // a table its caller creates, or another database's
			}
			t.Errorf("%s: EXPLAIN QUERY PLAN failed: %v\n%s", q.site, err, q.sql)
			continue
		}
		if !*updateQueryPlans && !strings.HasPrefix(q.site, "fk ") && !slices.Equal(plan, q.plan) {
			t.Errorf("%s: the plan changed; if intended, rerun with -update and review the diff.\n%s\n--- recorded\n  %s\n--- now\n  %s",
				q.site, q.sql, strings.Join(q.plan, "\n  "), strings.Join(plan, "\n  "))
		}
		q.plan = plan
		kept = append(kept, q)
	}
	slices.SortFunc(kept, func(a, b plannedQuery) int {
		if c := strings.Compare(a.site, b.site); c != 0 {
			return c
		}
		return strings.Compare(a.sql, b.sql)
	})
	if *updateQueryPlans {
		// Only a capture saw the statements the source writes now; -update
		// alone keeps the fingerprint of the last capture.
		fp := recordedFingerprint(t)
		if os.Getenv(EnvIndexAuditCapture) != "" {
			fp = sourceSQLFingerprint(t)
		}
		writeQueryPlans(t, kept, fp)
	}

	used := map[string]bool{}
	for _, q := range kept {
		for _, l := range q.plan {
			for _, m := range usedIndexRe.FindAllStringSubmatch(l, -1) {
				used[m[1]] = true
			}
		}
	}
	for _, s := range indexedBySites(t) {
		used[s.index] = true
	}
	var unused []string
	for name, unique := range secondaryIndexes(t, ctx, db) {
		if !unique && !used[name] {
			unused = append(unused, name)
		}
	}
	slices.Sort(unused)
	if len(unused) > 0 {
		t.Errorf("indexes no recorded plan uses (drop them in a migration, or record the statement that needs them in %s):\n  %s",
			queryPlansPath, strings.Join(unused, "\n  "))
	}
}

func TestAuditedStatement(t *testing.T) {
	for q, want := range map[string]bool{
		"SELECT 1":                             true,
		"WITH x AS (SELECT 1) SELECT * FROM x": true,
		"DELETE FROM t WHERE id = ?":           true,
		"DELETE FROM t":                        false,
		"INSERT INTO t (a) VALUES (?)":         false,
		"INSERT INTO t SELECT a FROM u":        true,
		"UPDATE t SET a = ? WHERE id = ?":      true,
		"CREATE INDEX i ON t(a)":               false,
		"PRAGMA foreign_keys":                  false,
		"INSERT INTO t (a) VALUES (?) ON CONFLICT (a) DO UPDATE SET b = 1 WHERE b = 0": true,
	} {
		if got := auditedStatement(q); got != want {
			t.Errorf("auditedStatement(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestMigration0024DropsUnusedIndexes(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 23)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO deferred_schema (name, kind, sql, deferred_unix) VALUES ('idx_files_hash', 'index', 'CREATE INDEX idx_files_hash ON files (content_hash)', 0)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 24 {
		t.Fatalf("applied %v, %v; want v24 first", applied, err)
	}
	gone := []string{"idx_files_hash", "idx_calls_run_path", "idx_access_binding", "idx_infra_units_context", "idx_invariants_ast_hash"}
	for _, name := range gone {
		var n int
		if err := db.QueryRowContext(ctx,
			`SELECT (SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = ?1)
			      + (SELECT count(*) FROM deferred_schema WHERE name = ?1)`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s survived 0024 (in the schema or in deferred_schema)", name)
		}
	}
}

// queryPlansFingerprintPrefix starts the header line that holds the
// fingerprint of the SQL in the packages whose tests the capture runs.
const queryPlansFingerprintPrefix = "# source-fingerprint: "

// queryPlanSourceDirs are the packages scripts/indexaudit-capture.sh runs the
// tests of; the statements those tests run are what queryplans.txt records.
var queryPlanSourceDirs = []string{"../registry", "../mcp", "../graph"}

var sqlSpaceRe = regexp.MustCompile(`\s+`)

// sqlWords are what marks a constant string as SQL, or a piece of it.
var sqlWords = []string{"SELECT ", "INSERT ", "UPDATE ", "DELETE ", "REPLACE ", " FROM ", " WHERE ", " JOIN ", " SET ", " INTO "}

// stringConst folds a string literal or a "+" of them, the two shapes SQL
// written in the source takes.
func stringConst(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		l, ok := stringConst(e.X)
		if !ok {
			return "", false
		}
		r, ok := stringConst(e.Y)
		return l + r, ok
	case *ast.ParenExpr:
		return stringConst(e.X)
	}
	return "", false
}

// sourceSQLFingerprint hashes every constant string of queryPlanSourceDirs'
// non-test files that holds SQL, whitespace folded and sorted, so a change to
// any statement the capture could record changes it and nothing else does.
func sourceSQLFingerprint(t *testing.T) string {
	t.Helper()
	seen := map[string]bool{}
	for _, dir := range queryPlanSourceDirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				e, ok := n.(ast.Expr)
				if !ok {
					return true
				}
				s, ok := stringConst(e)
				if !ok {
					return true
				}
				for _, w := range sqlWords {
					if strings.Contains(s, w) {
						seen[strings.TrimSpace(sqlSpaceRe.ReplaceAllString(s, " "))] = true
						break
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	all := make([]string, 0, len(seen))
	for s := range seen {
		all = append(all, s)
	}
	slices.Sort(all)
	sum := sha256.Sum256([]byte(strings.Join(all, "\x00")))
	return hex.EncodeToString(sum[:8])
}

func recordedFingerprint(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(queryPlansPath)
	if err != nil {
		return ""
	}
	for l := range strings.SplitSeq(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, queryPlansFingerprintPrefix); ok {
			return v
		}
	}
	return ""
}

// TestQueryPlansFollowTheSQLInTheSource is what makes queryplans.txt go stale
// loudly: TestEveryIndexIsUsed re-plans only the statements recorded, so a
// statement changed or added in the source since the last capture is never
// seen by it, and the audit would judge the schema by statements the code no
// longer runs.
func TestQueryPlansFollowTheSQLInTheSource(t *testing.T) {
	want, have := sourceSQLFingerprint(t), recordedFingerprint(t)
	if have != want {
		t.Fatalf("%s was captured against other SQL (recorded fingerprint %q, source %q).\n"+
			"The SQL in %s changed since: run scripts/indexaudit-capture.sh and review the diff.",
			queryPlansPath, have, want, strings.Join(queryPlanSourceDirs, ", "))
	}
}
