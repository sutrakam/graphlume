package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// oracleDigestVersion prefixes every oracle digest and every section digest.
// Bump it when any section's field set or encoding changes.
const oracleDigestVersion = "github.com/sutrakam/graphlume/registry-oracle/v1"

// OracleOptions narrows what OracleDigest covers.
type OracleOptions struct {
	// ExcludeFiles leaves out every row a listed file owns: the file's own row,
	// its symbols, references, imports and side-table rows, and every edge
	// whose evidence is in it.
	ExcludeFiles map[string]bool
	// SkipSections leaves whole sections out, by name (OracleSectionNames).
	SkipSections map[string]bool
}

// OracleResult is an oracle digest and the per-section digests it is made of.
type OracleResult struct {
	Digest   string
	Sections map[string]string
	Rows     map[string]int
}

// Diff names the sections whose digests differ between a and b, sorted. A
// section present in only one of them counts as differing.
func (a OracleResult) Diff(b OracleResult) []string {
	var out []string
	for name, d := range a.Sections {
		if b.Sections[name] != d {
			out = append(out, name)
		}
	}
	for name := range b.Sections {
		if _, ok := a.Sections[name]; !ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// OracleDigest is the equivalence oracle: a stable sha256 over everything one
// run holds, the facts the v1 RegistryDigest covers plus reference outcomes,
// every side table and the derived tables, each as a section of its own so a
// mismatch names what differs.
//
// It is not RegistryDigest and never replaces it: that digest is stored at
// publish and compared across machines. This one is read
// by tests and measurement only, and costs a full scan of the run.
//
// The same three properties as RegistryDigest hold: rows are read in a total
// order over the hashed values; row ids are replaced by content identity (a
// file by its path, a symbol by path, fqn and position, a deployment unit by
// path, name and line); timestamps are not read. Every value is hashed
// length-prefixed.
func (r *Registry) OracleDigest(ctx context.Context, runID int64, opts OracleOptions) (OracleResult, error) {
	res := OracleResult{Sections: map[string]string{}, Rows: map[string]int{}}
	total := sha256.New()
	hashStr(total, oracleDigestVersion)
	for _, sec := range oracleSections {
		if opts.SkipSections[sec.name] {
			continue
		}
		h := sha256.New()
		hashStr(h, oracleDigestVersion)
		hashStr(h, sec.name)
		n := 0
		err := oracleScan(ctx, r.db, sec, runID, opts, func(vals []string) {
			n++
			hashInt(h, int64(len(vals)))
			for _, v := range vals {
				hashStr(h, v)
			}
		})
		if err != nil {
			return OracleResult{}, err
		}
		d := hex.EncodeToString(h.Sum(nil))
		res.Sections[sec.name] = d
		res.Rows[sec.name] = n
		hashStr(total, sec.name)
		hashStr(total, d)
	}
	res.Digest = hex.EncodeToString(total.Sum(nil))
	return res, nil
}

// OracleRows returns one section's rows, each as its hashed values joined by
// " | ", in hash order. For showing what differs, never for comparing.
func (r *Registry) OracleRows(ctx context.Context, runID int64, section string, opts OracleOptions) ([]string, error) {
	for _, sec := range oracleSections {
		if sec.name != section {
			continue
		}
		var out []string
		err := oracleScan(ctx, r.db, sec, runID, opts, func(vals []string) {
			out = append(out, strings.Join(vals, " | "))
		})
		return out, err
	}
	return nil, fmt.Errorf("registry: no oracle section %q", section)
}

// OracleSectionNames lists the sections: core ones hold facts an incremental
// pass must reproduce exactly; derived ones are recomputed summaries whose
// incremental rule is still open (README M15).
func OracleSectionNames() (core, derived []string) {
	for _, s := range oracleSections {
		if s.derived {
			derived = append(derived, s.name)
		} else {
			core = append(core, s.name)
		}
	}
	return core, derived
}

type oracleColKind int

const (
	ocPlain  oracleColKind = iota // hashed as its text value
	ocFile                        // a files.id: hashed as the file's path
	ocSymbol                      // a symbols.id: hashed as path, fqn, start line, start column
	ocUnit                        // an infra_units.id: hashed as path, name, start line
)

type oracleCol struct {
	name string
	kind oracleColKind
}

// oc builds a column list: "file:x", "sym:x" and "unit:x" mark id columns.
func oc(spec ...string) []oracleCol {
	out := make([]oracleCol, len(spec))
	for i, s := range spec {
		switch {
		case strings.HasPrefix(s, "file:"):
			out[i] = oracleCol{strings.TrimPrefix(s, "file:"), ocFile}
		case strings.HasPrefix(s, "sym:"):
			out[i] = oracleCol{strings.TrimPrefix(s, "sym:"), ocSymbol}
		case strings.HasPrefix(s, "unit:"):
			out[i] = oracleCol{strings.TrimPrefix(s, "unit:"), ocUnit}
		default:
			out[i] = oracleCol{s, ocPlain}
		}
	}
	return out
}

// rawOwner marks a raw section whose first selected column is the owning path.
const rawOwner = "#0"

type oracleSection struct {
	name    string
	table   string
	derived bool
	cols    []oracleCol
	// owner is the column whose file decides OracleOptions.ExcludeFiles; ""
	// means the section is never filtered.
	owner string
	// raw replaces the generated query: TEXT columns only, run id as ?1, a
	// total ORDER BY. covers names the tables it reads.
	raw    string
	covers []string
}

var oracleSections = []oracleSection{
	// Core: facts.
	{name: "files", table: "files", owner: "path",
		cols: oc("path", "language", "content_hash", "size_bytes", "parse_status", "parse_error", "detected_by")},
	{name: "symbols", table: "symbols", owner: "file_id",
		cols: oc("file:file_id", "fqn", "start_line", "start_col", "kind", "name", "end_line", "end_col",
			"signature", "doc", "exported", "confidence", "source", "param_count", "return_type", "flags")},
	// edges_v: the edge rows with their kind, source and evidence file as
	// text (migration 0031), so the digest does not depend on lookup ids.
	{name: "edges", table: "edges_v", owner: "evidence_file", covers: []string{"edges", "edge_kinds", "edge_sources"},
		cols: oc("sym:src_id", "sym:dst_id", "kind", "confidence", "evidence_file", "evidence_line", "evidence_col", "source", "detail")},
	{name: "references", table: "symbol_references", owner: "file_id",
		cols: oc("file:file_id", "name", "kind", "receiver", "receiver_kind", "start_line", "start_col", "end_line", "end_col",
			"arg_count", "sym:resolved_symbol_id", "resolution", "resolution_source", "external", "value_line", "value_col", "reassigns", "flags", "type_args")},
	{name: "imports", table: "file_imports", owner: "file_id", cols: oc("file:file_id", "path", "alias", "start_line", "scopes")},
	{name: "table_accesses", table: "table_accesses", owner: "file_id",
		cols: oc("file:file_id", "table_name", "access", "verb", "sym:src_symbol_id", "start_line", "certain", "sym:bound_symbol_id", "binding")},
	{name: "config_usages", table: "config_usages", owner: "file_id",
		cols: oc("file:file_id", "key_name", "mechanism", "sym:src_symbol_id", "start_line", "sym:bound_symbol_id", "binding")},
	{name: "client_calls", table: "client_calls", owner: "file_id",
		cols: oc("file:file_id", "method", "path", "client", "sym:src_symbol_id", "start_line", "dynamic", "confidence", "sym:bound_symbol_id", "binding")},
	{name: "infra_units", table: "infra_units", owner: "file_id",
		cols: oc("file:file_id", "sym:symbol_id", "name", "unit_type", "format", "image", "build_context", "dockerfile", "final", "start_line")},
	{name: "infra_ports", table: "infra_ports", owner: "unit_id",
		cols: oc("unit:unit_id", "container_port", "published_port", "protocol", "name", "raw", "start_line")},
	{name: "infra_keys", table: "infra_keys", owner: "file_id",
		cols: oc("file:file_id", "unit:unit_id", "key_set", "key_set_type", "sym:symbol_id", "name", "from_source", "ref", "secret", "start_line")},
	{name: "infra_env_from", table: "infra_env_from", owner: "unit_id",
		cols: oc("unit:unit_id", "kind", "name", "prefix", "optional", "start_line")},
	{name: "infra_limits", table: "infra_limits", owner: "unit_id", cols: oc("unit:unit_id", "resource", "request_qty", "limit_qty")},
	{name: "infra_problems", table: "infra_problems", owner: "file_id", cols: oc("file:file_id", "format", "reason", "start_line")},
	{name: "generated_from", table: "generated_from", owner: "file_id",
		cols: oc("file:file_id", "ordinal", "generator", "source_path", "marker_line", "source_line")},
	{name: "schema_columns", table: "schema_columns", owner: "file_id",
		cols: oc("file:file_id", "table_name", "column_name", "data_type", "origin", "operation", "framework", "confidence", "caveat", "start_line")},
	{name: "files_fts", owner: rawOwner, covers: []string{"files_fts", "files_fts_map", "file_blobs"}, raw: `
		SELECT f.path, COALESCE(x.path,''), COALESCE(gl_file_blob(fb.zstd, fb.raw_len),''), COALESCE(x.expanded,'')
		  FROM files_fts_map m
		  JOIN files f ON f.id = m.file_id
		  JOIN files_fts x ON x.rowid = m.fts_rowid
		  LEFT JOIN file_blobs fb ON fb.file_id = m.file_id
		 WHERE f.index_run_id = ?1
		 ORDER BY 1, 2, 3, 4`},

	// Derived: recomputed summaries and provenance.
	{name: "edge_priors", table: "edges_v", derived: true, owner: "evidence_file",
		cols: oc("sym:src_id", "sym:dst_id", "kind", "evidence_file", "evidence_line", "evidence_col", "prior_confidence", "prior_source", "prior_detail")},
	// edge_withdrawals records heuristic edges withdrawn by a compiler index for
	// accuracy/precision reporting, so it is provenance like edge_priors.
	{name: "edge_withdrawals", table: "edge_withdrawals", derived: true, owner: "evidence_file",
		cols: oc("sym:src_id", "sym:dst_id", "kind", "evidence_file", "evidence_line", "confidence", "source", "reason")},
	{name: "reference_priors", table: "symbol_references", derived: true, owner: "file_id",
		cols: oc("file:file_id", "name", "kind", "start_line", "start_col", "prior_resolution")},
	{name: "file_edges", table: "file_edges", derived: true, owner: "src_file_id",
		cols: oc("file:src_file_id", "file:dst_file_id", "kind", "confidence", "n")},
	{name: "file_symbols", table: "file_symbols", derived: true, owner: "file_id", cols: oc("file:file_id", "n")},
	{name: "dep_file_dirs", table: "dep_file_dirs", derived: true, owner: "file_id", cols: oc("file:file_id", "dir", "is_test")},
	{name: "dep_dir_edges", table: "dep_dir_edges", derived: true, cols: oc("src_dir", "dst_dir", "rank_all", "rank_nontest")},
	{name: "dep_file_out", table: "dep_file_out", derived: true, owner: "file_id", cols: oc("file:file_id", "edges")},
	{name: "dep_symbol_fanout", table: "dep_symbol_fanout", derived: true, owner: "src_id",
		cols: oc("sym:src_id", "n_low", "n_medium", "n_high", "n_exact")},
	// route_guards is written by the run-wide route guard pass from source
	// text, like the binders' edges.
	{name: "route_guards", table: "route_guards", derived: true, owner: "file_path",
		cols: oc("sym:endpoint_id", "ord", "scope", "name", "written", "file_path", "line", "confidence", "sym:guard_id")},
	{name: "run_stats", table: "run_stats", derived: true, cols: oc("valid", "by_compiler", "unreferenced")},
	{name: "run_language_stats", table: "run_language_stats", derived: true,
		cols: oc("language", "files", "definitions", "relationships", "hierarchy", "total", "resolved", "ambiguous", "unresolved", "ignored", "pending")},
	{name: "compiler_coverage", table: "compiler_coverage", derived: true, owner: "file_id", cols: oc("file:file_id", "tool")},
	{name: "coverage_files", table: "coverage_files", derived: true, owner: "path", cols: oc("path", "content_hash")},
	{name: "coverage_imports", table: "coverage_imports", derived: true,
		cols: oc("content_hash", "format", "git_revision", "files_matched", "files_unmatched")},
	{name: "symbol_coverage", table: "symbol_coverage", derived: true, owner: "symbol_id",
		cols: oc("sym:symbol_id", "covered_lines", "total_lines", "max_hits")},
	{name: "symbol_embeddings", derived: true, owner: rawOwner, covers: []string{"symbol_embeddings"}, raw: `
		SELECT sf.path, s.fqn, CAST(s.start_line AS TEXT), CAST(s.start_col AS TEXT), hex(e.text_hash)
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		  JOIN files sf ON sf.id = s.file_id
		 WHERE s.index_run_id = ?1
		 ORDER BY 1, 2, 3, 4, 5`},
}

// oracleIgnoredTables are schema tables no section reads, each with the reason.
// FTS5 shadow tables (files_fts_*, defs_fts_*) are excused by prefix.
var oracleIgnoredTables = map[string]string{
	"index_runs":          "run bookkeeping: ids, timestamps, counters and the stored registry digest",
	"schema_migrations":   "schema bookkeeping, identical for every index one binary writes",
	"deferred_schema":     "indexes and triggers a bulk load set aside; empty once a run is published",
	"file_rollup_dirty":   "a work queue the rollup drains; its rows are not facts",
	"graph_change_log":    "which files recent passes changed, for patching snapshots; not facts",
	"graph_change_count":  "how many writes recent passes made, for keying snapshots; not facts",
	"graph_vector_change": "which files recent vector writes changed, for patching snapshots; not facts",
	"defs_fts":            "contentless: the text cannot be read back; it is rebuilt from files_fts",
	"semantic_meta":       "model settings, not facts about the repository",
	"index_stamp":         "this machine's mark on the index (a random nonce and its MAC), different on every machine",
	"invariants":          "written by people (graphlume invariants), not by indexing",
	"llm_notes":           "written by an agent through the annotate action (labelled llm), not by indexing; never an edge",
	"agent_notes":         "written by an agent through the note action (framed agent note, unverified), not by indexing; never an edge",
	"agent_notes_fts":     "the words of agent_notes, kept by its triggers",
	"resolve_queue":       "incremental re-resolution work queue; its rows are not repository facts",
	"proof_staging":       "a compiler import's verdicts while they are computed; empty between imports",
	"scip_symbol_keys":    "which definition a compiler symbol named when its document was fresh; join bookkeeping that depends on when a document was last read, not a repository fact",
	"resolve_owed":        "deferred run-wide pass flags for incremental re-resolution; bookkeeping, not repository facts",
	"file_import_targets": "which files each file's imports resolved to at its last resolve, kept for the v2 selection; a function of what was last resolved, not a repository fact",
	"file_hashes":         "what the incremental selection compared last pass; the v1 engine does not write it, so it differs between paths that hold the same facts",
	"receiver_segments":   "an over-approximating lookup of receivers by name segment; derived from symbol_references, may hold receivers that are gone",
	"import_segments":     "an over-approximating lookup of imports by name segment; derived from file_imports, may hold imports that are gone",
	"segment_index_built": "whether the run's segment lookups are built; bookkeeping, not a repository fact",
	"compiler_imports":    "which cached compiler indexes a run's proof came from, and a digest of that proof; bookkeeping for skipping a re-import, not a repository fact",
	"external_sites":      "call positions the Go type check proved leave the repository; a verdict of the compiler pass, present only where it ran, so it differs between paths that hold the same facts",
	"symbols_v":           "a view of the committed run over its table, for the graph tool; derived, so its rows are already hashed through the table's own section",
	"files_v":             "a view of the committed run over its table, for the graph tool; derived, so its rows are already hashed through the table's own section",
	"references_v":        "a view of the committed run over its table, for the graph tool; derived, so its rows are already hashed through the table's own section",
	"file_edges_v":        "a view of the committed run over its table, for the graph tool; derived, so its rows are already hashed through the table's own section",
	"file_symbols_v":      "a view of the committed run over its table, for the graph tool; derived, so its rows are already hashed through the table's own section",
	"committed_edges_v":   "a view of the committed run over its table, for the graph tool; derived, so its rows are already hashed through the table's own section",
	"unresolved_names":    "a view over symbol_references (unresolved, non-external calls); derived, so its rows are already hashed through the references section",
	"unresolved_members":  "a view over symbol_references (unresolved or ambiguous, non-external calls on a receiver); derived, so its rows are already hashed through the references section",
	"run_file_stats":      "each file's share of run_language_stats, which is its sum; the shares are rows of file ids and the sum is compared",
	"run_stats_dirty":     "a work queue the figures refresh drains; its rows are not facts",
	"parse_clock_stops":   "how many parses in a row the wall clock stopped on a file's content; a verdict about machine speed kept to stop re-reading a too-slow file, not a repository fact",
	"pending_changes":     "the changed files an incremental pass has not applied yet; empty once a pass finishes, bookkeeping, not a repository fact",
}

// oracleIgnoredColumns are columns of section tables no section hashes. "*"
// applies to every table.
var oracleIgnoredColumns = map[string][]string{
	"*": {"id", "index_run_id"},
	// mod_time_unix and extractor_version: which build read the file, not
	// what it holds. file_row_digest: a hash of the file's rollup rows,
	// which name files by row id; bookkeeping for skipping a write.
	"files": {"mod_time_unix", "extractor_version", "file_row_digest"},
	// unreferenced: an update leaves it not computed (-1), a full count
	// stores the number; per_file: whether the shares exist.
	"run_stats":        {"computed_unix", "unreferenced", "per_file"},
	"coverage_imports": {"imported_unix"},
	"edge_withdrawals": {"withdrawn_unix"},
	// Bookkeeping: stable_key and name_fold are pure functions of the name and
	// file, sig_hash and body_hash of the file's bytes, all of which the digest
	// already holds.
	"symbols": {"stable_key", "name_fold", "sig_hash", "body_hash"},
}

// build returns the section's query and the index of the owner path among
// the selected columns (-1 when the section is never filtered).
func (s oracleSection) build() (string, int) {
	if s.raw != "" {
		if s.owner == rawOwner {
			return s.raw, 0
		}
		return s.raw, -1
	}
	var sel, joins []string
	owner := -1
	for i, c := range s.cols {
		if c.name == s.owner {
			owner = len(sel)
		}
		switch c.kind {
		case ocPlain:
			sel = append(sel, fmt.Sprintf("COALESCE(CAST(t.%s AS TEXT),'')", c.name))
		case ocFile:
			a := fmt.Sprintf("f%d", i)
			joins = append(joins, fmt.Sprintf("LEFT JOIN files %s ON %s.id = t.%s", a, a, c.name))
			sel = append(sel, fmt.Sprintf("COALESCE(%s.path,'')", a))
		case ocSymbol:
			sa, fa := fmt.Sprintf("s%d", i), fmt.Sprintf("sf%d", i)
			joins = append(joins, fmt.Sprintf("LEFT JOIN symbols %s ON %s.id = t.%s LEFT JOIN files %s ON %s.id = %s.file_id",
				sa, sa, c.name, fa, fa, sa))
			sel = append(sel,
				fmt.Sprintf("COALESCE(%s.path,'')", fa),
				fmt.Sprintf("COALESCE(%s.fqn,'')", sa),
				fmt.Sprintf("COALESCE(CAST(%s.start_line AS TEXT),'')", sa),
				fmt.Sprintf("COALESCE(CAST(%s.start_col AS TEXT),'')", sa))
		case ocUnit:
			ua, fa := fmt.Sprintf("u%d", i), fmt.Sprintf("uf%d", i)
			joins = append(joins, fmt.Sprintf("LEFT JOIN infra_units %s ON %s.id = t.%s LEFT JOIN files %s ON %s.id = %s.file_id",
				ua, ua, c.name, fa, fa, ua))
			sel = append(sel,
				fmt.Sprintf("COALESCE(%s.path,'')", fa),
				fmt.Sprintf("COALESCE(%s.name,'')", ua),
				fmt.Sprintf("COALESCE(CAST(%s.start_line AS TEXT),'')", ua))
		}
	}
	order := make([]string, len(sel))
	for i := range sel {
		order[i] = strconv.Itoa(i + 1)
	}
	q := "SELECT " + strings.Join(sel, ", ") + " FROM " + s.table + " t " + strings.Join(joins, " ") +
		" WHERE t.index_run_id = ?1 ORDER BY " + strings.Join(order, ", ")
	return q, owner
}

// oracleScan calls fn with each row of sec, in hash order, after the
// ExcludeFiles filter. A section whose table the schema lacks has no rows.
func oracleScan(ctx context.Context, q queryer, sec oracleSection, runID int64, opts OracleOptions, fn func([]string)) error {
	tables := sec.covers
	if sec.table != "" {
		tables = []string{sec.table}
	}
	for _, t := range tables {
		var n int
		if err := q.QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_schema WHERE type IN ('table', 'view') AND name = ?`, t).Scan(&n); err != nil {
			return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
		}
		if n == 0 {
			return nil
		}
	}
	query, owner := sec.build()
	rows, err := q.QueryContext(ctx, query, runID)
	if err != nil {
		return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
	}
	vals := make([]string, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("registry: oracle %s: scan: %w", sec.name, err)
		}
		if owner >= 0 && opts.ExcludeFiles[vals[owner]] {
			continue
		}
		fn(vals)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
	}
	return nil
}
