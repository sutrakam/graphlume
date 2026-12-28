package mcp

// The CLI answers "what HTTP endpoints does this service expose", "which code
// reads and writes each table" and "where is this config key read" today, and
// before this file an agent over MCP could not ask any of them. Those are
// three of the things an agent most often rebuilds by grepping, which is
// exactly the cost this project exists to remove.
//
// Each handler is a thin query over the same Registry report the matching CLI
// command reads — EndpointReport for `graphlume api`, TableUsageReport for
// `graphlume db`, ConfigReport for `graphlume config` — plus an optional
// in-memory filter. No query logic is duplicated: the store call is the one
// internal/cli/apidb.go and internal/cli/configdeps.go already make.
//
// None of these need the call graph, so they register in registerTools()
// rather than registerCapabilities(): an index whose references were never
// resolved should still answer "what endpoints exist", exactly as
// overview and search already do.

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"unicode"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	cfgscan "github.com/sutrakam/graphlume/internal/analyze/config"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/specdrift"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/registry"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- endpoints

type apiEndpointArgs struct {
	Method string `json:"method,omitempty" jsonschema:"Filter to one method, e.g. GET; or to one protocol's routes: RPC (gRPC), QUERY/MUTATION/SUBSCRIPTION (GraphQL), WS (WebSocket), TOOL (MCP), PAGE (client-side page routes). Case-insensitive."`
	Query  string `json:"query,omitempty" jsonschema:"Keep only endpoints whose method and path, or handler name, contain this text, e.g. '/orders'. Case-insensitive."`
	Within string `json:"within,omitempty" jsonschema:"Keep only endpoints declared in this file or under this directory, e.g. 'services/billing/'."`
	pageArg
}

// pathWithin is EdgeFilter.Within for a path held in memory: within names a
// directory (a trailing slash, or any prefix ending at a path separator) or
// one file.
func pathWithin(path, within string) bool {
	w := strings.TrimPrefix(strings.TrimSpace(within), "./")
	if w == "" {
		return true
	}
	if strings.HasSuffix(w, "/") {
		return strings.HasPrefix(path, w)
	}
	return path == w || strings.HasPrefix(path, w+"/")
}

