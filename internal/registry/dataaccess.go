package registry

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Binding staged table accesses to table symbols.
//
// This is the second half of the pattern migration 0001 describes: extraction
// stages an access naming a table by string, and this pass turns it into an
// edge once the whole repository has been seen and the table's node — if there
// is one — exists.
//
// The interesting case is the one that does NOT bind. A query against a table
// no migration in this repository declares is not an error and not a gap in the
// analysis: it is a service reading a database somebody else owns, which is the
// normal shape of a microservice estate. Those accesses stay recorded and are
// reported as unbound, because "this service writes a table we do not own" is a
// question worth answering and dropping the row would make it unanswerable.

// AccessBindStats reports one binding pass.
type AccessBindStats struct {
	// Total is every staged access considered.
	Total int64
	// Bound produced an edge to a table declared in this repository.
	Bound int64
	// Unbound named a table nothing here declares — usually a table owned by
	// another service.
	Unbound int64
	// Edges is how many edges were written. Lower than Bound whenever several
	// statements in one function touch the same table the same way, which is
	// ordinary in a repository method.
	Edges int64
	// UnboundTables is a bounded, sorted sample of the table names that did not
	// bind, so the number above can be acted on.
	UnboundTables []string
	// Models counts accesses through an ORM model declared in another file;
	// ModelsBound is how many of them resolved to the table that model
	// declares. The rest name a class no file here maps to a table, or one
	// that two files map to different tables.
	Models, ModelsBound int64
}

// maxUnboundSamples bounds the retained sample.
const maxUnboundSamples = 25

// accessEdgeKind maps an access mode to the edge it justifies.
//
// READ_WRITE becomes two edges rather than one blended kind. The graph's whole
// value here is that "what writes this table" is answerable separately from
// "what reads it", and a combined kind would force every consumer to
// re-interpret it.
func accessEdgeKinds(access string) []model.EdgeKind {
	switch access {
	case "READ":
		return []model.EdgeKind{model.EdgeReads}
	case "WRITE":
		return []model.EdgeKind{model.EdgeWrites}
	case "READ_WRITE":
		return []model.EdgeKind{model.EdgeReads, model.EdgeWrites}
	case "DDL":
		// A migration DEFINES the table rather than using it. Recording it as a
		// write would put "the schema migration" in the answer to "what writes
		// this table at run time", which is not what the asker meant.
		return []model.EdgeKind{model.EdgeDependsOn}
	default:
		// UNKNOWN: the statement was recognised as SQL but not classified. It
		// touches the table somehow, and DEPENDS_ON is the honest claim.
		return []model.EdgeKind{model.EdgeDependsOn}
	}
}

// BindTableAccesses resolves staged accesses into edges.
//
// Idempotent: re-running it after new files are indexed rebinds everything and
// writes only edges that are missing, so it is safe to call from both a full
// index and an incremental update.
func (r *Registry) BindTableAccesses(ctx context.Context, runID int64) (AccessBindStats, error) {
	return r.bindTableAccesses(ctx, runID, nil, false)
}

// BindTableAccessesIn binds the table accesses of the given files only, for an
// incremental pass in which no table declaration changed.
func (r *Registry) BindTableAccessesIn(ctx context.Context, runID int64, fileIDs []int64) (AccessBindStats, error) {
	return r.bindTableAccesses(ctx, runID, fileIDs, true)
}

