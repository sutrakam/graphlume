package registry

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// HandlerBindStats reports the outcome of binding endpoint handlers across files.
type HandlerBindStats struct {
	// Bound endpoints got exactly one candidate handler and an exposes edge.
	Bound int
	// Ambiguous endpoints named a handler defined in more than one file. They are
	// left unbound rather than guessed at.
	Ambiguous int
	// Unmatched endpoints named a handler that no function or method in the run
	// declares outside test code.
	Unmatched int
}

// handlerNameChunk bounds the IN (...) lists so a large run stays under SQLite's
// variable limit.
const handlerNameChunk = 500

// BindEndpointHandlers binds endpoints whose handler parse time could not.
//
// Parse time binds a plain function name in the route's own file, and a
// `Type.Method` the file declares. This is the only pass that can see a handler
// declared in a file parsed later, so it runs once the whole run has been seen,
// in the same position as BindClientCalls.
//
// An endpoint's signature is the handler as the route wrote it: `Type.Method`
// when the route showed the receiver type, else a bare name. A typed handler
// matches only that type's method (high confidence: type and name agree). A
// bare name rests on the name alone, so its edge is medium confidence, and a
// name shared by more than one candidate is refused: with every handler type
// having a Serve, picking one would be wrong most of the time. Test code is never a
// candidate: a test helper called the same as a handler would otherwise be
// reported as the endpoint's implementation. For a gRPC endpoint a file with a
// generated header is no candidate either (the committed stub is the contract),
// and a type that embeds Unimplemented<Svc>Server, extends <Svc>ImplBase or
// subclasses <Svc>Servicer is preferred over other same-named methods.
func (r *Registry) BindEndpointHandlers(ctx context.Context, runID int64) (HandlerBindStats, error) {
	var st HandlerBindStats

	type unbound struct {
		id      int64
		name    string
		handler string
		path    string
		line    int
		conf    model.Confidence
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.name, e.signature, ef.path, e.start_line, COALESCE(e.confidence, '')
		  FROM symbols e
		  JOIN files ef ON ef.id = e.file_id
		 WHERE e.index_run_id = ?
		   AND e.kind = ? AND e.kind IN ('endpoint', 'event', 'table', 'package')
		   AND COALESCE(e.signature, '') <> ''
		   AND NOT EXISTS (SELECT 1 FROM edges_v x WHERE x.src_id = e.id AND x.kind = ?)
		 ORDER BY ef.path, e.start_line, e.id`,
		runID, string(model.KindEndpoint), string(model.EdgeExposes))
	if err != nil {
		return st, fmt.Errorf("registry: read unbound endpoints: %w", err)
	}
	var pending []unbound
	for rows.Next() {
		var u unbound
		if err := rows.Scan(&u.id, &u.name, &u.handler, &u.path, &u.line, &u.conf); err != nil {
			_ = rows.Close()
			return st, err
		}
		if strings.HasPrefix(u.name, "PAGE ") {
			// A client-side page route names a component or a file, not a
			// function to dispatch to: pipeline.BindUIRoutes binds it.
			continue
		}
		pending = append(pending, u)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return st, err
	}
	_ = rows.Close()
	if len(pending) == 0 {
		return st, nil
	}

	names := map[string]struct{}{}
	for _, u := range pending {
		_, method := splitHandler(u.handler)
		names[method] = struct{}{}
		if _, isRPC := grpcService(u.name); isRPC {
			// Java, Node and Kotlin servers spell an rpc's method in lower
			// camel case: GetAds is getAds.
			names[lowerFirst(method)] = struct{}{}
		}
	}
	candidates, err := r.handlerCandidates(ctx, runID, names)
	if err != nil {
		return st, err
	}

	var edges []model.Edge
	for _, u := range pending {
		recv, method := splitHandler(u.handler)
		modDir, _, byModule := rustModuleHandler(u.handler)
		var matches []handlerCandidate
		svc, isRPC := grpcService(u.name)
		cands := candidates[method]
		if isRPC && lowerFirst(method) != method {
			cands = append(append([]handlerCandidate{}, cands...), candidates[lowerFirst(method)]...)
		}
		implemented := false
		for _, c := range cands {
			if isRPC && (c.generated || strings.HasSuffix(c.path, ".proto") || grpcStubFile(c.path)) {
				// A committed stub is the contract, not its implementation.
				continue
			}
			if recv != "" {
				// The route names the type: only that type's method is the
				// handler, wherever it is declared (this file included, when
				// the parse-time binding could not see it).
				if !strings.HasSuffix(c.fqn, ":"+recv+"."+method) {
					continue
				}
			}
			if byModule && !rustModuleFile(c.path, modDir) {
				continue // the route names the module the handler is in
			}
			matches = append(matches, c)
		}
		if isRPC && len(matches) > 1 {
			matches, implemented, err = r.preferServiceImplementers(ctx, runID, svc, matches)
			if err != nil {
				return st, err
			}
		}
		if isRPC && len(matches) > 1 {
			matches, err = r.preferRegisteredServers(ctx, runID, svc, matches)
			if err != nil {
				return st, err
			}
		}
		switch len(matches) {
		case 0:
			st.Unmatched++
		case 1:
			conf, detail := model.ConfidenceMedium, "handler bound by name across files"
			if byModule {
				conf, detail = model.ConfidenceHigh, "handler bound by its module path"
			}
			if recv != "" {
				conf, detail = model.ConfidenceHigh, "handler bound by receiver type"
			}
			if u.conf.Valid() && u.conf.Rank() < conf.Rank() {
				// A route whose controller a naming convention gives (a Rails
				// singular resource, a Devise route) binds no more surely than
				// the route itself was read.
				conf = u.conf
			}
			edges = append(edges, model.Edge{
				SrcID: u.id, DstID: matches[0].id, Kind: model.EdgeExposes,
				Confidence: conf,
				Evidence: model.Evidence{
					FilePath: u.path,
					Range:    model.Range{Start: model.Position{Line: u.line}},
					Source:   model.SourceSourceCode,
					Detail:   detail,
				},
			})
			st.Bound++
		default:
			if implemented && sameFile(matches) {
				// Several classes of one server file implement the service
				// (a real and a dummy implementation the server picks between
				// at run time): each is a handler of the rpc, none certain.
				for _, m := range matches {
					edges = append(edges, model.Edge{
						SrcID: u.id, DstID: m.id, Kind: model.EdgeExposes,
						Confidence: model.ConfidenceMedium,
						Evidence: model.Evidence{
							FilePath: u.path,
							Range:    model.Range{Start: model.Position{Line: u.line}},
							Source:   model.SourceSourceCode,
							Detail:   "one of " + strconv.Itoa(len(matches)) + " implementations of the service in one file",
						},
					})
				}
				st.Bound++
				continue
			}
			st.Ambiguous++
		}
	}

	if _, err := r.AddResolvedEdges(ctx, runID, edges); err != nil {
		return st, fmt.Errorf("registry: write handler edges: %w", err)
	}
	return st, nil
}

type handlerCandidate struct {
	id   int64
	path string
	fqn  string
	// generated is true for a file a generated header marks (generated_from).
	generated bool
}

// splitHandler reads an endpoint's recorded handler: `Type.Method` when the
// route named the receiver type, else the bare name.
func splitHandler(h string) (recv, method string) {
	if _, name, ok := rustModuleHandler(h); ok {
		return "", name
	}
	if i := strings.LastIndex(h, "."); i > 0 {
		return h[:i], h[i+1:]
	}
	return "", h
}

// handlerCandidates returns the non-test functions and methods in the run, keyed
// by name, for the names given.
func (r *Registry) handlerCandidates(ctx context.Context, runID int64, names map[string]struct{}) (map[string][]handlerCandidate, error) {
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	out := map[string][]handlerCandidate{}
	for start := 0; start < len(list); start += handlerNameChunk {
		end := min(start+handlerNameChunk, len(list))
		chunk := list[start:end]
		args := []any{runID, string(model.KindFunction), string(model.KindMethod)}
		marks := make([]string, len(chunk))
		for i, n := range chunk {
			marks[i] = "?"
			args = append(args, n)
		}
		q := `
			SELECT s.id, s.name, f.path, s.fqn,
			       EXISTS (SELECT 1 FROM generated_from g WHERE g.file_id = f.id)
			  FROM symbols s
			  JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ?
			   AND s.kind IN (?, ?)
			   AND s.name IN (` + strings.Join(marks, ",") + `)
			 ORDER BY f.path, s.start_line, s.id`
		rows, err := r.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: handler candidates: %w", err)
		}
		for rows.Next() {
			var (
				c    handlerCandidate
				name string
			)
			if err := rows.Scan(&c.id, &name, &c.path, &c.fqn, &c.generated); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if isTestSource(c.path) {
				continue
			}
			out[name] = append(out[name], c)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// isTestSource reports whether a path is test code. The forms are the ones the
// languages this indexer parses use for test files and fixtures.
func isTestSource(path string) bool {
	p := strings.ReplaceAll(path, `\`, "/")
	base := p
	if i := strings.LastIndex(p, "/"); i >= 0 {
		base = p[i+1:]
	}
	switch {
	case strings.HasSuffix(base, "_test.go"),
		strings.HasPrefix(base, "test_"),
		strings.Contains(base, ".test."),
		strings.Contains(base, ".spec."):
		return true
	case strings.Contains(p, "/testdata/"), strings.HasPrefix(p, "testdata/"):
		return true
	}
	return false
}

// grpcService reads the service out of a gRPC endpoint's name, `RPC /Svc/Method`.
func grpcService(endpointName string) (string, bool) {
	rest, ok := strings.CutPrefix(endpointName, "RPC /")
	if !ok {
		return "", false
	}
	svc, _, ok := strings.Cut(rest, "/")
	return svc, ok && svc != ""
}

// preferServiceImplementers narrows candidates to the methods of types that
// declare themselves the service's implementation: embedding
// Unimplemented<Svc>Server (Go), extending <Svc>ImplBase (Java),
// subclassing <Svc>Servicer (Python) or <Svc>Base (C#), directly or through
// a base class of their own in the same file or package. found is false,
// and the candidates are returned as given, when none does.
func (r *Registry) preferServiceImplementers(ctx context.Context, runID int64, svc string, cands []handlerCandidate) (out []handlerCandidate, found bool, err error) {
	bases := map[string]bool{"Unimplemented" + svc + "Server": true, svc + "ImplBase": true, svc + "Servicer": true, svc + "Base": true}
	for _, c := range cands {
		_, rest, ok := strings.Cut(c.fqn, ":")
		if !ok {
			continue
		}
		i := strings.LastIndex(rest, ".")
		if i <= 0 {
			continue
		}
		typ := rest[:i]
		if j := strings.LastIndex(typ, "."); j >= 0 {
			typ = typ[j+1:]
		}
		dir := ""
		if k := strings.LastIndex(c.path, "/"); k >= 0 {
			dir = c.path[:k+1]
		}
		ok, err := r.typeImplements(ctx, runID, typ, c.path, dir, bases, 0)
		if err != nil {
			return nil, false, err
		}
		if ok {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return cands, false, nil
	}
	return out, true, nil
}

// handlerSupertypesSQL lists what the types of one name extend. CROSS JOIN
// fixes the order, named type first: on a first build the planner has no
// statistics for idx_symbols_name and otherwise walks every reference of the
// run for each candidate handler.
const handlerSupertypesSQL = `
		SELECT r.name, tf.path
		  FROM symbols t
		 CROSS JOIN files tf ON tf.id = t.file_id
		 CROSS JOIN symbol_references r ON r.file_id = t.file_id AND r.index_run_id = t.index_run_id
		 WHERE t.index_run_id = ? AND t.name = ?
		   AND t.kind IN (?, ?)
		   AND r.start_line BETWEEN t.start_line AND t.end_line
		   AND (r.kind LIKE '%extend%' OR r.kind LIKE '%inherit%' OR r.kind LIKE '%implementation%')`

// typeImplements reports whether type typ, declared in file (or, for Go, in
// dir), names one of bases as a supertype, or names a type of the same file
// or package that does, up to three levels.
func (r *Registry) typeImplements(ctx context.Context, runID int64, typ, file, dir string, bases map[string]bool, depth int) (bool, error) {
	if depth > 3 {
		return false, nil
	}
	rows, err := r.db.QueryContext(ctx, handlerSupertypesSQL,
		runID, typ, string(model.KindClass), string(model.KindInterface))
	if err != nil {
		return false, fmt.Errorf("registry: handler supertypes: %w", err)
	}
	var supers []string
	for rows.Next() {
		var name, path string
		if err := rows.Scan(&name, &path); err != nil {
			_ = rows.Close()
			return false, err
		}
		// The type is the method's own: same file, or (Go) same directory.
		if path == file || strings.HasPrefix(path, dir) && !strings.Contains(path[len(dir):], "/") {
			supers = append(supers, name)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	_ = rows.Close()
	for _, name := range supers {
		// hipstershop.AdServiceGrpc.AdServiceImplBase, demo_pb2_grpc.EmailServiceServicer
		short := name
		if k := strings.LastIndexAny(short, ".:"); k >= 0 {
			short = short[k+1:]
		}
		if k := strings.IndexByte(short, '<'); k >= 0 {
			short = short[:k]
		}
		if bases[short] {
			return true, nil
		}
	}
	for _, name := range supers {
		if strings.ContainsAny(name, ".:<") || name == typ {
			continue
		}
		ok, err := r.typeImplements(ctx, runID, name, file, dir, bases, depth+1)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// grpcStubFile reports a file named the way protoc's plugins name the code
// they generate: a committed stub is the contract even without a generated
// header.
func grpcStubFile(path string) bool {
	base := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		base = path[i+1:]
	}
	for _, suf := range []string{"_pb2_grpc.py", "_pb2.py", ".pb.go", "_grpc_pb.js", "_pb.js", "Grpc.java", "Grpc.cs", "_grpc.pb.cc", ".pb.cc"} {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	return false
}

// lowerFirst lower-cases a name's first letter.
func lowerFirst(s string) string {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return s
	}
	return string(s[0]+'a'-'A') + s[1:]
}

func sameFile(cs []handlerCandidate) bool {
	for _, c := range cs {
		if c.path != cs[0].path {
			return false
		}
	}
	return len(cs) > 0
}

// preferRegisteredServers narrows gRPC handler candidates to the methods
// declared in a directory (Go package) that calls Register<Svc>Server: the
// server a package registers is the implementation it serves. When no
// candidate's package registers the service, the candidates are returned as
// given.
func (r *Registry) preferRegisteredServers(ctx context.Context, runID int64, svc string, cands []handlerCandidate) ([]handlerCandidate, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT f.path
		  FROM symbol_references r
		  JOIN files f ON f.id = r.file_id
		 WHERE r.index_run_id = ? AND r.name IN (?, ?)`,
		runID, "Register"+svc+"Server", "add_"+svc+"Servicer_to_server")
	if err != nil {
		return nil, fmt.Errorf("registry: gRPC registrations: %w", err)
	}
	dirs := map[string]bool{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if !isTestSource(path) {
			dirs[slashDir(path)] = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	var out []handlerCandidate
	for _, c := range cands {
		if dirs[slashDir(c.path)] {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return cands, nil
	}
	return out, nil
}

// slashDir is a slash path's directory, "" at the root.
func slashDir(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i]
	}
	return ""
}

// rustModuleHandler reads a handler written as a Rust path,
// `app::features::tag::controllers::index`: the module as a slash path
// (`app/features/tag/controllers`) and the function's name.
func rustModuleHandler(h string) (modPath, name string, ok bool) {
	i := strings.LastIndex(h, "::")
	if i <= 0 {
		return "", "", false
	}
	var segs []string
	for _, s := range strings.Split(h[:i], "::") {
		if s == "crate" || s == "self" || s == "super" || s == "" {
			continue
		}
		segs = append(segs, s)
	}
	return strings.Join(segs, "/"), h[i+2:], true
}

// rustModuleFile reports whether a .rs file is the module a path names:
// src/app/features/tag/controllers.rs or .../controllers/mod.rs for
// app/features/tag/controllers. An empty module path matches any file.
func rustModuleFile(file, modPath string) bool {
	if modPath == "" {
		return true
	}
	if !strings.HasSuffix(file, ".rs") {
		return false
	}
	p := strings.TrimSuffix(file, ".rs")
	p = strings.TrimSuffix(p, "/mod")
	return p == modPath || strings.HasSuffix(p, "/"+modPath)
}