func (s *Server) findAPIEndpoints(ctx context.Context, req *sdk.CallToolRequest, args apiEndpointArgs) (*sdk.CallToolResult, *Response, error) {
	ctx = withFilter(ctx, args.Within, "")
	page, err := s.page(args.pageArg, "endpoint(s)")
	if err != nil {
		return pageFailure(err)
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	endpoints, err := s.endpointReport(ctx, runID)
	if err != nil {
		return failFrom(err, "endpoint report: %v", err)
	}

	// Endpoints declared in test files are real routes in real code but are
	// NOT this service's API surface — the same split newAPICmd applies in
	// internal/cli/apidb.go, via the same capability.IsTestPath.
	var live []registry.Endpoint
	testFixtures := 0
	for _, e := range endpoints {
		if capability.IsTestPath(e.FilePath) {
			testFixtures++
			continue
		}
		live = append(live, e)
	}

	// One declaration can reach the report twice (a router file a second
	// mount re-reads, say) with the same route, file, line and handler. It is
	// one route: list it once, so a count never includes a copy.
	live, folded := dedupeEndpoints(live)

	// Where an OpenAPI spec and the code disagree, judged over every route
	// before the filters below narrow the listing.
	drift, err := specdrift.Report(ctx, s.deps.Registry, runID, live)
	if err != nil {
		return failFrom(err, "spec drift: %v", err)
	}

	if method := strings.ToUpper(strings.TrimSpace(args.Method)); method != "" {
		var filtered []registry.Endpoint
		for _, e := range live {
			if strings.HasPrefix(strings.ToUpper(e.Signature), method+" ") {
				filtered = append(filtered, e)
			}
		}
		live = filtered
	}
	if q, w := strings.ToLower(strings.TrimSpace(args.Query)), args.Within; q != "" || strings.TrimSpace(w) != "" {
		var filtered []registry.Endpoint
		for _, e := range live {
			// In a place when it is declared there or answered from there.
			if w != "" && !pathWithin(e.FilePath, w) && (e.HandlerPath == "" || !pathWithin(e.HandlerPath, w)) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(e.Signature), q) && !strings.Contains(strings.ToLower(e.HandlerOwner), q) {
				continue
			}
			filtered = append(filtered, e)
		}
		live = filtered
	}

	pages := 0
	for _, e := range live {
		if api.IsUIRouteSignature(e.Signature) {
			pages++
		}
	}
	summary := fmt.Sprintf("%d endpoint(s). Discovery covers %s.", len(live), strings.Join(frameworkNames(), ", "))
	if pages > 0 {
		summary = fmt.Sprintf("%d endpoint(s): %d served over HTTP or another protocol, %d client-side page route(s) (kind ui_route, method PAGE: a page the app shows, not a request it answers). Discovery covers %s.",
			len(live), len(live)-pages, pages, strings.Join(frameworkNames(), ", "))
	}
	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       summary,
	}

	unhandled, unread := 0, 0
	items := make([]Item, 0, len(live))
	for _, e := range live {
		page := api.IsUIRouteSignature(e.Signature)
		kind, why := "endpoint", "handler: "+e.HandlerOwner
		if page {
			kind, why = "ui_route", "shows: "+e.HandlerOwner
			if strings.HasPrefix(e.HandlerOwner, "(top level of ") {
				// A page that is a whole file (a SvelteKit +page.svelte) is
				// named by its file.
				why = "shows: the file " + e.HandlerPath
			}
		}
		if e.HandlerPath != "" && e.HandlerPath != e.FilePath {
			why += " (" + e.HandlerPath + ")"
		}
		if mw := middlewareNotInGuards(e.Middleware, e.Guards); len(mw) > 0 && page {
			why += " · wrapped by: " + strings.Join(mw, ", ")
		} else if len(mw) > 0 {
			why += " · runs first: " + strings.Join(mw, ", ")
		}
		if e.Handler == "" && page {
			why = "component not bound: " + uiUnboundWhy(e.Written)
			unhandled++
		} else if e.Handler == "" {
			why = unboundWhy(e.Written)
			unhandled++
		}
		if g := guardsText(e.Guards); g != "" {
			why += " · " + g
		}
		if e.Note != "" {
			why += " · " + e.Note
			unread++
		}
		if drift.Undocumented[e.SymbolID] {
			why += " · not in the OpenAPI spec"
		}
		items = append(items, Item{
			Kind: kind,
			Name: e.Signature,
			Path: e.FilePath,
			Line: e.Line,
			Why:  why,
			// How sure the index is that this handler serves the route.
			Confidence: e.Confidence,
		})
		if len(live) <= maxGuardItemRoutes {
			items = append(items, guardItems(e)...)
			// A handler written in place has no name to look up, so what it
			// calls is listed with the route (inlinehandler.go).
			if isInlineHandler(e) {
				calls, _, err := s.inlineCalleeItems(ctx, runID, []registry.Endpoint{e}, nil, "", maxInlineCalleeItems)
				if err != nil {
					resp.Notes = append(resp.Notes, fmt.Sprintf("inline handler callees unavailable: %v", err))
				}
				items = append(items, calls...)
			}
		}
	}
	specOnly := 0
	method := strings.ToUpper(strings.TrimSpace(args.Method))
	q := strings.ToLower(strings.TrimSpace(args.Query))
	for _, op := range drift.SpecOnly {
		if method != "" && !strings.HasPrefix(strings.ToUpper(op.Name), method+" ") ||
			q != "" && !strings.Contains(strings.ToLower(op.Name), q) ||
			!pathWithin(op.FilePath, args.Within) {
			continue
		}
		specOnly++
		it := Item{
			Kind:       "spec_operation",
			Name:       op.Name,
			Path:       op.FilePath,
			Line:       op.StartLine,
			Confidence: op.Confidence,
			Why:        "declared in the OpenAPI spec; no route in the code serves it",
		}
		if op.Signature != "" {
			it.Excerpt = "operationId: " + op.Signature
		}
		items = append(items, it)
	}
	paginate(resp, page, items)

	if len(live) == 0 && (args.Query != "" || strings.TrimSpace(args.Within) != "") {
		resp.Notes = append(resp.Notes, "No endpoint matches the query and folder given. Call endpoints without them to see every route.")
	} else if len(live) == 0 {
		resp.Notes = append(resp.Notes, "No HTTP endpoints found. Route discovery covers "+
			strings.Join(frameworkNames(), ", ")+". A service defined through "+
			"GraphQL, gRPC or gateway configuration will report nothing here — that is a "+
			"coverage limit, not a finding about the code.")
	}
	if unread > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d endpoint(s) were not fully read: the path or method shown is not the whole of what they answer "+
				"(… stands for the unread part). Read the line given before relying on one.", unread))
	}
	if unhandled > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d endpoint(s) have no handler recorded.", unhandled))
	}
	if drift.Operations > 0 {
		undocumented := 0
		for _, e := range live {
			if drift.Undocumented[e.SymbolID] {
				undocumented++
			}
		}
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"OpenAPI drift: %d operation(s) in the OpenAPI spec have no route in the code (listed as spec_operation); "+
				"%d listed route(s) are not in the spec. A route matches an operation by method and path, "+
				"parameters folded ({id}, :id and <id> are one).", specOnly, undocumented))
	}
	if folded > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d repeated listing(s) of the same route, file, line and handler were counted once.", folded))
	}
	if testFixtures > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d further route(s) are declared in test files and excluded — they are fixtures "+
				"standing up a server for a test, not this service's API surface.", testFixtures))
	}
	return s.reply(ctx, req, resp)
}