func (r *Registry) bindTableAccesses(ctx context.Context, runID int64, fileIDs []int64, scoped bool) (AccessBindStats, error) {
	var st AccessBindStats

	tables, err := r.tableSymbols(ctx, runID)
	if err != nil {
		return st, err
	}

	q := `
		SELECT id, table_name, access, verb, COALESCE(src_symbol_id, 0),
		       start_line, certain, file_id, COALESCE(bound_symbol_id, 0)
		  FROM table_accesses
		 WHERE index_run_id = ?`
	args := []any{runID}
	if scoped {
		q += ` AND file_id IN (SELECT value FROM json_each(?))`
		args = append(args, jsonIDs(fileIDs))
	}
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return st, fmt.Errorf("registry: read table accesses: %w", err)
	}
	defer func() { _ = rows.Close() }()

	filePaths, err := r.filePaths(ctx, runID)
	if err != nil {
		return st, err
	}
	models, inherited, err := r.ormModels(ctx, runID)
	if err != nil {
		return st, err
	}
	modules, err := r.goModulePaths(ctx, runID)
	if err != nil {
		return st, err
	}
	if changed, err := r.settleConventionTables(ctx, runID, models, inherited, modules); err != nil {
		return st, err
	} else if changed {
		if tables, err = r.tableSymbols(ctx, runID); err != nil {
			return st, err
		}
	}
	prismaTables, err := r.prismaModels(ctx, runID)
	if err != nil {
		return st, err
	}
	clients, err := r.packageImporters(ctx, runID, "knex")
	if err != nil {
		return st, err
	}

	var (
		bindings []accessBinding
		edges    []model.Edge
		unbound  = map[string]struct{}{}
	)

	for rows.Next() {
		var (
			id, srcID, fileID, was int64
			table, access          string
			verb                   string
			line, certain          int
		)
		if err := rows.Scan(&id, &table, &access, &verb, &srcID, &line, &certain, &fileID, &was); err != nil {
			return st, err
		}
		st.Total++
		row := accessBinding{id: id, was: was, src: srcID, file: fileID, line: line}

		// A model declared in another file: resolve it to the table that
		// model's own file declares.
		viaModel, weak := "", false
		family := ormFamily(verb)
		if class, def, pkg, ok := model.ParseConventionRef(table); ok {
			// The type's own TableName, or else the ORM's default name: a
			// convention, bound as low as when the file is read alone.
			table = def
			if stated, how := models.resolveGo(pkg, class, filePaths[fileID], modules); stated != "" {
				st.Models++
				table, viaModel = stated, how
			}
		} else if ref, ok := model.ParseInheritRef(table); ok {
			st.Models++
			resolved := inherited.of(filePaths[fileID], table)
			if resolved == "" {
				bindings = append(bindings, row)
				continue
			}
			table, viaModel, weak = resolved, "ORM model "+ref.Class+", through the model it inherits from", true
		} else if mod, class, isRef := model.ParseEntityRef(table); isRef {
			st.Models++
			resolved, how, byConvention := "", "", false
			switch family {
			case "knex":
				// `db("tags")` on a name imported from another module: the
				// table is the literal, and it counts only when that module
				// is one that makes the knex instance.
				if clients.imports(mod, filePaths[fileID], "knex") {
					resolved, how = class, "knex instance imported from "+mod
				}
			case "prisma":
				// `db.post.delete` on a client imported under another name:
				// a table only when the schema declares the model.
				if mapped := prismaTables[prismaModelKey(class)]; mapped != "" {
					resolved, how, byConvention = mapped, "Prisma model "+class+" through a client imported from "+mod, true
				}
			default:
				resolved, how, byConvention = models.resolve(mod, class, filePaths[fileID], family)
			}
			if resolved == "" {
				// Counted in Models - ModelsBound, not in Unbound: it names a
				// class, not a table another service owns.
				bindings = append(bindings, row)
				continue
			}
			table, viaModel, weak = resolved, how, byConvention
		} else if family == "prisma" && verb != prismaModelVerb {
			// `prisma.userProfile` names the model; the schema's @@map names its
			// table. Without this a mapped model was two tables, the mapped one
			// the schema declares and the model's own name every query binds to.
			if mapped := prismaTables[prismaModelKey(table)]; mapped != "" {
				// A typed client call on a model the schema declares is as
				// sure as a literal table name.
				viaModel = "Prisma model " + table + " declared in the schema"
				table = mapped
			}
		}

		tableID, ok := tables[strings.ToLower(table)]
		if !ok {
			st.Unbound++
			if len(unbound) < maxUnboundSamples {
				unbound[strings.ToLower(table)] = struct{}{}
			}
			bindings = append(bindings, row)
			continue
		}
		st.Bound++
		if viaModel != "" {
			st.ModelsBound++
		}
		bindings = append(bindings, row.to(tableID))

		if srcID == 0 {
			// The statement sits outside every definition — a migration's top
			// level. The table node exists and is bound; there is simply no
			// source symbol for an edge to start from.
			continue
		}

		conf := model.ConfidenceHigh
		detail := verb + " (literal SQL)"
		if viaModel != "" {
			// The verb is read from the source; the table comes from the
			// model's __tablename__ in another file. Matched through the
			// import path it is as sure as a literal; matched by class name
			// alone it is one step weaker.
			detail = verb + " (" + viaModel + ")"
			if weak {
				conf = model.ConfidenceMedium
			}
		}
		if certain == 0 && viaModel == "" {
			// A run-time fragment. The table is real and the verb is real; what
			// is uncertain is whether this exact statement ever executes as
			// written, so the claim is weakened rather than dropped.
			conf = model.ConfidenceLow
			detail = verb + " (dynamically assembled SQL)"
		}

		for _, kind := range accessEdgeKinds(access) {
			edges = append(edges, model.Edge{
				SrcID: srcID, DstID: tableID, Kind: kind, Confidence: conf,
				Evidence: model.Evidence{
					FilePath: filePaths[fileID],
					Range:    model.Range{Start: model.Position{Line: line}},
					Source:   model.SourceSourceCode,
					Detail:   detail,
				},
			})
		}
	}
	if err := rows.Err(); err != nil {
		return st, err
	}

	if err := r.dropReboundEdges(ctx, bindings, model.KindTable, `'READS','WRITES','DEPENDS_ON'`); err != nil {
		return st, err
	}
	written, err := r.AddResolvedEdges(ctx, runID, edges)
	if err != nil {
		return st, err
	}
	// What LANDED, not what was built. Several statements in one method against
	// one table produce identical edges, and INSERT OR IGNORE drops the
	// repeats — reporting len(edges) counted them anyway.
	st.Edges = int64(written)

	if err := r.markBindings(ctx, bindings); err != nil {
		return st, err
	}

	for t := range unbound {
		st.UnboundTables = append(st.UnboundTables, t)
	}
	sortStrings(st.UnboundTables)
	return st, nil
}

