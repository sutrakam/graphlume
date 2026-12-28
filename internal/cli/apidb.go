package cli

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/specdrift"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"

	"github.com/spf13/cobra"
)

// The API and database query surface — APIMap and DBMind from the spec,
// answered from the shared graph rather than from separate indexes.
//
// Both commands lead with coverage, because both are capable of the same
// misleading silence. An empty endpoint list means either that the service
// exposes nothing or that it uses a framework GraphLume does not read, and an
// empty table list means either that nothing touches a database or that the
// queries are built somewhere the SQL recogniser cannot see. A reader has to be
// able to tell those apart, so the commands say which frameworks are covered
// and how many statements were classified rather than leaving it implied.

// ---------------------------------------------------------------- api

func newAPICmd(g *Global) *cobra.Command {
	var showUnhandled bool

	cmd := &cobra.Command{
		Use:   "api",
		Short: "List the HTTP endpoints this service exposes",
		Long: `Reports the API surface: every route found in the source, and the
handler behind it.

Routes are discovered from the framework's own spelling — a Spring annotation, a
Go router registration, a FastAPI or Flask decorator, a Django path() in a
urlconf, an Express member call, a NestJS controller decorator — never from
strings that merely look like paths. That is what keeps a log message
mentioning "GET /users" out of the report. Django routes are reported at
medium confidence: the include() mount prefix that precedes a urls.py's own
paths is not visible from the file.

A prefix, path or method that is in the source but could not be read (a value
from configuration, a router mounted in two places) is never left out in
silence: the unread part of the path is shown as "…", the row says what was not
read, and its confidence is medium at most ("note" with --json).

An OpenAPI or Swagger document (openapi.yaml/.yml/.json, swagger.*) is read
as the contract: when the repository has one, an "OpenAPI drift" section lists
the operations no route serves and the routes the spec does not declare. A
route matches an operation by method and path, with parameters folded
({id}, :id and <id> are one). With --json the same is under spec_drift.

NOT covered: GraphQL schemas, gRPC service definitions and API-gateway
configuration as route sources. A service defined entirely in those will
report no endpoints, which is why the supported list is printed alongside the
result.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			offset, limit, err := listPageArgs(cmd)
			if err != nil {
				return err
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			endpoints, err := s.reg.EndpointReport(ctx, s.runID)
			if err != nil {
				return err
			}

			// Endpoints declared in test files are real routes in real code, but
			// they are NOT this service's API surface, and listing them together
			// said GraphLume had found 5 endpoints on a repository that exposes
			// none. Split rather than dropped: "which routes do the tests stand
			// up" is a fair question, just a different one.
			var live, fromTests []registry.Endpoint
			for _, e := range endpoints {
				if capability.IsTestPath(e.FilePath) {
					fromTests = append(fromTests, e)
					continue
				}
				live = append(live, e)
			}
			endpoints = live

			drift, err := specdrift.Report(ctx, s.reg, s.runID, live)
			if err != nil {
				return err
			}

			if g.JSON {
				rows, pg := pageRows(live, offset, limit)
				fixtures, _ := pageRows(fromTests, 0, limit)
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"index_revision":            s.runID,
					"endpoints":                 rows,
					"total":                     pg.Total,
					"truncated":                 pg.Truncated,
					"page":                      pg,
					"test_fixture_routes":       fixtures,
					"test_fixture_routes_total": len(fromTests),
					"supported_frameworks":      api.SupportedFrameworks(),
					"spec_drift":                specDriftJSON(drift, live),
				})
			}

			out := cmd.OutOrStdout()
			if len(endpoints) == 0 && len(fromTests) > 0 {
				fmt.Fprintf(out, "No HTTP endpoints found in application code.\n\n"+
					"%d route(s) are declared in test files. Those are fixtures standing up a "+
					"server for a test, not this service's API surface, so they are not "+
					"reported as endpoints:\n", len(fromTests))
				for _, e := range fromTests {
					fmt.Fprintf(out, "  %s\t%s:%d\n", e.Signature, e.FilePath, e.Line)
				}
				fmt.Fprintf(out, "\nRoute discovery covers %s.\n", frameworkList())
				return nil
			}
			if len(endpoints) == 0 {
				fmt.Fprintln(out, "No HTTP endpoints found.")
				fmt.Fprintf(out, "\nRoute discovery covers %s.\n", frameworkList())
				fmt.Fprintln(out, "A service defined through GraphQL, gRPC or gateway "+
					"configuration will report nothing here — that is a coverage limit, not a "+
					"finding about your code.")
				writeSpecDrift(out, drift, endpoints)
				return nil
			}

			rows, pg := pageRows(endpoints, offset, limit)
			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "METHOD & PATH\tHANDLER\tDECLARED AT")
			for _, e := range rows {
				handler := e.HandlerOwner
				if handler == "" {
					handler = "(not determined)"
				} else if e.HandlerPath != "" && e.HandlerPath != e.FilePath {
					handler += " (" + e.HandlerPath + ")"
				}
				at := fmt.Sprintf("%s:%d", e.FilePath, e.Line)
				if e.Note != "" {
					at += "  [" + e.Note + "]"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Signature, handler, at)
			}
			_ = tw.Flush()
			writePageFooter(out, pg, "endpoints")
			unhandled, unread := 0, 0
			for _, e := range endpoints {
				if e.Note != "" {
					unread++
				}
				if e.Handler == "" {
					unhandled++
				}
			}

			fmt.Fprintf(out, "\n%d endpoint(s). Discovery covers %s.\n",
				len(endpoints), frameworkList())
			if len(fromTests) > 0 {
				fmt.Fprintf(out, "%d further route(s) are declared in test files and are not "+
					"counted above — they are fixtures, not this service's API.\n", len(fromTests))
			}
			if unread > 0 {
				fmt.Fprintf(out, "%d endpoint(s) were not fully read: the path or method shown is not "+
					"the whole of what they answer. Each row says why; check it at the line given.\n", unread)
			}
			if unhandled > 0 {
				fmt.Fprintf(out, "%d endpoint(s) have no handler recorded: the route is real, but "+
					"the framework's syntax did not name the function, and guessing it would send "+
					"you to the wrong place.\n", unhandled)
			}
			writeSpecDrift(out, drift, endpoints)
			_ = showUnhandled
			return nil
		},
	}
	cmd.Flags().BoolVar(&showUnhandled, "all", false, "reserved; endpoints without handlers are always listed")
	_ = cmd.Flags().MarkHidden("all")
	addListPageFlags(cmd)
	return cmd
}

// specDriftJSON is `api --json`'s spec_drift: where the OpenAPI specs and the
// routes disagree. With no spec, operations is 0 and both lists are empty.
func specDriftJSON(d specdrift.Drift, endpoints []registry.Endpoint) any {
	type specOnly struct {
		Operation   string `json:"operation"`
		OperationID string `json:"operation_id,omitempty"`
		Path        string `json:"path"`
		Line        int    `json:"line"`
	}
	type undocumented struct {
		Signature string `json:"signature"`
		Path      string `json:"path"`
		Line      int    `json:"line"`
	}
	so := make([]specOnly, 0, len(d.SpecOnly))
	for _, op := range d.SpecOnly {
		so = append(so, specOnly{op.Name, op.Signature, op.FilePath, op.StartLine})
	}
	un := []undocumented{}
	listed := map[int64]bool{}
	for _, e := range endpoints {
		if d.Undocumented[e.SymbolID] && !listed[e.SymbolID] {
			listed[e.SymbolID] = true
			un = append(un, undocumented{e.Signature, e.FilePath, e.Line})
		}
	}
	return map[string]any{"operations": d.Operations, "spec_only": so, "undocumented": un}
}

// writeSpecDrift prints where the OpenAPI specs and the routes disagree,
// when the repository has a spec.
func writeSpecDrift(out io.Writer, d specdrift.Drift, endpoints []registry.Endpoint) {
	if d.Operations == 0 {
		return
	}
	fmt.Fprintf(out, "\nOpenAPI drift (%d operation(s) in the spec; a route matches by method and path, "+
		"parameters folded):\n", d.Operations)
	for _, op := range d.SpecOnly {
		fmt.Fprintf(out, "  no route serves: %s\t%s:%d\n", op.Name, op.FilePath, op.StartLine)
	}
	listed := map[int64]bool{}
	for _, e := range endpoints {
		if d.Undocumented[e.SymbolID] && !listed[e.SymbolID] {
			listed[e.SymbolID] = true
			fmt.Fprintf(out, "  not in the spec: %s\t%s:%d\n", e.Signature, e.FilePath, e.Line)
		}
	}
	if len(d.SpecOnly) == 0 && len(listed) == 0 {
		fmt.Fprintln(out, "  none: every operation has a route and every route an operation.")
	}
}

func frameworkList() string {
	fws := api.SupportedFrameworks()
	names := make([]string, 0, len(fws))
	for _, f := range fws {
		names = append(names, string(f))
	}
	return strings.Join(names, ", ")
}

// ---------------------------------------------------------------- db

func newDBCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "db",
		Short: "Report database tables and how the code uses them",
		Long: `Reports every table the repository declares or queries, with the
number of reads and writes against each.

READ, WRITE, READ_WRITE, DDL and UNKNOWN are kept distinct. "What touches this
table" is a mildly useful question; "what WRITES this table" is the one asked
before changing a column, and answering it with reads mixed in is worse than
not answering.

A table nothing here declares is still reported. That is the normal shape of a
service reading a database another service owns, and dropping it would make
"which tables do we touch that we do not own" unanswerable.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			offset, limit, err := listPageArgs(cmd)
			if err != nil {
				return err
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			usage, err := s.reg.TableUsageReport(ctx, s.runID)
			if err != nil {
				return err
			}

			if g.JSON {
				rows, pg := pageRows(usage, offset, limit)
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"index_revision": s.runID, "tables": rows,
					"total": pg.Total, "truncated": pg.Truncated, "page": pg,
				})
			}

			out := cmd.OutOrStdout()
			if len(usage) == 0 {
				fmt.Fprintln(out, "No database access found.")
				fmt.Fprintln(out, "\nSQL is recognised in .sql files and in string literals in "+
					"source. Queries built by an ORM's fluent API, or assembled far from where "+
					"they run, are not visible to a static scan — that is a coverage limit, not "+
					"a finding about your code.")
				return nil
			}

			rows, pg := pageRows(usage, offset, limit)
			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "TABLE\tREADS\tWRITES\tDECLARED HERE")
			for _, u := range rows {
				declared := "yes"
				if !u.Declared {
					declared = "no — not declared in this repository"
				}
				fmt.Fprintf(tw, "%s\t%d\t%d\t%s\n", u.Table, u.Readers, u.Writers, declared)
			}
			_ = tw.Flush()
			writePageFooter(out, pg, "tables")
			var external, uncertain int
			for _, u := range usage {
				if !u.Declared {
					external++
				}
				uncertain += u.Uncertain
			}

			fmt.Fprintf(out, "\n%d table(s).\n", len(usage))
			if external > 0 {
				fmt.Fprintf(out, "%d are not declared by any migration here — most likely owned "+
					"by another service.\n", external)
			}
			if uncertain > 0 {
				fmt.Fprintf(out, "%d statement(s) were assembled at run time; the table is real, "+
					"but whether that exact statement executes as written is not something a "+
					"static read can establish, so those edges carry low confidence.\n", uncertain)
			}
			return nil
		},
	}
	addListPageFlags(cmd)
	cmd.AddCommand(newDBTableCmd(g))
	return cmd
}

func newDBTableCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "table <name>",
		Short: "Show what reads and writes one table",
		Long: `Lists the code that reads or writes a single table, with the
evidence line for each.

This is the question asked before changing a column: not "does anything use
this", but "what exactly writes it, and where".`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			table := strings.ToLower(strings.TrimSpace(args[0]))
			if table == "" {
				return errors.New("table name must not be empty")
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			usage, err := s.reg.TableUsageReport(ctx, s.runID)
			if err != nil {
				return err
			}
			var target *registry.TableUsage
			for i := range usage {
				if usage[i].Table == table {
					target = &usage[i]
					break
				}
			}
			if target == nil {
				// A declared table nothing reads or writes has no usage row.
				declared, err := s.reg.DeclaredTables(ctx, s.runID)
				if err != nil {
					return err
				}
				if id, ok := declared[table]; ok {
					target = &registry.TableUsage{Table: table, SymbolID: id, Declared: true}
				} else {
					return unknownTableError(table, usage, declared)
				}
			}

			columns, err := s.reg.TableColumns(ctx, s.runID, table)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if !target.Declared {
				if g.JSON {
					return emitJSON(out, map[string]any{"table": table, "declared": false, "accessors": nil,
						"columns": orEmptyColumns(columns)})
				}
				fmt.Fprintf(out, "%s — used but not declared in this repository.\n\n", table)
				fmt.Fprintf(out, "%d read(s), %d write(s) recorded. Because no migration here "+
					"declares it, the accesses are not attached to a table node and cannot be "+
					"listed individually.\n\n", target.Readers, target.Writers)
				renderColumns(out, columns)
				return nil
			}

			gr := graph.NewForRun(s.db, s.runID)
			readers, err := gr.Neighbours(ctx, target.SymbolID, graph.Incoming,
				[]model.EdgeKind{model.EdgeReads}, "")
			if err != nil {
				return err
			}
			writers, err := gr.Neighbours(ctx, target.SymbolID, graph.Incoming,
				[]model.EdgeKind{model.EdgeWrites}, "")
			if err != nil {
				return err
			}

			if g.JSON {
				return emitJSON(out, map[string]any{
					"table": table, "declared": true,
					"readers": readers, "writers": writers,
					"columns": orEmptyColumns(columns),
				})
			}

			fmt.Fprintf(out, "%s (declared in this repository)\n\n", table)
			renderAccessors(out, "WRITTEN BY", writers, s)
			renderAccessors(out, "READ BY", readers, s)
			renderColumns(out, columns)
			return nil
		},
	}
}