// uiUnboundWhy says why a page route has no component bound.
func uiUnboundWhy(written string) string {
	switch {
	case strings.HasPrefix(written, api.UIChildrenPrefix):
		return "the route lazily loads the child route table in " + strings.TrimPrefix(written, api.UIChildrenPrefix) + "; its routes are listed with this path as their prefix"
	case strings.HasPrefix(written, api.UIImportPrefix):
		return "the route lazily imports " + strings.TrimPrefix(written, api.UIImportPrefix) + ", which the index did not find as one file"
	case written == "":
		return "the router's syntax did not name a component"
	}
	return "the route names " + written + ", which the index did not follow to one definition"
}

// unboundWhy says why a route has no handler bound, from what the route's line
// wrote in the handler's place.
func unboundWhy(written string) string {
	switch w := strings.TrimSpace(written); w {
	case "":
		return "no handler recorded: the route is real, but the framework's syntax did not name the function"
	case "func":
		return "no handler recorded: an inline handler, a function written in place with no name to link to"
	default:
		return "no handler recorded: the route hands " + w + " to the framework (a wrapper or a mounted handler) and the index did not follow it to a function"
	}
}

// dedupeEndpoints keeps the first of each route listed more than once with
// the same signature, file, line and handler, in order, and says how many it
// dropped.
func dedupeEndpoints(in []registry.Endpoint) ([]registry.Endpoint, int) {
	type key struct {
		sig, file, handler, handlerPath string
		line                            int
	}
	seen := make(map[key]bool, len(in))
	out := in[:0:0]
	for _, e := range in {
		k := key{e.Signature, e.FilePath, e.Handler, e.HandlerPath, e.Line}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	return out, len(in) - len(out)
}

// frameworkNames renders api.SupportedFrameworks() as strings, mirroring
// internal/cli.frameworkList without importing the cli package.
func frameworkNames() []string {
	fws := api.SupportedFrameworks()
	names := make([]string, 0, len(fws))
	for _, f := range fws {
		names = append(names, string(f))
	}
	return names
}

// ---------------------------------------------------------------- db access

type dbAccessArgs struct {
	Table  string `json:"table,omitempty" jsonschema:"Filter to one table name. Case-insensitive."`
	Query  string `json:"query,omitempty" jsonschema:"Keep only tables whose name contains this text, e.g. 'order'. Case-insensitive."`
	Within string `json:"within,omitempty" jsonschema:"Count only the reads and writes made by code in this file or under this directory, e.g. 'services/billing/'. A table no code there touches is left out."`
	pageArg
}

func (s *Server) findDBAccess(ctx context.Context, req *sdk.CallToolRequest, args dbAccessArgs) (*sdk.CallToolResult, *Response, error) {
	ctx = withFilter(ctx, args.Within, "")
	page, err := s.page(args.pageArg, "table(s)")
	if err != nil {
		return pageFailure(err)
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	usage, err := s.deps.Registry.TableUsageReportWithin(ctx, runID, args.Within)
	if err != nil {
		return failFrom(err, "table usage report: %v", err)
	}

	table := strings.ToLower(strings.TrimSpace(args.Table))
	query := strings.ToLower(strings.TrimSpace(args.Query))
	if table != "" || query != "" {
		var filtered []registry.TableUsage
		for _, u := range usage {
			if table != "" && u.Table != table {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(u.Table), query) {
				continue
			}
			filtered = append(filtered, u)
		}
		usage = filtered
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d table(s).", len(usage)),
	}

	var external, uncertain int
	items := make([]Item, 0, len(usage))
	for _, u := range usage {
		declared := "declared in this repository"
		if !u.Declared {
			declared = "used but not declared in this repository — most likely owned by " +
				"another service"
			external++
		}
		uncertain += u.Uncertain
		items = append(items, Item{
			Kind: "table",
			Name: u.Table,
			Why:  fmt.Sprintf("%d read(s), %d write(s); %s", u.Readers, u.Writers, declared),
		})
	}
	// One table asked for by name: what each schema source says about its
	// columns, after the table, at the confidence each source earns.
	// One table asked for by name: the statements that touch it, each with
	// its site and enclosing symbol, so the answer names the accessor.
	if table != "" && len(usage) > 0 {
		sites, err := s.deps.Registry.TableAccessSites(ctx, runID, table, args.Within, maxTableSiteRows+1)
		if err != nil {
			return failFrom(err, "table access sites: %v", err)
		}
		if len(sites) > maxTableSiteRows {
			sites = sites[:maxTableSiteRows]
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"Access list cut at %d statements; the counts above are complete.", maxTableSiteRows))
		}
		for _, st := range sites {
			why := strings.ToLower(st.Access)
			if st.Verb != "" {
				why += " (" + st.Verb + ")"
			}
			why += " of " + st.Table
			conf := "high"
			if !st.Certain {
				conf = "medium"
				why += "; statement assembled at run time"
			}
			items = append(items, Item{
				Kind: "table_access", Name: st.Symbol, Path: st.FilePath, Line: st.Line,
				Confidence: conf, Why: why,
			})
		}
	}
	var columnCaveat bool
	if table != "" {
		cols, err := s.deps.Registry.TableColumns(ctx, runID, table)
		if err != nil {
			return failFrom(err, "table columns: %v", err)
		}
		for _, c := range cols {
			why := c.Operation + " in " + c.Origin
			if c.Framework != "" {
				why += " (" + c.Framework + ")"
			}
			if c.DataType != "" {
				why += "; type " + c.DataType
			}
			if c.Caveat != "" {
				why += "; " + c.Caveat
				columnCaveat = true
			}
			items = append(items, Item{
				Kind: "column", Name: c.Column, FQN: analyze.ColumnFQN(c.Table, c.Column),
				Path: c.Path, Line: c.Line, Confidence: c.Confidence, Why: why,
			})
		}
		if len(usage) > 0 {
			resp.Summary = fmt.Sprintf("1 table, %d column statement(s).", len(cols))
		}
	}
	paginate(resp, page, items)

	if columnCaveat {
		resp.Notes = append(resp.Notes,
			"incremental_migrations_not_replayed: each migration is read on its own and never replayed "+
				"in order, so a column one adds may be renamed or dropped by a later one; those rows are "+
				"medium (created or added) or low (altered, dropped or renamed away). A schema snapshot "+
				"(schema.sql, structure.sql), a Prisma model or an ORM entity states the schema as it is, "+
				"and its columns are high.")
	}

	if len(usage) == 0 {
		if query != "" || strings.TrimSpace(args.Within) != "" {
			resp.Notes = append(resp.Notes, "No table matches the query and folder given. Call tables without them to see every table.")
		} else if args.Table != "" {
			resp.Notes = append(resp.Notes, fmt.Sprintf(
				"No access recorded for table %q. SQL is recognised in .sql files and in "+
					"string literals in source; queries built by an ORM's fluent API, or "+
					"assembled far from where they run, are not visible to a static scan.",
				args.Table))
		} else {
			resp.Notes = append(resp.Notes,
				"No database access found. SQL is recognised in .sql files and in string "+
					"literals in source; queries built by an ORM's fluent API, or assembled "+
					"far from where they run, are not visible to a static scan — that is a "+
					"coverage limit, not a finding about the code.")
		}
	}
	if external > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d table(s) are not declared by any migration here — most likely owned by "+
				"another service.", external))
	}
	if uncertain > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d statement(s) were assembled at run time; the table is real, but whether that "+
				"exact statement executes as written is not something a static read can "+
				"establish.", uncertain))
	}
	resp.captureReads = []string{config.CaptureIO}
	return s.reply(ctx, req, resp)
}

