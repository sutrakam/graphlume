package store

// SQL fragments for the integer columns of `edges` (migration 0031, gap K5).
//
// A reader that names an edge index with INDEXED BY, or filters a hot path on
// kind, reads `edges` itself and turns names into ids with these; any other
// reader can read edges_v, which has the old text columns.
//
// Every argument is a column or alias written in Go source, never caller text.

// SourceCompilerID is edge_sources.id of 'compiler', fixed by 0031 so the
// confidence promise can be a CHECK.
const SourceCompilerID = 1

// EdgeKindName is the kind name of the edge row aliased a ("" for no alias).
func EdgeKindName(a string) string {
	return "(SELECT name FROM edge_kinds WHERE id = " + col(a, "kind_id") + ")"
}

// EdgeSourceName is the source name of the edge row aliased a.
func EdgeSourceName(a string) string {
	return "(SELECT name FROM edge_sources WHERE id = " + col(a, "source_id") + ")"
}

// EdgeEvidenceFile is the evidence path of the edge row aliased a, ” when
// the edge names no file: edges_v.evidence_file.
func EdgeEvidenceFile(a string) string {
	return "COALESCE((SELECT path FROM files WHERE id = " + col(a, "evidence_file_id") + "), " +
		col(a, "evidence_path") + ", '')"
}

// EdgeKindIDIn is a condition on the edge row aliased a: its kind is one of n
// names bound as parameters. It keeps idx_edges_src/dst usable on their
// second column.
func EdgeKindIDIn(a string, n int) string {
	return col(a, "kind_id") + " IN (SELECT id FROM edge_kinds WHERE name IN (" + placeholders(n) + "))"
}

// EdgeKindIs is a condition on the edge row aliased a: its kind is the name
// given as SQL (a literal or a parameter).
func EdgeKindIs(a, name string) string {
	return col(a, "kind_id") + " = (SELECT id FROM edge_kinds WHERE name = " + name + ")"
}

// KindID and SourceID turn a name (a SQL expression) into its id; NULL when
// the name has never been written.
func KindID(name string) string   { return "(SELECT id FROM edge_kinds WHERE name = " + name + ")" }
func SourceID(name string) string { return "(SELECT id FROM edge_sources WHERE name = " + name + ")" }

// EvidenceFileID is the files.id of path (a SQL expression) in run (a SQL
// expression); NULL when the run holds no such file.
func EvidenceFileID(run, path string) string {
	return "(SELECT id FROM files WHERE index_run_id = " + run + " AND path = " + path + ")"
}

// EvidencePath is what edges.evidence_path holds for path in run: the path
// only when the run holds no file of that path.
func EvidencePath(run, path string) string {
	return "CASE WHEN " + path + " <> '' AND NOT EXISTS (SELECT 1 FROM files WHERE index_run_id = " + run +
		" AND path = " + path + ") THEN " + path + " END"
}

// EdgeAtFile is a condition on the edge row aliased a: its evidence is the
// file of path (a SQL expression) in run (a SQL expression), by id, or by
// path for an edge written while the run held no file of that path
// (evidence_path). Re-indexing a file that was added after such an edge must
// still delete it, as the match on the old text column did. Each side has an
// index: idx_edges_evidence and idx_edges_evidence_path.
func EdgeAtFile(a, run, path string) string {
	return "(" + col(a, "evidence_file_id") + " = " + EvidenceFileID(run, path) +
		" OR (" + col(a, "evidence_path") + " = " + path + " AND " + col(a, "index_run_id") + " = " + run + "))"
}

// EnsureEdgeKindSQL and EnsureEdgeSourceSQL add one name (one parameter)
// to its table when it is new. A writer that binds names to KindID and
// SourceID runs them first: a name with no row turns the insert into a NOT
// NULL failure or, under INSERT OR IGNORE, into a silently missing edge.
const (
	EnsureEdgeKindSQL   = `INSERT INTO edge_kinds (name) SELECT ?1 WHERE ?1 <> '' AND NOT EXISTS (SELECT 1 FROM edge_kinds WHERE name = ?1)`
	EnsureEdgeSourceSQL = `INSERT INTO edge_sources (name) SELECT ?1 WHERE ?1 <> '' AND NOT EXISTS (SELECT 1 FROM edge_sources WHERE name = ?1)`
)

func col(a, c string) string {
	if a == "" {
		return c
	}
	return a + "." + c
}

func placeholders(n int) string {
	b := make([]byte, 0, 2*n)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}