// tableSymbols indexes the run's declared tables by name.
func (r *Registry) tableSymbols(ctx context.Context, runID int64) (map[string]int64, error) {
	// ORDER BY is load-bearing, not tidiness. "First declaration wins" needs a
	// definition of first, and an unordered SELECT does not supply one: row order
	// follows the query plan over ids the PARALLEL indexing pass assigned, so
	// which file won varied between runs of the same tree.
	//
	// A table created in one migration file and named again by a CREATE INDEX
	// in another carries two symbols of one name. Runs disagreed about
	// which one every READS and WRITES edge pointed at — 40+ edges moving between
	// two otherwise identical runs, and two table nodes alternately orphaned.
	// That is a breach of the determinism guarantee the whole product rests on:
	// a re-index produced a different graph from the same bytes.
	//
	// Ordering by path then line makes "first" mean first in the migration
	// sequence, which is where the CREATE TABLE lives — so the canonical node is
	// also the correct one. `id` is the final tiebreak so the result is total
	// even for two declarations at one location.
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ? AND s.kind IN ('endpoint', 'event', 'table', 'package')
		 ORDER BY f.path, s.start_line, s.id`,
		runID, string(model.KindTable))
	if err != nil {
		return nil, fmt.Errorf("registry: read table symbols: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]int64{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		// First declaration wins. A table created in one migration and altered
		// in three later ones must be ONE node, or every question about it
		// splits four ways.
		if _, ok := out[strings.ToLower(name)]; !ok {
			out[strings.ToLower(name)] = id
		}
	}
	return out, rows.Err()
}

// DeclaredTables maps each table a run declares (a TABLE symbol: a migration's
// CREATE TABLE, an ORM entity) to its canonical symbol, by lower-case name.
// A declared table no code reads or writes is in it and not in
// TableUsageReport.
func (r *Registry) DeclaredTables(ctx context.Context, runID int64) (map[string]int64, error) {
	return r.tableSymbols(ctx, runID)
}

func (r *Registry) filePaths(ctx context.Context, runID int64) (map[int64]string, error) {
	return filePathsFrom(ctx, r.db, runID)
}

// filePathsFrom is filePaths through q, a connection or a transaction.
func filePathsFrom(ctx context.Context, q rowsQuerier, runID int64) (map[int64]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, path FROM files WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: read file paths: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		out[id] = path
	}
	return out, rows.Err()
}

// accessBinding is one staged access and the table it resolved to (0 = none).
//
// was is what the row was bound to before this pass (0: nothing), and src,
// file and line are where its edges start and are evidenced (dropReboundEdges).
type accessBinding struct {
	id      int64
	boundTo int64

	was, src, file int64
	line           int
}

// to is the row bound to target.
func (b accessBinding) to(target int64) accessBinding {
	b.boundTo = target
	return b
}

// dropReboundEdges removes the edges of the rows bound to something else than
// before, for the binder to write again: those of the given kinds (a constant
// SQL list) from the row's definition, evidenced at the row's line, to a symbol
// of kind target. A binder only adds what is missing, so without this a row
// that moved kept its old edge beside the new one: a table declared again in an
// earlier file, or a call a second route now matches, left an updated index
// with edges a new one does not have. Rows that share a line share its edges,
// and the binder has read every row of the file, so the ones that did not move
// are written back.
func (r *Registry) dropReboundEdges(ctx context.Context, bindings []accessBinding, target model.EntityKind, kinds string) error {
	var moved []accessBinding
	for _, b := range bindings {
		if b.src != 0 && b.was != b.boundTo {
			moved = append(moved, b)
		}
	}
	if len(moved) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: drop rebound edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	//nolint:gosec // G202: kinds is the caller's constant list
	stmt, err := tx.PrepareContext(ctx, `
		DELETE FROM edges
		 WHERE src_id = ? AND kind_id IN (SELECT id FROM edge_kinds WHERE name IN (`+kinds+`))
		   AND evidence_file_id = ? AND evidence_line = ?
		   AND source_id = (SELECT id FROM edge_sources WHERE name = 'source_code')
		   AND EXISTS (SELECT 1 FROM symbols s WHERE s.id = edges.dst_id AND s.kind = ?)`)
	if err != nil {
		return fmt.Errorf("registry: drop rebound edges: prepare: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, b := range moved {
		if _, err := stmt.ExecContext(ctx, b.src, b.file, b.line, string(target)); err != nil {
			return fmt.Errorf("registry: drop rebound edges: row %d: %w", b.id, err)
		}
	}
	return tx.Commit()
}

func (r *Registry) markBindings(ctx context.Context, bindings []accessBinding) error {
	return r.writeBindings(ctx, "bindings",
		`UPDATE table_accesses SET bound_symbol_id = ?, binding = ? WHERE id = ?`, bindings)
}

// writeBindings records each staged row's outcome with update, a statement
// taking (bound symbol id or NULL, "bound" or "unbound", row id), all in one
// write transaction. what names the rows in an error.
//
// The table is in the statement, which each caller passes as a constant, so no
// SQL identifier is ever built from a variable.
func (r *Registry) writeBindings(ctx context.Context, what, update string, bindings []accessBinding) error {
	if len(bindings) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: mark %s: begin: %w", what, err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, update)
	if err != nil {
		return fmt.Errorf("registry: mark %s: prepare: %w", what, err)
	}
	defer func() { _ = stmt.Close() }()

	for _, b := range bindings {
		var target any
		status := "unbound"
		if b.boundTo > 0 {
			target = b.boundTo
			status = "bound"
		}
		if _, err := stmt.ExecContext(ctx, target, status, b.id); err != nil {
			return fmt.Errorf("registry: mark %s, row %d: %w", what, b.id, err)
		}
	}
	return tx.Commit()
}

// TableUsage is one table and how the repository uses it.
type TableUsage struct {
	SymbolID int64  `json:"symbol_id"`
	Table    string `json:"table"`
	// Declared is false for a table only ever named by a query — one this
	// repository uses but does not own.
	Declared  bool `json:"declared"`
	Readers   int  `json:"readers"`
	Writers   int  `json:"writers"`
	Accesses  int  `json:"accesses"`
	Uncertain int  `json:"uncertain"`
}

// TableUsageReport summarises every table the run knows about.
//
// Reads the staged accesses rather than the edges, deliberately: an access that
// bound to no table has no edge, and those are exactly the rows that answer
// "which databases does this service touch that it does not own".
func (r *Registry) TableUsageReport(ctx context.Context, runID int64) ([]TableUsage, error) {
	return r.TableUsageReportWithin(ctx, runID, "")
}

// TableUsageReportWithin is TableUsageReport counting only the accesses made
// by files in within, a file or a directory ("services/billing/"), the way
// EdgeFilter.Within reads it. A table no file there touches is not listed.
// Empty within is the whole run.
//
// An access is listed under the table it was bound to: a use staged as a
// reference to an ORM model (model.EntityRef) or as a Prisma model name is
// the mapped table's, not a second table. A reference no declared model
// answers is a class name, not a table, and is not listed: reporting it as a
// table "another service owns" would be an invention.
func (r *Registry) TableUsageReportWithin(ctx context.Context, runID int64, within string) ([]TableUsage, error) {
	from := `table_accesses a`
	where, wargs := withinColumnSQL("f.path", within)
	if where != "" {
		from = `table_accesses a JOIN files f ON f.id = a.file_id`
	}
	args := append([]any{runID}, wargs...)
	// The canonical name of each declared table, by symbol: an access is
	// listed under the table it was bound to.
	declared, err := r.tableSymbols(ctx, runID)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(declared))
	for name, id := range declared {
		names[id] = name
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT a.table_name,
		       COALESCE(a.bound_symbol_id, 0),
		       SUM(CASE WHEN a.access IN ('READ','READ_WRITE') THEN 1 ELSE 0 END),
		       SUM(CASE WHEN a.access IN ('WRITE','READ_WRITE') THEN 1 ELSE 0 END),
		       COUNT(*),
		       SUM(CASE WHEN a.certain = 0 THEN 1 ELSE 0 END)
		  FROM `+from+`
		 WHERE a.index_run_id = ?`+where+`
		 GROUP BY a.table_name, a.bound_symbol_id
		 ORDER BY COUNT(*) DESC, a.table_name`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: table usage: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []TableUsage
	at := map[int64]int{}         // bound table symbol -> its row in out
	unboundAt := map[string]int{} // unbound model's label -> its row in out
	merged := false
	for rows.Next() {
		var u TableUsage
		var boundID sql.NullInt64
		if err := rows.Scan(&u.Table, &boundID, &u.Readers, &u.Writers, &u.Accesses, &u.Uncertain); err != nil {
			return nil, err
		}
		mod, class, isRef := model.ParseEntityRef(u.Table)
		if _, def, _, ok := model.ParseConventionRef(u.Table); ok {
			// Unbound, it is still a use of the ORM's default table.
			u.Table, isRef = def, false
		}
		if boundID.Valid && boundID.Int64 > 0 {
			u.SymbolID = boundID.Int64
			u.Declared = true
			if name, ok := names[boundID.Int64]; ok {
				u.Table = name
			}
			if i, seen := at[u.SymbolID]; seen {
				out[i].Readers += u.Readers
				out[i].Writers += u.Writers
				out[i].Accesses += u.Accesses
				out[i].Uncertain += u.Uncertain
				merged = true
				continue
			}
			at[u.SymbolID] = len(out)
		} else if isRef {
			// A model no file here declares a table for. A guess (a
			// capitalised name, or a convention's table) was never known to
			// be a model and is not listed; a model the file imports is,
			// once, named as a model and not as a table of its own.
			if strings.HasPrefix(mod, ormGuessModule) || strings.HasPrefix(mod, ormFallbackPrefix) {
				continue
			}
			u.Table = strings.ToLower(class) + unboundModelNote
			if i, seen := unboundAt[u.Table]; seen {
				out[i].Readers += u.Readers
				out[i].Writers += u.Writers
				out[i].Accesses += u.Accesses
				out[i].Uncertain += u.Uncertain
				merged = true
				continue
			}
			unboundAt[u.Table] = len(out)
		} else if i, seen := unboundAt[u.Table]; seen {
			// One table named by its text and by a model's default name.
			out[i].Readers += u.Readers
			out[i].Writers += u.Writers
			out[i].Accesses += u.Accesses
			out[i].Uncertain += u.Uncertain
			merged = true
			continue
		} else {
			unboundAt[u.Table] = len(out)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if merged {
		sort.SliceStable(out, func(a, b int) bool {
			if out[a].Accesses != out[b].Accesses {
				return out[a].Accesses > out[b].Accesses
			}
			return out[a].Table < out[b].Table
		})
	}
	return out, nil
}

// Endpoints lists the run's HTTP endpoints with the handler each exposes.
type Endpoint struct {
	SymbolID  int64  `json:"symbol_id"`
	Signature string `json:"signature"`
	FilePath  string `json:"file_path"`
	Line      int    `json:"line"`
	// Handler is empty when the framework's syntax did not reveal one. The
	// endpoint is still real; only its target is unknown.
	Handler string `json:"handler"`
	// HandlerOwner is `Type.Method` for a handler that is a method, the name
	// alone otherwise: several types share a method name, so the bare Handler
	// does not say which one serves the route.
	HandlerOwner string `json:"handler_owner,omitempty"`
	// Confidence is how sure the index is that the handler serves the route;
	// empty when no handler is bound.
	Confidence  string `json:"confidence,omitempty"`
	HandlerID   int64  `json:"handler_id"`
	HandlerPath string `json:"handler_path"`
	Detail      string `json:"detail"`
	// Written is the handler as the route's own line spelled it: a name, a
	// call such as sseAware(x), or `func` for a function literal written in
	// place. It is there to say why a route has no bound handler.
	Written string `json:"written,omitempty"`
	// Note says what part of the route the index could not read, "" when it
	// read all of it. Confidence is then medium at most.
	Note string `json:"note,omitempty"`
	// Middleware names the guards and dependencies that run before the
	// handler (FastAPI Depends, router middleware). They are recorded as
	// further EXPOSES edges from the route, but they are not what answers it:
	// EndpointReport folds them in here instead of listing the route again.
	Middleware []string `json:"middleware,omitempty"`
	// Guards are what runs before the handler as the route guard pass read
	// it (pipeline.LinkRouteGuards): middleware, filters, guards, hooks and
	// interceptors declared on the route, its controller, its group or the
	// application, in the order they run, with where each is declared.
	Guards []RouteGuard `json:"guards,omitempty"`
}

// EndpointReport lists every endpoint and its handler.
func (r *Registry) EndpointReport(ctx context.Context, runID int64) ([]Endpoint, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.name, ef.path, e.start_line,
		       COALESCE(h.name, ''), COALESCE(h.id, 0), COALESCE(hf.path, ''),
		       COALESCE(edge.detail, ''), COALESCE(h.fqn, ''), COALESCE(edge.confidence, ''),
		       COALESCE(e.signature, ''), COALESCE(e.doc, '')
		  FROM symbols e
		  JOIN files   ef   ON ef.id = e.file_id
		  LEFT JOIN edges_v   edge ON edge.src_id = e.id AND edge.kind = ?
		  LEFT JOIN symbols h    ON h.id = edge.dst_id
		  LEFT JOIN files   hf   ON hf.id = h.file_id
		 WHERE e.index_run_id = ? AND e.kind = ? AND e.kind IN ('endpoint', 'event', 'table', 'package')
		 ORDER BY ef.path, e.start_line`,
		string(model.EdgeExposes), runID, string(model.KindEndpoint))
	if err != nil {
		return nil, fmt.Errorf("registry: endpoint report: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out, held []Endpoint
	primary := map[int64]int{}
	guards := map[int64][]string{}
	for rows.Next() {
		var e Endpoint
		var fqn, doc string
		if err := rows.Scan(&e.SymbolID, &e.Signature, &e.FilePath, &e.Line,
			&e.Handler, &e.HandlerID, &e.HandlerPath, &e.Detail, &fqn, &e.Confidence, &e.Written, &doc); err != nil {
			return nil, err
		}
		if strings.HasPrefix(doc, model.UnreadRouteDoc) {
			// The handler may be certain; the row as a whole is not.
			e.Note = doc
			if e.Confidence == string(model.ConfidenceHigh) || e.Confidence == string(model.ConfidenceExact) {
				e.Confidence = string(model.ConfidenceMedium)
			}
		}
		e.HandlerOwner = e.Handler
		if owner, ok := strings.CutPrefix(fqn, e.HandlerPath+":"); ok && e.HandlerPath != "" && strings.HasSuffix(owner, e.Handler) {
			e.HandlerOwner = owner
		}
		if isGuardDetail(e.Detail) && e.Handler != "" {
			if !strings.HasPrefix(e.Detail, GuardDetail) {
				// The guard pass's own edges are listed from its rows, with
				// their scope and declaration.
				g := e.Handler
				if e.Detail == UILayoutDetail && e.HandlerPath != "" {
					// A layout is named by its file: every layout of a router is
					// called Layout or RootLayout, and the file is what says which.
					g += " (" + e.HandlerPath + ")"
					if strings.HasPrefix(e.Handler, "(top level of ") {
						g = e.HandlerPath
					}
				}
				guards[e.SymbolID] = append(guards[e.SymbolID], g)
			}
			if _, ok := primary[e.SymbolID]; !ok {
				held = append(held, e)
			}
			continue
		}
		primary[e.SymbolID] = len(out)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A route that only a guard names (the handler was not bound) is still a
	// route: keep one row for it, without calling the guard its handler.
	seenHeld := map[int64]bool{}
	for _, e := range held {
		if _, ok := primary[e.SymbolID]; ok || seenHeld[e.SymbolID] {
			continue
		}
		seenHeld[e.SymbolID] = true
		e.Handler, e.HandlerOwner, e.HandlerID, e.HandlerPath, e.Confidence = "", "", 0, "", ""
		primary[e.SymbolID] = len(out)
		out = append(out, e)
	}
	for id, names := range guards {
		i := primary[id]
		for _, n := range names {
			if !slices.Contains(out[i].Middleware, n) {
				out[i].Middleware = append(out[i].Middleware, n)
			}
		}
	}
	rg, err := r.RouteGuards(ctx, runID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Guards = rg[out[i].SymbolID]
	}
	return out, nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ReplaceFileAnalysis writes one file's staged analysis rows.
//
// Needed because the incremental path writes through ReplaceFile rather than
// through a Writer, and Writer refuses a committed run by design. ReplaceFile
// deletes and re-inserts the file row, so ON DELETE CASCADE has already removed
// the previous table_accesses and config_usages — this puts the new ones back.
//
// Without it, re-indexing one file ERASED its analysis facts: a controller lost
// its endpoints and its table writes, `graphlume api` went from one endpoint to
// zero, and nothing reported it, because an empty result and a correct empty
// result are indistinguishable. With `graphlume watch` running, the whole
// analysis layer eroded over a working session.
//
// Insert-only, deliberately: the caller has just replaced the file, so there is
// nothing left to delete, and issuing a DELETE anyway would invite someone to
// call this without replacing first and get a silently different result.
func (r *Registry) ReplaceFileAnalysis(
	ctx context.Context,
	runID, fileID int64,
	accesses []TableAccess,
	usages []ConfigUsage,
) error {
	if len(accesses) == 0 && len(usages) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: replace file analysis: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceFileAnalysisTx(ctx, tx, runID, fileID, accesses, usages); err != nil {
		return err
	}
	return tx.Commit()
}

// replaceFileAnalysisTx is ReplaceFileAnalysis on a caller's transaction.
func replaceFileAnalysisTx(
	ctx context.Context,
	tx *sql.Tx,
	runID, fileID int64,
	accesses []TableAccess,
	usages []ConfigUsage,
) error {
	if len(accesses) == 0 && len(usages) == 0 {
		return nil
	}
	st := newTxStmts(tx)
	for _, a := range accesses {
		var src any
		if a.SrcID > 0 {
			src = a.SrcID
		}
		if _, err := st.exec(ctx, `
			INSERT INTO table_accesses
				(index_run_id, file_id, table_name, access, verb, src_symbol_id, start_line, certain, binding)
			VALUES (?,?,?,?,?,?,?,?, 'pending')`,
			runID, fileID, a.Table, a.Access, a.Verb, src, a.Line, boolToInt(a.Certain),
		); err != nil {
			return fmt.Errorf("registry: re-add table access %q: %w", a.Table, err)
		}
	}
	for _, u := range usages {
		var src any
		if u.SrcID > 0 {
			src = u.SrcID
		}
		if _, err := st.exec(ctx, `
			INSERT INTO config_usages
				(index_run_id, file_id, key_name, mechanism, src_symbol_id, start_line, binding)
			VALUES (?,?,?,?,?,?, 'pending')`,
			runID, fileID, u.Key, u.Mechanism, src, u.Line,
		); err != nil {
			return fmt.Errorf("registry: re-add config usage %q: %w", u.Key, err)
		}
	}
	return nil
}

// prismaVerbPrefix and prismaModelVerb are the verbs internal/analyze/db stages
// for Prisma: "prisma.<op>" for a client query, "prisma.model" for a schema
// model declaring its table.
const (
	prismaVerbPrefix = "prisma."
	prismaModelVerb  = "prisma.model"
)

// prismaModelKey is a model name as both sides can spell it: the schema's
// `UserProfile` and the client's `user_profile` (snake-cased from
// `prisma.userProfile`) are one key, case and underscores aside.
func prismaModelKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "_", "")
}

// prismaModels maps each Prisma model (by prismaModelKey) to the table its
// schema declares: the @@map name, or the model's own. The model is the class
// symbol whose lines hold the declaration, as ormModels joins a SQLAlchemy
// model. A model two schemas map to different tables maps to "" — refused, as
// ormModelIndex.resolve refuses a tie.
func (r *Registry) prismaModels(ctx context.Context, runID int64) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.name, lower(ta.table_name)
		  FROM table_accesses ta
		 CROSS JOIN symbols s ON s.file_id = ta.file_id AND s.index_run_id = ta.index_run_id
		       AND s.kind = 'class' AND ta.start_line BETWEEN s.start_line AND s.end_line
		 WHERE ta.index_run_id = ? AND ta.verb = ?`, runID, prismaModelVerb)
	if err != nil {
		return nil, fmt.Errorf("registry: read Prisma models: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var name, table string
		if err := rows.Scan(&name, &table); err != nil {
			return nil, err
		}
		key := prismaModelKey(name)
		if prev, seen := out[key]; seen && prev != table {
			out[key] = ""
			continue
		}
		out[key] = table
	}
	return out, rows.Err()
}

// moduleFiles turns a Python module path into the files that could define it,
// relative to the repository root for an absolute import (matched as a path
// suffix) and resolved against the importing file for a relative one.
func moduleFiles(module, from string) []string {
	from = strings.ToLower(from)
	if strings.Contains(module, "/") {
		return jsModuleFiles(module, from)
	}
	rel := strings.TrimLeft(module, ".")
	dots := len(module) - len(rel)
	parts := strings.ReplaceAll(rel, ".", "/")
	base := parts
	if dots > 0 {
		dir := path.Dir(from)
		for i := 1; i < dots; i++ {
			dir = path.Dir(dir)
		}
		base = path.Join(dir, parts)
		if dir == "." {
			base = parts
		}
	}
	if base == "" {
		return nil
	}
	return []string{base + ".py", base + "/__init__.py"}
}

// jsModuleFiles is moduleFiles for a JavaScript or TypeScript specifier:
// `./user.entity` against the importing file's directory, `src/user/x` (a
// path alias or a base-URL import) matched as a path suffix.
func jsModuleFiles(module, from string) []string {
	var base string
	if strings.HasPrefix(module, "./") || strings.HasPrefix(module, "../") {
		base = path.Join(path.Dir(from), module)
	} else {
		base = strings.TrimPrefix(strings.TrimPrefix(module, "@/"), "~/")
	}
	if base == "" || base == "." || strings.HasPrefix(base, "../") {
		return nil
	}
	var out []string
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"} {
		out = append(out, base+ext, base+"/index"+ext)
	}
	return out
}

// commonDirDepth counts the leading directories two paths share.
func commonDirDepth(a, b string) int {
	as := strings.Split(path.Dir(a), "/")
	bs := strings.Split(path.Dir(b), "/")
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] {
		n++
	}
	return n
}