// ---------------------------------------------------------------- config key

type configKeyArgs struct {
	Key    string `json:"key,omitempty" jsonschema:"The configuration key to look up, e.g. DATABASE_URL. Omit it to list every key, a page at a time."`
	Query  string `json:"query,omitempty" jsonschema:"Listing only: keep keys whose name contains this text. Case-insensitive."`
	Status string `json:"status,omitempty" jsonschema:"Listing only: keep keys in one state: undeclared (read, declared nowhere), unread (declared, read by no code) or declared (declared and read)."`
	pageArg
}

// maxTableSiteRows bounds the statements one tables answer lists.
const maxTableSiteRows = 50

// maxConfigReaderRows bounds the reader sites one config answer lists.
const maxConfigReaderRows = 50

// Config key states in a listing.
const (
	configDeclared   = "declared"
	configUndeclared = "undeclared"
	configUnread     = "unread"
)

// configStatus is the state of one key: read and declared nowhere, declared
// and read by nothing, or both. A key a tool reads (GraphLume's own
// configuration, a Compose file) is never "unread": no source line reads it,
// by design.
func configStatus(k registry.ConfigKeyUsage) string {
	switch {
	case !k.Declared:
		return configUndeclared
	case k.Readers == 0 && k.ReadBy == "":
		return configUnread
	default:
		return configDeclared
	}
}

