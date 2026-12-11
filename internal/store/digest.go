package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// contentDigestVersion prefixes every content digest and every table digest.
// Bump it when the encoding or the rules for which columns count change.
const contentDigestVersion = "graphlume content digest v1"

// ContentResult is a content digest of a whole database and the per-table
// digests it is made of, so a mismatch names the tables that differ.
type ContentResult struct {
	Digest string
	Tables map[string]string
	Rows   map[string]int
}

// Diff names the tables whose digests differ between a and b, sorted. A table
// present in only one of them counts as differing.
func (a ContentResult) Diff(b ContentResult) []string {
	var out []string
	for name, d := range a.Tables {
		if b.Tables[name] != d {
			out = append(out, name)
		}
	}
	for name := range b.Tables {
		if _, ok := a.Tables[name]; !ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// contentQuerier is the read surface ContentDigest needs; *sql.DB, *sql.Tx and
// *DB all have it.
type contentQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// ContentDigest is a sha256 over every row of every table in db, keyed by
// content: two databases holding the same facts digest the same however
// their rows were written. It is how a test proves that an incremental update
// left exactly what a clean build leaves.
//
// What it ignores, and why:
//
//   - Row ids. A table's own integer primary key is left out, and a foreign
//     key is replaced by the content identity of the row it points to (a
//     symbol's edge reads as "the symbol with this name, position and file",
//     not as symbol 812). The undeclared references listed in softRefs are
//     treated the same way.
//   - Generations. index_runs is not read, and every reference to it is left
//     out: a database built in one run and one patched across five hold the
//     same facts under different run ids.
//   - Times. Columns named *_unix or *_at, and mutation_seq, are left out.
//   - Tables that hold no repository fact (contentSkipTables gives each
//     reason): work queues, lookups and what the last pass compared, which
//     a clean build and an update write differently while holding the same
//     facts; SQLite's own tables; and full-text tables, whose rows are keyed
//     by rowid and rebuilt from tables that are digested.
//
// Rows are compared as a multiset: each table's encoded rows are sorted
// before hashing. It reads every row, holding each referenced table in memory
// while it runs, so it is for tests and measurement, never for a query path.
func ContentDigest(ctx context.Context, db contentQuerier) (ContentResult, error) {
	d, err := newContentDigester(ctx, db)
	if err != nil {
		return ContentResult{}, err
	}
	res := ContentResult{Tables: map[string]string{}, Rows: map[string]int{}}
	total := sha256.New()
	writeLen(total, contentDigestVersion)
	for _, name := range d.order {
		rows, err := d.encodedRows(ctx, name)
		if err != nil {
			return ContentResult{}, err
		}
		h := sha256.New()
		writeLen(h, contentDigestVersion)
		writeLen(h, name)
		writeLen(h, strconv.Itoa(len(rows)))
		for _, r := range rows {
			writeLen(h, r)
		}
		sum := hex.EncodeToString(h.Sum(nil))
		res.Tables[name] = sum
		res.Rows[name] = len(rows)
		writeLen(total, name)
		writeLen(total, sum)
	}
	res.Digest = hex.EncodeToString(total.Sum(nil))
	return res, nil
}

// ContentRows returns one table's rows as ContentDigest encodes them, sorted,
// for showing what differs. It is never what is compared.
func ContentRows(ctx context.Context, db contentQuerier, table string) ([]string, error) {
	d, err := newContentDigester(ctx, db)
	if err != nil {
		return nil, err
	}
	if _, ok := d.tables[table]; !ok {
		return nil, fmt.Errorf("store: table %q is not part of the content digest", table)
	}
	return d.encodedRows(ctx, table)
}

// contentSkipTables are tables that hold no repository fact, each with the
// reason. Two databases holding the same facts may differ in any of them.
var contentSkipTables = map[string]string{
	"index_runs":          "generations: run ids, timestamps, counters and the stored run digest",
	"schema_migrations":   "schema bookkeeping, with the time each migration ran",
	"schema_version":      "schema bookkeeping",
	"deferred_schema":     "indexes and triggers a bulk load set aside; schema, not content",
	"index_stamp":         "this machine's mark on the index, a random nonce and its MAC",
	"invariants":          "written by people, not by indexing",
	"semantic_meta":       "model settings, not facts about the repository",
	"file_rollup_dirty":   "a work queue the rollup drains",
	"graph_change_log":    "which files recent passes changed, for patching in-memory snapshots",
	"graph_change_count":  "how many writes recent passes made, for keying in-memory snapshots",
	"graph_vector_change": "which files recent vector writes changed, for patching the semantic matrix",
	"resolve_queue":       "a re-resolution work queue",
	"resolve_owed":        "deferred run-wide pass flags",
	"pending_changes":     "changed files a pass has not applied yet",
	"proof_staging":       "a compiler import's verdicts while they are computed",
	"scip_symbol_keys":    "which definition a compiler symbol named when its document was last read",
	"compiler_imports":    "which cached compiler indexes a run's proof came from",
	"file_import_targets": "what each file's imports resolved to at its last resolve, kept for the next selection",
	"file_hashes":         "what the incremental selection compared last pass; a clean build and an update write it differently",
	"receiver_segments":   "an over-approximating lookup that may hold receivers that are gone",
	"import_segments":     "an over-approximating lookup that may hold imports that are gone",
	"segment_index_built": "whether the segment lookups are built",
	"external_sites":      "call positions the Go type check proved leave the repository; a verdict present only where that pass ran",
	"run_file_stats":      "each file's share of run_language_stats, which is digested; the shares are keyed by file id",
	"run_stats_dirty":     "a work queue the figures refresh drains",
}

// softRefs are references the schema leaves undeclared (the comments in
// migrations 0001 and 0006 say why): table.column -> the table whose id it
// holds. A value with no such row (a deleted file) is kept as the literal
// number, marked dangling.
var softRefs = map[string]string{
	"dep_file_dirs.file_id": "files",
}

// contentDropColumns hold row ids in a form no column rule can map to
// content. Each is a packed copy of rows another table holds.
var contentDropColumns = map[string]string{
	"dep_file_out.edges":     "packed edges with their symbol and file ids (registry/depout.go); the edges table holds the same edges",
	"files.file_row_digest":  "a hash of the file's rollup rows, which name files by row id; bookkeeping for skipping a write",
	"run_stats.unreferenced": "an update leaves it not computed (-1), a full count stores the number",
	"run_stats.per_file":     "whether the per-file shares (run_file_stats) exist, not a fact",
}

// generationTable is the table whose rows are generations, not content.
const generationTable = "index_runs"

type contentColumn struct {
	name string
	ref  string // referenced table, "" when the value is kept as it is
	key  string // referenced column
	drop bool
}

type contentTable struct {
	name string
	cols []contentColumn
	// loaded rows, raw, for tables read as referents.
	raw    [][]any
	byKey  map[string]map[string]int // key column -> value -> row index
	ident  []string
	active []bool
}

type contentDigester struct {
	db     contentQuerier
	tables map[string]*contentTable
	order  []string
}

func newContentDigester(ctx context.Context, db contentQuerier) (*contentDigester, error) {
	rs, err := db.QueryContext(ctx, `SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("store: content digest: list tables: %w", err)
	}
	type entry struct{ name, sql string }
	var all []entry
	var virtual []string
	for rs.Next() {
		var e entry
		if err := rs.Scan(&e.name, &e.sql); err != nil {
			_ = rs.Close()
			return nil, err
		}
		all = append(all, e)
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(e.sql)), "CREATE VIRTUAL TABLE") {
			virtual = append(virtual, e.name)
		}
	}
	if err := rs.Err(); err != nil {
		_ = rs.Close()
		return nil, err
	}
	_ = rs.Close()

	d := &contentDigester{db: db, tables: map[string]*contentTable{}}
	for _, e := range all {
		if skipContentTable(e.name, virtual) {
			continue
		}
		t, err := describeContentTable(ctx, db, e.name)
		if err != nil {
			return nil, err
		}
		d.tables[e.name] = t
		d.order = append(d.order, e.name)
	}
	return d, nil
}

func skipContentTable(name string, virtual []string) bool {
	if _, skip := contentSkipTables[name]; skip || strings.HasPrefix(name, "sqlite_") {
		return true
	}
	for _, v := range virtual {
		if name == v || strings.HasPrefix(name, v+"_") {
			return true
		}
	}
	return false
}

func describeContentTable(ctx context.Context, db contentQuerier, table string) (*contentTable, error) {
	fks := map[string][2]string{}
	rs, err := db.QueryContext(ctx, `SELECT "from", "table", COALESCE("to", '') FROM pragma_foreign_key_list(?)`, table)
	if err != nil {
		return nil, fmt.Errorf("store: content digest: foreign keys of %s: %w", table, err)
	}
	for rs.Next() {
		var from, to, toCol string
		if err := rs.Scan(&from, &to, &toCol); err != nil {
			_ = rs.Close()
			return nil, err
		}
		if toCol == "" {
			toCol = "id"
		}
		fks[from] = [2]string{to, toCol}
	}
	if err := rs.Err(); err != nil {
		_ = rs.Close()
		return nil, err
	}
	_ = rs.Close()

	rs, err = db.QueryContext(ctx, `SELECT name, UPPER(type), pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, fmt.Errorf("store: content digest: columns of %s: %w", table, err)
	}
	type info struct {
		name, typ string
		pk        int
	}
	var infos []info
	pks := 0
	for rs.Next() {
		var i info
		if err := rs.Scan(&i.name, &i.typ, &i.pk); err != nil {
			_ = rs.Close()
			return nil, err
		}
		if i.pk > 0 {
			pks++
		}
		infos = append(infos, i)
	}
	if err := rs.Err(); err != nil {
		_ = rs.Close()
		return nil, err
	}
	_ = rs.Close()

	t := &contentTable{name: table, byKey: map[string]map[string]int{}}
	for _, i := range infos {
		c := contentColumn{name: i.name}
		fk, isFK := fks[i.name]
		soft, isSoft := softRefs[table+"."+i.name]
		switch {
		case isFK && fk[0] == generationTable:
			c.drop = true
		case isFK:
			c.ref, c.key = fk[0], fk[1]
		case isSoft:
			c.ref, c.key = soft, "id"
		case contentDropColumns[table+"."+i.name] != "":
			c.drop = true
		case i.pk > 0 && pks == 1 && i.typ == "INTEGER":
			c.drop = true // the row's own id
		case isTimeColumn(i.name):
			c.drop = true
		case i.name == "index_run_id" || i.name == "run_id":
			c.drop = true // a generation the schema left undeclared
		}
		t.cols = append(t.cols, c)
	}
	return t, nil
}

func isTimeColumn(name string) bool {
	return strings.HasSuffix(name, "_unix") || strings.HasSuffix(name, "_at") || name == "mutation_seq"
}

// load reads every row of t into memory once.
func (d *contentDigester) load(ctx context.Context, t *contentTable) error {
	if t.raw != nil {
		return nil
	}
	quoted := make([]string, len(t.cols))
	for i, c := range t.cols {
		quoted[i] = quoteIdent(c.name)
	}
	rs, err := d.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s`, strings.Join(quoted, ", "), quoteIdent(t.name)))
	if err != nil {
		return fmt.Errorf("store: content digest: read %s: %w", t.name, err)
	}
	defer rs.Close()
	raw := [][]any{}
	for rs.Next() {
		vals := make([]any, len(t.cols))
		ptrs := make([]any, len(t.cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return err
		}
		raw = append(raw, vals)
	}
	if err := rs.Err(); err != nil {
		return err
	}
	t.raw = raw
	t.ident = make([]string, len(raw))
	t.active = make([]bool, len(raw))
	return nil
}

// rowIndex finds the row of table whose column key holds v, or -1.
func (d *contentDigester) rowIndex(ctx context.Context, table, key string, v any) (*contentTable, int, error) {
	t, ok := d.tables[table]
	if !ok {
		return nil, -1, nil
	}
	if err := d.load(ctx, t); err != nil {
		return nil, -1, err
	}
	idx, ok := t.byKey[key]
	if !ok {
		col := -1
		for i, c := range t.cols {
			if c.name == key {
				col = i
			}
		}
		if col < 0 {
			return nil, -1, fmt.Errorf("store: content digest: %s has no column %s", table, key)
		}
		idx = make(map[string]int, len(t.raw))
		for i, row := range t.raw {
			idx[encodeValue(row[col])] = i
		}
		t.byKey[key] = idx
	}
	i, ok := idx[encodeValue(v)]
	if !ok {
		return t, -1, nil
	}
	return t, i, nil
}

// identity is the content identity of row i of t: a hash of its encoding.
func (d *contentDigester) identity(ctx context.Context, t *contentTable, i int) (string, error) {
	if t.ident[i] != "" {
		return t.ident[i], nil
	}
	if t.active[i] {
		return "cycle", nil
	}
	t.active[i] = true
	enc, err := d.encodeRow(ctx, t, t.raw[i])
	t.active[i] = false
	if err != nil {
		return "", err
	}
	h := sha256.Sum256([]byte(t.name + "\x00" + enc))
	t.ident[i] = hex.EncodeToString(h[:16])
	return t.ident[i], nil
}

func (d *contentDigester) encodeRow(ctx context.Context, t *contentTable, row []any) (string, error) {
	var b strings.Builder
	for i, c := range t.cols {
		if c.drop {
			continue
		}
		b.WriteString(c.name)
		b.WriteByte('=')
		if c.ref != "" && row[i] != nil {
			rt, ri, err := d.rowIndex(ctx, c.ref, c.key, row[i])
			if err != nil {
				return "", err
			}
			if ri >= 0 {
				id, err := d.identity(ctx, rt, ri)
				if err != nil {
					return "", err
				}
				b.WriteString("r:" + c.ref + ":" + id)
			} else {
				b.WriteString("dangling:" + encodeValue(row[i]))
			}
		} else {
			b.WriteString(encodeValue(row[i]))
		}
		b.WriteByte('\x1f')
	}
	return b.String(), nil
}

func (d *contentDigester) encodedRows(ctx context.Context, table string) ([]string, error) {
	t := d.tables[table]
	if err := d.load(ctx, t); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(t.raw))
	for _, row := range t.raw {
		enc, err := d.encodeRow(ctx, t, row)
		if err != nil {
			return nil, err
		}
		out = append(out, enc)
	}
	sort.Strings(out)
	return out, nil
}

// encodeValue writes a scanned value with its type, so 1, '1' and NULL differ.
func encodeValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "n:"
	case int64:
		return "i:" + strconv.FormatInt(x, 10)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return "f:" + strconv.FormatInt(int64(x), 10)
		}
		return "f:" + strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return "t:" + x
	case []byte:
		return "b:" + hex.EncodeToString(x)
	case bool:
		if x {
			return "i:1"
		}
		return "i:0"
	default:
		return fmt.Sprintf("?:%v", x)
	}
}

func writeLen(h interface{ Write([]byte) (int, error) }, s string) {
	_, _ = h.Write([]byte(strconv.Itoa(len(s)) + ":"))
	_, _ = h.Write([]byte(s))
}
