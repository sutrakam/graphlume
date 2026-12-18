package registry

import (
	"context"
	"fmt"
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
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.name, e.signature, ef.path, e.start_line
		  FROM symbols e
		  JOIN files ef ON ef.id = e.file_id
		 WHERE e.index_run_id = ?
		   AND e.kind = ?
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
		if err := rows.Scan(&u.id, &u.name, &u.handler, &u.path, &u.line); err != nil {
			_ = rows.Close()
			return st, err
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
		for _, c := range candidates[method] {
			if isRPC && (c.generated || strings.HasSuffix(c.path, ".proto")) {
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
			matches, err = r.preferServiceImplementers(ctx, runID, svc, matches)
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
// Unimplemented<Svc>Server (Go), extending <Svc>ImplBase (Java) or subclassing
// <Svc>Servicer (Python). When none does, the candidates are returned as given.
func (r *Registry) preferServiceImplementers(ctx context.Context, runID int64, svc string, cands []handlerCandidate) ([]handlerCandidate, error) {
	bases := map[string]bool{"Unimplemented" + svc + "Server": true, svc + "ImplBase": true, svc + "Servicer": true}
	var out []handlerCandidate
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
		rows, err := r.db.QueryContext(ctx, `
			SELECT r.name, tf.path
			  FROM symbols t
			  JOIN files tf ON tf.id = t.file_id
			  JOIN symbol_references r ON r.file_id = t.file_id AND r.index_run_id = t.index_run_id
			 WHERE t.index_run_id = ? AND t.name = ?
			   AND t.kind IN (?, ?)
			   AND r.start_line BETWEEN t.start_line AND t.end_line
			   AND (r.kind LIKE '%extend%' OR r.kind LIKE '%inherit%' OR r.kind LIKE '%implementation%')`,
			runID, typ, string(model.KindClass), string(model.KindInterface))
		if err != nil {
			return nil, fmt.Errorf("registry: handler supertypes: %w", err)
		}
		found := false
		for rows.Next() {
			var name, path string
			if err := rows.Scan(&name, &path); err != nil {
				_ = rows.Close()
				return nil, err
			}
			// The type is the method's own: same file, or (Go) same directory.
			if bases[name] && (path == c.path || strings.HasPrefix(path, dir) && !strings.Contains(path[len(dir):], "/")) {
				found = true
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		if found {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return cands, nil
	}
	return out, nil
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
		 WHERE r.index_run_id = ? AND r.name = ?`,
		runID, "Register"+svc+"Server")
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