func (s *Server) getConfigKey(ctx context.Context, req *sdk.CallToolRequest, args configKeyArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Key) == "" {
		return s.listConfigKeys(ctx, req, args)
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}

	keys, err := s.configReport(ctx, runID)
	if err != nil {
		return failFrom(err, "config report: %v", err)
	}

	var found *registry.ConfigKeyUsage
	for i := range keys {
		if strings.EqualFold(keys[i].Name, args.Key) {
			found = &keys[i]
			break
		}
	}

	resp := &Response{IndexRevision: runID, IndexStatus: status}
	if found == nil {
		resp.Summary = fmt.Sprintf("Found no configuration key named %q in the index.", args.Key)
		resp.Notes = append(resp.Notes,
			"No such key is declared or read anywhere in the index. Declarations are read "+
				"from .env, YAML, JSON, TOML and .properties files, container environments, "+
				"Terraform variables and Helm values; reads from environment and config lookups "+
				"in source, Terraform var./local./module. references and Helm .Values. A key "+
				"assembled at run time is not visible to a static scan — that is a coverage "+
				"limit, not proof the key is unused.")
		return s.reply(ctx, req, resp)
	}

	readers, err := s.deps.Registry.ConfigReaders(ctx, runID, found.Name, maxConfigReaderRows+1)
	if err != nil {
		return failFrom(err, "config readers: %v", err)
	}
	// A key only code-declared mechanisms read (Flask config, Django
	// settings, a flag) is set by the application's own code: no declaration
	// found means the scan did not see the one setting it, not that the key
	// is missing from the deployment.
	inCode := !found.Declared && len(readers) > 0
	for _, rd := range readers {
		if !cfgscan.DeclaredInCode(strings.TrimSuffix(rd.Mechanism, " derived")) {
			inCode = false
		}
	}

	where := "not declared anywhere in this repository"
	if inCode {
		where = "no declaration of it found; it is set by the application's code, in a form this scan did not read"
	}
	if found.Declared {
		where = fmt.Sprintf("declared at %s:%d", found.FilePath, found.Line)
		if n := len(found.Declarations); n > 1 {
			where += fmt.Sprintf(" and %d other place(s)", n-1)
		}
	}
	resp.Summary = fmt.Sprintf("%s: %d reader(s), %s.", found.Name, found.Readers, where)
	resp.Items = append(resp.Items, Item{
		Kind: "config_key",
		Name: found.Name,
		Path: found.FilePath,
		Line: found.Line,
		Why:  fmt.Sprintf("%d reader(s); %s", found.Readers, where),
	})
	// Every other declaration, then every reader with its site: the answer
	// names who reads the key, not only how many.
	for _, d := range found.Declarations[min(1, len(found.Declarations)):] {
		resp.Items = append(resp.Items, Item{
			Kind: "config_declaration", Name: found.Name, Path: d.FilePath, Line: d.Line,
			Why: "also declared here",
		})
	}
	if len(readers) > maxConfigReaderRows {
		readers = readers[:maxConfigReaderRows]
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"Reader list cut at %d sites; the count above is complete.", maxConfigReaderRows))
	}
	for _, rd := range readers {
		why := rd.Mechanism
		why = strings.TrimSuffix(why, " derived")
		if rd.Mechanism != why {
			why += "; key derived (field name, wrapper or module boundary), not a literal at the read"
		}
		if !rd.Bound {
			why += "; bound to no declaration"
		}
		resp.Items = append(resp.Items, Item{
			Kind: "config_reader", Name: rd.Symbol, Path: rd.FilePath, Line: rd.Line,
			Confidence: string(rd.Confidence), Why: "reads " + rd.Key + " via " + why,
		})
	}

	switch {
	case inCode:
		resp.Notes = append(resp.Notes,
			"SET IN CODE, DECLARATION NOT SEEN: every read is of a setting the application's own code "+
				"sets (Flask config, Django settings, a command-line flag). A setting made through "+
				"from_object, update() or another module is not read by this scan, so this is no "+
				"evidence the key is missing.")
	case !found.Declared:
		resp.Notes = append(resp.Notes,
			"READ BUT NOT DECLARED: a service that needs this key and finds nothing declaring "+
				"it fails at start-up.")
	case found.Readers == 0:
		resp.Notes = append(resp.Notes,
			"Declared and never read by any code this scan recognises — either dead "+
				"configuration or a lookup this scan cannot see.")
	}
	if found.Secret {
		resp.Notes = append(resp.Notes,
			"This key's NAME indicates a credential. No configuration VALUE was read to "+
				"produce this report — the response has no field that could hold one.")
	}
	return s.reply(ctx, req, resp)
}