// renderAccessors prints one direction of table access, resolving symbol ids to
// names so the output names functions rather than row ids.
func renderAccessors(out interface{ Write([]byte) (int, error) }, label string,
	ns []graph.Neighbour, s *session) {
	fmt.Fprintf(out, "%s (%d)\n", label, len(ns))
	if len(ns) == 0 {
		fmt.Fprintln(out, "  nothing found")
		fmt.Fprintln(out)
		return
	}
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	for _, n := range ns {
		name := symbolName(s, n.SymbolID)
		fmt.Fprintf(tw, "  %s\t%s:%d\t%s (%s)\n", name,
			n.Evidence.FilePath, n.Evidence.Range.Start.Line,
			n.Confidence, n.Evidence.Detail)
	}
	_ = tw.Flush()
	fmt.Fprintln(out)
}

// orEmptyColumns keeps "no column facts" an empty list in JSON, not null.
func orEmptyColumns(cols []registry.SchemaColumn) []registry.SchemaColumn {
	if cols == nil {
		return []registry.SchemaColumn{}
	}
	return cols
}

// renderColumns prints what each schema source says about the table's
// columns, one line per statement, with the confidence that source earns.
func renderColumns(out interface{ Write([]byte) (int, error) }, cols []registry.SchemaColumn) {
	fmt.Fprintf(out, "COLUMNS (%d statement(s))\n", len(cols))
	if len(cols) == 0 {
		fmt.Fprintln(out, "  no column is declared or changed by a schema source this index read")
		return
	}
	tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	caveat := false
	for _, c := range cols {
		typ := c.DataType
		if typ == "" {
			typ = "-"
		}
		source := c.Origin
		if c.Framework != "" {
			source += " (" + c.Framework + ")"
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s:%d", c.Column, typ, c.Confidence, c.Operation, source, c.Path, c.Line)
		if c.Caveat != "" {
			caveat = true
			fmt.Fprintf(tw, "\t%s", c.Caveat)
		}
		fmt.Fprintln(tw)
	}
	_ = tw.Flush()
	if caveat {
		fmt.Fprintln(out, "\nincremental_migrations_not_replayed: each migration is read on its own, never "+
			"replayed in order, so a column one adds may be renamed or dropped by a later one. "+
			"A schema snapshot (schema.sql, structure.sql) or an ORM declaration states the schema as it is.")
	}
}

// symbolName resolves one symbol id to a display name, falling back to the id
// so a missing row degrades to a number rather than an empty column.
func symbolName(s *session, id int64) string {
	var name, path string
	err := s.db.QueryRow(`
		SELECT s.name, f.path FROM symbols s JOIN files f ON f.id = s.file_id WHERE s.id = ?`, id).
		Scan(&name, &path)
	if err != nil {
		return fmt.Sprintf("symbol#%d", id)
	}
	return name + " (" + path + ")"
}

// unknownTableError answers a table name the index does not hold with the
// names it does hold, accessed or declared, or says it holds none.
func unknownTableError(table string, usage []registry.TableUsage, declared map[string]int64) error {
	seen := map[string]bool{}
	var names []string
	for _, u := range usage {
		if !seen[u.Table] {
			seen[u.Table] = true
			names = append(names, u.Table)
		}
	}
	var rest []string
	for n := range declared {
		if !seen[n] {
			seen[n] = true
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	names = append(names, rest...)
	if len(names) == 0 {
		return fmt.Errorf("no table %q in the index; the index records no tables (none is declared in a migration or schema, and no code reads or writes one)", table)
	}
	more := ""
	if len(names) > 12 {
		more = fmt.Sprintf(" and %d more ('graphlume db' lists them)", len(names)-12)
		names = names[:12]
	}
	return fmt.Errorf("no table %q in the index; known tables include %s%s", table, strings.Join(names, ", "), more)
}