// listConfigKeys is config without a key: every key the index knows, a page
// at a time, keys read but declared nowhere first.
func (s *Server) listConfigKeys(ctx context.Context, req *sdk.CallToolRequest, args configKeyArgs) (*sdk.CallToolResult, *Response, error) {
	want := strings.ToLower(strings.TrimSpace(args.Status))
	switch want {
	case "", configDeclared, configUndeclared, configUnread:
	default:
		return failWith("invalid_argument",
			"Pass status as declared, undeclared or unread, or omit it.",
			"unknown status %q", clipRunes(args.Status, 40))
	}
	page, err := s.page(args.pageArg, "configuration key(s)")
	if err != nil {
		return pageFailure(err)
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	keys, err := s.configReport(ctx, runID)
	if err != nil {
		return failFrom(err, "config report: %v", err)
	}

	q := strings.ToLower(strings.TrimSpace(args.Query))
	counts := map[string]int{}
	items := make([]Item, 0, min(len(keys), 1024))
	for _, k := range keys {
		st := configStatus(k)
		if q != "" && !strings.Contains(strings.ToLower(k.Name), q) {
			continue
		}
		counts[st]++
		if want != "" && st != want {
			continue
		}
		var why string
		switch st {
		case configUndeclared:
			why = fmt.Sprintf("%s: %d read(s), declared nowhere; read at %s:%d", st, k.Readers, k.FilePath, k.Line)
		case configUnread:
			why = fmt.Sprintf("%s: declared in %s:%d, read by no code this scan recognises", st, k.FilePath, k.Line)
		default:
			why = fmt.Sprintf("%s: %d read(s); declared in %s:%d", st, k.Readers, k.FilePath, k.Line)
			if k.ReadPath != "" {
				why = fmt.Sprintf("%s: %d read(s), first at %s:%d; declared in %s:%d", st, k.Readers, k.ReadPath, k.ReadLine, k.FilePath, k.Line)
			}
			if k.ReadBy != "" && k.Readers == 0 {
				why = fmt.Sprintf("%s: declared in %s:%d, read by %s rather than by code", st, k.FilePath, k.Line, k.ReadBy)
			}
		}
		if k.Secret {
			why += "; name indicates a credential"
		}
		items = append(items, Item{Kind: "config_key", Name: k.Name, Path: k.FilePath, Line: k.Line, Why: why})
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("%d configuration key(s): %d read but declared nowhere, %d declared and never read, %d declared and read.",
			counts[configUndeclared]+counts[configUnread]+counts[configDeclared],
			counts[configUndeclared], counts[configUnread], counts[configDeclared]),
	}
	if want != "" {
		resp.Summary += fmt.Sprintf(" Listing the %d %s.", len(items), want)
	}
	paginate(resp, page, items)
	if len(items) == 0 {
		resp.Notes = append(resp.Notes,
			"No configuration key matches. Declarations are read from .env, YAML, JSON, TOML and "+
				".properties files, container environments, Terraform variables and Helm values; "+
				"reads from environment and config lookups in source and from Terraform and Helm references.")
	}
	if counts[configUndeclared] > 0 {
		resp.Notes = append(resp.Notes,
			"READ BUT NOT DECLARED keys come first: a service that needs one and finds nothing declaring it fails at start-up. "+
				"A key set only in Kubernetes, Helm, Terraform or CI is reported undeclared, which is a coverage limit.")
	}
	resp.Notes = append(resp.Notes,
		"VALUES ARE NEVER READ: no field in this answer can hold one. Pass key to look one key up.")
	return s.reply(ctx, req, resp)
}

// ---------------------------------------------------------------- projects

type listProjectsArgs struct {
	Query string `json:"query,omitempty" jsonschema:"Filter projects by name or path."`
}

func (s *Server) listProjects(ctx context.Context, req *sdk.CallToolRequest, args listProjectsArgs) (*sdk.CallToolResult, *Response, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return failFrom(err, "resolve user home: %v", err)
	}

	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		return failFrom(err, "load global registry: %v", err)
	}

	resp := &Response{}
	if len(reg.Projects) == 0 {
		resp.Summary = "No projects are registered in GraphLume global registry yet."
		resp.Notes = append(resp.Notes, "Run 'graphlume init' or 'graphlume setup' in your project root to register it.")
		return s.reply(ctx, req, resp)
	}

	current := multirepo.CanonicalPath(s.deps.Config.RepoRoot)
	projects := reg.Projects
	if !s.deps.ListAllProjects {
		// Not a local stdio session: the clients may be other people, so
		// this machine's other repositories stay private.
		projects = nil
		for _, p := range reg.Projects {
			if multirepo.CanonicalPath(p.RootPath) == current {
				projects = append(projects, p)
			}
		}
		resp.Notes = append(resp.Notes,
			"Only the project this server answers for is listed; other registered projects are shown to a local stdio session only.")
	}
	resp.Summary = fmt.Sprintf("Found %d registered project(s) in GraphLume global registry.", len(projects))
	q := strings.ToLower(strings.TrimSpace(args.Query))
	for _, p := range projects {
		if q != "" && !strings.Contains(strings.ToLower(p.ID), q) && !strings.Contains(strings.ToLower(p.RootPath), q) {
			continue
		}
		status := "ok"
		if p.LastIndexedAt == "" {
			status = "not_indexed"
		}
		// The display name comes from the project's own .graphlume.yml:
		// untrusted text headed for an agent's context, so it is bounded
		// and stripped of control characters.
		name := p.ID
		if n := safeDisplayName(p.Name); n != "" && n != p.ID {
			name = p.ID + " (" + n + ")"
		}
		resp.Items = append(resp.Items, Item{
			Kind: "project",
			Name: name,
			Path: p.RootPath,
			Why:  fmt.Sprintf("mode: %s, status: %s, languages: %s", p.Mode, status, strings.Join(p.Languages, ",")),
		})
	}
	return s.reply(ctx, req, resp)
}

// safeDisplayName bounds a repository-supplied name for an agent's context:
// printable characters only, at most 64 of them.
func safeDisplayName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 64 {
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// outboundArgs are the arguments of the front door's 'outbound' action.
type outboundArgs struct {
	// Kind keeps calls whose verb or client convention equals it
	// (case-insensitive): "POST", "grpc", "graphql", "fetch".
	Kind string
	// Query keeps calls whose target or calling symbol contains it.
	Query string
	// Within keeps calls made from files under this folder.
	Within string
	pageArg
}

// findOutboundCalls lists the HTTP, gRPC and GraphQL calls this repository
// makes to other services, bound or not. The staged call rows are the source,
// not the edges, so a call to a service this repository does not own (which
// has no edge) is still listed: that is the question this answers.
func (s *Server) findOutboundCalls(ctx context.Context, req *sdk.CallToolRequest, args outboundArgs) (*sdk.CallToolResult, *Response, error) {
	page, err := s.page(args.pageArg, "outbound call(s)")
	if err != nil {
		return pageFailure(err)
	}
	runID, status, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, req, err)
	}
	ctx = withFilter(ctx, args.Within, "")
	calls, err := s.deps.Registry.ClientCallReport(ctx, runID)
	if err != nil {
		return failFrom(err, "outbound call report: %v", err)
	}

	kind := strings.ToLower(strings.TrimSpace(args.Kind))
	q := strings.ToLower(strings.TrimSpace(args.Query))
	testCalls := 0
	live := make([]registry.ClientCallUsage, 0, len(calls))
	for _, c := range calls {
		if capability.IsTestPath(c.FilePath) {
			testCalls++
			continue
		}
		if kind != "" && strings.ToLower(c.Method) != kind && strings.ToLower(c.Client) != kind {
			continue
		}
		if w := strings.TrimSpace(args.Within); w != "" && !pathWithin(c.FilePath, w) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.Path), q) && !strings.Contains(strings.ToLower(c.Caller), q) {
			continue
		}
		live = append(live, c)
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       fmt.Sprintf("%d outbound call(s) to other services.", len(live)),
	}
	items := make([]Item, 0, len(live))
	unbound := 0
	for _, c := range live {
		name := strings.TrimSpace(c.Method + " " + c.Path)
		if c.Dynamic {
			name += " (target built at run time)"
		}
		why := "via " + c.Client
		if c.Caller != "" {
			why += " from " + c.Caller
		}
		if c.Endpoint != "" {
			why += " · answered by " + c.Endpoint + " in this repository"
		} else {
			unbound++
		}
		items = append(items, Item{Kind: "outbound_call", Name: name, Path: c.FilePath, Line: c.Line, Why: why})
	}
	paginate(resp, page, items)

	if len(live) == 0 {
		resp.Notes = append(resp.Notes, "No outbound calls found. HTTP, gRPC and GraphQL client calls are "+
			"recognised by their library's call shape; a client built any other way reports nothing here, "+
			"which is a coverage limit, not a finding about the code.")
	} else if unbound > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d call(s) are not answered by a route in this repository: they leave it for another service. "+
				"Use the estate's links to see which member answers them.", unbound))
	}
	if testCalls > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"%d further call(s) are made from test files and excluded.", testCalls))
	}
	return s.reply(ctx, req, resp)
}

// guardsText names what runs before a route's handler as the route guard
// pass read it, in the order it runs. Each guard's declaration and place are
// listed as items of their own when a few routes are asked for
// (guardItems): an item's account is too short to hold them.
func guardsText(gs []registry.RouteGuard) string {
	if len(gs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(gs))
	// Server-scoped guards belong to one of several programs serving the
	// route: each server's run as a chain of their own, never after another's.
	var servers []string
	byServer := map[string][]string{}
	for _, g := range gs {
		if g.Scope == registry.GuardScopeServer {
			dir := path.Dir(g.FilePath)
			if _, seen := byServer[dir]; !seen {
				servers = append(servers, dir)
			}
			byServer[dir] = append(byServer[dir], g.Name)
			continue
		}
		parts = append(parts, g.Name)
	}
	out := ""
	if len(parts) > 0 {
		out = "guards, in order: " + strings.Join(parts, ", ")
	}
	if len(servers) > 0 {
		chains := make([]string, 0, len(servers))
		for _, dir := range servers {
			chains = append(chains, strings.Join(byServer[dir], ", ")+" ["+dir+"]")
		}
		if out != "" {
			out += "; "
		}
		out += fmt.Sprintf("guards of %d servers that serve it, each running only its own: %s",
			len(servers), strings.Join(chains, " | "))
	}
	return out
}

// maxGuardItemRoutes is how many routes an endpoints answer may match and
// still list each route's guards as items.
const maxGuardItemRoutes = 5

// maxInlineCalleeItems is how many calls of one inline handler a route answer
// lists.
const maxInlineCalleeItems = 10

// guardItems lists a route's guards as items: the declaration as written,
// its scope and where it is.
func guardItems(e registry.Endpoint) []Item {
	out := make([]Item, 0, len(e.Guards))
	nth := map[string]int{}
	for _, g := range e.Guards {
		if g.Scope == registry.GuardScopeServer {
			dir := path.Dir(g.FilePath)
			nth[dir]++
			out = append(out, Item{
				Kind:       "guard",
				Name:       g.Name,
				Path:       g.FilePath,
				Line:       g.Line,
				Confidence: string(g.Confidence),
				Why: fmt.Sprintf("runs before %s only on the server in %s (server, #%d in that server's order): %s",
					e.Signature, dir, nth[dir], g.Written),
			})
			continue
		}
		out = append(out, Item{
			Kind:       "guard",
			Name:       g.Name,
			Path:       g.FilePath,
			Line:       g.Line,
			Confidence: string(g.Confidence),
			Why:        fmt.Sprintf("runs before %s (%s, #%d in order): %s", e.Signature, g.Scope, g.Ord+1, g.Written),
		})
	}
	return out
}

// middlewareNotInGuards is the middleware a route's own edges name that its
// guard rows do not already state.
func middlewareNotInGuards(mw []string, gs []registry.RouteGuard) []string {
	if len(gs) == 0 {
		return mw
	}
	named := map[string]bool{}
	for _, g := range gs {
		named[g.Name] = true
	}
	var out []string
	for _, m := range mw {
		if !named[m] {
			out = append(out, m)
		}
	}
	return out
}
