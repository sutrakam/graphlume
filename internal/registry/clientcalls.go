package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Staging outbound HTTP calls, and binding them to the endpoints they consume.
//
// This is the second half of the pattern migration 0001 describes, and the same
// pattern migration 0001 established for table accesses: extraction stages a
// call naming a target by string, and this pass turns it into a CONSUMES edge
// once the whole repository has been seen and the route that answers it — if
// this repository declares one — exists as a node.
//
// # Why binding is conservative to the point of refusing
//
// The failure mode being avoided is not "too few edges". It is an impact report
// that says a component depends on an endpoint it never calls. A caller acting
// on that edits the wrong handler, or ships a breaking change believing nothing
// consumes the route. So the rule throughout is: when the evidence admits more
// than one answer, record that it did and produce nothing. An unbound call is a
// visible gap; a wrong edge is an invisible lie.
//
// # Why the match key is derived and never stored in place of the path
//
// Matching needs `/API/Orders/42?page=2` and `GET /api/orders/{id}` to meet.
// Displaying needs the path the developer actually wrote, because that is the
// string they will grep for. Those are different jobs, so canonicalisation
// happens here, in memory, and the stored path stays as written.

// ClientCall is one outbound HTTP request, staged for binding.
//
// Staged rather than resolved inline for the reason migration 0001 records: the
// route it targets may be declared by a file parsed later in the same run, or,
// on an incremental update, not reparsed at all.
type ClientCall struct {
	// Method is the verb as written, uppercased. Empty means the syntax stated
	// none; it is treated as ANY when matching, never guessed at.
	Method string
	// Path is the literal part of the target, exactly as written. For a dynamic
	// target it is the constant prefix, which may be empty.
	Path string
	// Client names the convention that matched (fetch, axios, go-net-http).
	Client string
	// SrcID is the declaration containing the call, or 0 when the call sits
	// outside every declaration.
	SrcID int64
	Line  int
	// Dynamic marks a target assembled at run time rather than written out.
	Dynamic bool
	// Confidence is the extractor's confidence in the CALL. The bound edge's
	// confidence descends from it and is never stronger.
	Confidence model.Confidence
}

// AddClientCall stages one outbound HTTP call.
func (w *Writer) AddClientCall(ctx context.Context, fileID int64, c ClientCall) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	var src any
	if c.SrcID > 0 {
		src = c.SrcID
	}
	if _, err := w.tx.ExecContext(ctx, `
		INSERT INTO client_calls
			(index_run_id, file_id, method, path, client, src_symbol_id, start_line, dynamic, confidence, binding)
		VALUES (?,?,?,?,?,?,?,?,?, 'pending')`,
		w.runID, fileID, c.Method, c.Path, c.Client, src, c.Line,
		boolToInt(c.Dynamic), string(stageConfidence(c.Confidence)),
	); err != nil {
		return w.fail(fmt.Errorf("registry: add client call %q: %w", c.Path, err))
	}
	return w.rotate(ctx)
}

// stageConfidence normalises what the extractor claimed.
//
// exact is refused rather than stored: it means "a compiler proved it", and a
// text scan for `fetch(` proves nothing of the kind. model.Edge.Validate would
// reject the resulting edge anyway; catching it here means the wrong claim
// never reaches disk.
func stageConfidence(c model.Confidence) model.Confidence {
	switch c {
	case model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow:
		return c
	case model.ConfidenceExact:
		return model.ConfidenceHigh
	default:
		return model.ConfidenceLow
	}
}

// CallBindStats reports one binding pass over staged calls.
type CallBindStats struct {
	// Total is every staged call considered.
	Total int64
	// Bound matched exactly one endpoint declared in this repository.
	Bound int64
	// Unbound matched none, or matched ambiguously. Both are recorded facts:
	// the first usually means a call into another service, the second means
	// this repository declares routes that a single call cannot be told apart.
	Unbound int64
	// Ambiguous is the subset of Unbound where more than one route qualified.
	// Separated because the two need different actions — one is expected, the
	// other is a route table worth looking at.
	Ambiguous int64
	// Dynamic counts calls whose target was assembled at run time. They are
	// staged for the coverage denominator; one with no literal prefix at all is
	// never bound.
	Dynamic int64
	// Edges is how many CONSUMES edges landed. Lower than Bound whenever one
	// declaration calls the same endpoint twice, which is ordinary.
	Edges int64
	// UnboundPaths is a bounded, sorted sample of targets that did not bind, so
	// the number above can be acted on.
	UnboundPaths []string
	// Gateway counts gateway route-table entries (see analyze/api/gateway.go)
	// and GatewayBound those that matched at least one route of the service
	// they name; GatewayRoutes is how many routes they reached in all.
	Gateway, GatewayBound, GatewayRoutes int64
}

// BindClientCalls resolves staged calls into CONSUMES edges.
//
// Idempotent: re-running it after more files are indexed rebinds everything and
// writes only the edges that are missing, so it is safe to call from both a
// full index and an incremental update — exactly as BindTableAccesses is.
func (r *Registry) BindClientCalls(ctx context.Context, runID int64) (CallBindStats, error) {
	return r.bindClientCalls(ctx, runID, nil, false)
}

// BindClientCallsIn binds the client calls of the given files only, for an
// incremental pass in which no endpoint was declared, changed or removed.
func (r *Registry) BindClientCallsIn(ctx context.Context, runID int64, fileIDs []int64) (CallBindStats, error) {
	return r.bindClientCalls(ctx, runID, fileIDs, true)
}

func (r *Registry) bindClientCalls(ctx context.Context, runID int64, fileIDs []int64, scoped bool) (CallBindStats, error) {
	var st CallBindStats

	routes, err := r.endpointRoutes(ctx, runID)
	if err != nil {
		return st, err
	}
	filePaths, err := r.filePaths(ctx, runID)
	if err != nil {
		return st, err
	}

	// Explicit total ORDER BY. The binding decision itself never depends on
	// order — an ambiguity is refused rather than resolved by whoever came
	// first — but the edge batch and the unbound sample do, and determinism is
	// load-bearing here (see digest.go).
	q := `
		SELECT id, file_id, method, path, COALESCE(src_symbol_id, 0),
		       start_line, dynamic, confidence, client, COALESCE(bound_symbol_id, 0)
		  FROM client_calls
		 WHERE index_run_id = ?`
	args := []any{runID}
	if scoped {
		q += ` AND file_id IN (SELECT value FROM json_each(?))`
		args = append(args, jsonIDs(fileIDs))
	}
	rows, err := r.db.QueryContext(ctx, q+`
		 ORDER BY file_id, start_line, path, id`, args...)
	if err != nil {
		return st, fmt.Errorf("registry: read client calls: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var (
		bindings []accessBinding
		edges    []model.Edge
		unbound  = map[string]struct{}{}
	)

	for rows.Next() {
		var (
			id, fileID, srcID, was int64
			method, path           string
			line, dynamic          int
			conf, client           string
		)
		if err := rows.Scan(&id, &fileID, &method, &path, &srcID, &line, &dynamic, &conf, &client, &was); err != nil {
			return st, err
		}
		st.Total++
		row := accessBinding{id: id, was: was, src: srcID, file: fileID, line: line}

		if svc, ok := strings.CutPrefix(client, gatewayClientPrefix); ok {
			// A gateway route-table entry: every route under the prefix that
			// the named service declares. None is a gap, recorded as unbound.
			st.Gateway++
			ids := matchGateway(routes, path, svc)
			if len(ids) == 0 {
				st.Unbound++
				if len(unbound) < maxUnboundSamples {
					unbound["gateway "+path+" -> "+svc] = struct{}{}
				}
				bindings = append(bindings, row)
				continue
			}
			st.Bound++
			st.GatewayBound++
			st.GatewayRoutes += int64(len(ids))
			bindings = append(bindings, row.to(ids[0]))
			if srcID == 0 {
				continue
			}
			for _, eid := range ids {
				edges = append(edges, model.Edge{
					SrcID: srcID, DstID: eid, Kind: model.EdgeConsumes,
					// The table states the prefix and the service; that a
					// given request takes this entry is the gateway's run-time
					// match, so the edge is inferred, not proven.
					Confidence: model.ConfidenceMedium,
					Evidence: model.Evidence{
						FilePath: filePaths[fileID],
						Range:    model.Range{Start: model.Position{Line: line}},
						Source:   model.SourceSourceCode,
						Detail:   "gateway: prefix " + path + " forwarded to " + svc,
					},
				})
			}
			continue
		}
		if dynamic == 1 {
			st.Dynamic++
		}

		m := matchCall(routes, method, path, dynamic == 1, stageConfidence(model.Confidence(conf)))
		if !m.bound {
			st.Unbound++
			if m.ambiguous {
				st.Ambiguous++
			}
			if len(unbound) < maxUnboundSamples {
				unbound[callLabel(method, path, dynamic == 1)] = struct{}{}
			}
			bindings = append(bindings, row)
			continue
		}
		st.Bound++
		bindings = append(bindings, row.to(m.endpointID))

		if srcID == 0 {
			// The call sits outside every declaration — a module-level constant
			// or a top-level prefetch. The endpoint is identified and the call
			// is bound; there is simply no source node for an edge to leave
			// from, and inventing the enclosing file as the caller would put a
			// file in the answer to "which function calls this endpoint".
			continue
		}

		for _, eid := range append([]int64{m.endpointID}, m.copies...) {
			edges = append(edges, model.Edge{
				SrcID: srcID, DstID: eid,
				Kind:       model.EdgeConsumes,
				Confidence: m.confidence,
				Evidence: model.Evidence{
					FilePath: filePaths[fileID],
					Range:    model.Range{Start: model.Position{Line: line}},
					Source:   model.SourceSourceCode,
					Detail:   m.detail,
				},
			})
		}
	}
	if err := rows.Err(); err != nil {
		return st, err
	}

	if err := r.dropReboundEdges(ctx, bindings, model.KindEndpoint, `'CONSUMES'`); err != nil {
		return st, err
	}
	written, err := r.AddResolvedEdges(ctx, runID, edges)
	if err != nil {
		return st, err
	}
	// What LANDED, not what was built: one component calling one endpoint from
	// two lines of the same function produces identical edges, and INSERT OR
	// IGNORE drops the repeat.
	st.Edges = int64(written)

	if err := r.markCallBindings(ctx, bindings); err != nil {
		return st, err
	}

	for p := range unbound {
		st.UnboundPaths = append(st.UnboundPaths, p)
	}
	sortStrings(st.UnboundPaths)
	return st, nil
}

// callLabel renders a staged call for the unbound sample the way a person
// writes it in a ticket, with the unresolved remainder named rather than
// smoothed over.
func callLabel(method, path string, dynamic bool) string {
	m := method
	if m == "" {
		m = "ANY"
	}
	if dynamic {
		path += "<unresolved>"
	}
	return m + " " + path
}

// routeCandidate is one endpoint node, pre-canonicalised for matching.
type routeCandidate struct {
	id     int64
	file   string   // the declaring file's path, for a gateway's service filter
	method string   // lowercased, "" means ANY
	segs   []string // canonical path segments, "*" for a parameter
	hash   string   // the declaring file's content hash
	fileID int64
	// svc is the body hash of the service declaration a .proto rpc sits
	// in, "" for any other endpoint.
	svc     string
	svcName string // the service of a gRPC endpoint, as declared
}

// protoCopies reports whether candidates that all match one call are the same
// rpc declared in copies of one proto file, and returns their ids. Copies of
// one contract are one answer, not several. same is true when the files are
// byte-identical; otherwise every copy declares a service whose text is
// identical (the files differ elsewhere, a go_package option, a comment), which
// is weaker evidence, since the package could differ.
func protoCopies(cands []routeCandidate) (ids []int64, same, ok bool) {
	same, svc := true, true
	for _, c := range cands {
		if c.method != "rpc" || !strings.HasSuffix(c.file, ".proto") {
			return nil, false, false
		}
		same = same && c.hash != "" && c.hash == cands[0].hash
		svc = svc && c.svc != "" && c.svc == cands[0].svc
		ids = append(ids, c.id)
	}
	if !same && !svc {
		return nil, false, false
	}
	return ids, same, true
}

// endpointRoutes loads the run's endpoint nodes in a stable order.
//
// The endpoint's name is its signature — "GET /api/orders/{id}", or
// "ANY /health" where the framework stated no verb — which is what
// api.Route.Signature produced when the node was written.
func (r *Registry) endpointRoutes(ctx context.Context, runID int64) ([]routeCandidate, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.name, f.path, COALESCE(f.content_hash, ''), s.file_id
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ? AND s.kind IN ('endpoint', 'event', 'table', 'package')
		 ORDER BY f.path, s.start_line, s.name, s.id`,
		runID, string(model.KindEndpoint))
	if err != nil {
		return nil, fmt.Errorf("registry: read endpoint symbols: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []routeCandidate
	for rows.Next() {
		var id int64
		var name, file, hash string
		var fileID int64
		if err := rows.Scan(&id, &name, &file, &hash, &fileID); err != nil {
			return nil, err
		}
		if strings.HasPrefix(name, "PAGE ") {
			// A client-side page route is shown by the app, not requested
			// from a server: no client call is a request to it.
			continue
		}
		method, path := splitSignature(name)
		out = append(out, routeCandidate{
			id:     id,
			file:   file,
			method: canonMethod(method),
			segs:   canonSegments(path),
			hash:   hash,
			fileID: fileID,
		})
		if svc, ok := grpcService(name); ok {
			out[len(out)-1].svcName = svc
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, r.protoServiceHashes(ctx, runID, out)
}

// protoServiceHashes fills each .proto rpc candidate's svc with the body hash
// of the service declaration it belongs to, so copies of one service in files
// that differ elsewhere can be told apart from different services.
func (r *Registry) protoServiceHashes(ctx context.Context, runID int64, routes []routeCandidate) error {
	type key struct {
		file int64
		svc  string
	}
	want := map[key][]int{}
	names := map[string]bool{}
	for i, rt := range routes {
		if rt.method != "rpc" || !strings.HasSuffix(rt.file, ".proto") || rt.svcName == "" {
			continue
		}
		k := key{rt.fileID, rt.svcName}
		want[k] = append(want[k], i)
		names[rt.svcName] = true
	}
	if len(want) == 0 {
		return nil
	}
	list := make([]any, 0, len(names)+2)
	list = append(list, runID, string(model.KindInterface))
	marks := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
		marks = append(marks, "?")
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT file_id, name, COALESCE(CAST(body_hash AS TEXT), '')
		  FROM symbols
		 WHERE index_run_id = ? AND kind = ? AND name IN (`+strings.Join(marks, ",")+`)`, list...)
	if err != nil {
		return fmt.Errorf("registry: read proto services: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var fileID int64
		var name, hash string
		if err := rows.Scan(&fileID, &name, &hash); err != nil {
			return err
		}
		if hash == "0" {
			continue // not computed
		}
		for _, i := range want[key{fileID, name}] {
			routes[i].svc = hash
		}
	}
	return rows.Err()
}

// splitSignature separates "GET /api/orders/{id}" into verb and path.
//
// A signature with no space is treated as a bare path: an endpoint node written
// by a future extractor that does not spell the verb must still be matchable,
// and reading its whole name as a verb would make it match nothing.
func splitSignature(sig string) (method, path string) {
	sig = strings.TrimSpace(sig)
	if i := strings.IndexByte(sig, ' '); i >= 0 {
		return sig[:i], strings.TrimSpace(sig[i+1:])
	}
	if strings.HasPrefix(sig, "/") {
		return "", sig
	}
	return sig, ""
}

// canonMethod folds the two spellings of "no verb stated" into one.
func canonMethod(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	if m == "any" {
		return ""
	}
	return m
}

// methodsMatch reports whether two verbs can describe the same request. An
// empty verb is ANY on either side: the extractor could not read it, which is
// not evidence that it differs.
func methodsMatch(a, b string) bool { return a == "" || b == "" || a == b }

// canonSegments reduces a path to the segments matching compares.
//
// Scheme and host go (a call to https://api.example.com/v1/orders and a local
// route /v1/orders are the same route when the host is this service, and the
// host is not knowable from the text either way). Query and fragment go — they
// are arguments, not identity. Case goes. A trailing slash goes, because
// /orders/ and /orders are one route to every framework here. Every server
// parameter spelling collapses to a single wildcard, so {id}, :id, <int:id> and
// * are one concept rather than four.
func canonSegments(p string) []string {
	p = strings.TrimSpace(p)
	if i := strings.Index(p, "://"); i >= 0 {
		rest := p[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			p = rest[j:]
		} else {
			p = "/"
		}
	}
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if i := strings.IndexByte(p, '#'); i >= 0 {
		p = p[:i]
	}
	p = strings.ToLower(strings.Trim(p, "/"))
	if p == "" {
		return nil
	}
	raw := strings.Split(p, "/")
	segs := make([]string, 0, len(raw))
	for _, s := range raw {
		if s == "" {
			// A doubled slash is a typo, not a segment. Treating it as one
			// would make /api//orders unmatchable against /api/orders.
			continue
		}
		if isParamSegment(s) {
			s = "*"
		}
		segs = append(segs, s)
	}
	return segs
}

// isParamSegment recognises every server-side parameter spelling in use across
// the frameworks route extraction covers.
//
//	{id}      Spring, Express 5, FastAPI, .NET
//	{id:\d+}  Spring with a regex constraint
//	:id       Express 4, chi, gin
//	<int:id>  Flask
//	*, **     catch-alls
func isParamSegment(s string) bool {
	switch {
	case s == "*" || s == "**":
		return true
	case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"):
		return true
	case strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">"):
		return true
	case strings.HasPrefix(s, ":") && len(s) > 1:
		return true
	case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
		// Next.js file-system routing, which reaches here through a path
		// written in a client call rather than through route extraction.
		return true
	default:
		return false
	}
}

// callMatch is one call's binding decision.
type callMatch struct {
	bound      bool
	ambiguous  bool
	endpointID int64
	// copies are further endpoints the call consumes alongside endpointID:
	// the same rpc declared in identical copies of one proto file.
	copies     []int64
	confidence model.Confidence
	detail     string
}

// matchCall decides which endpoint, if any, a staged call consumes.
//
// The evidence is graded, and the confidence of the resulting edge descends
// with it:
//
//   - A fully literal path matching a route with no parameters is the strongest
//     claim available from source text, and keeps the call's own confidence.
//   - A match that needed a wildcard to absorb a segment drops one tier. The
//     route is right; which resource the call names is not proven, and a
//     parameterised route is by construction reachable from many callers.
//   - A dynamic call matched only by its literal prefix drops to low. All that
//     is known is that the target starts where the route starts.
//
// Ambiguity refuses rather than picks. The one exception is specificity: a
// literal route and a parameterised one both matching /api/orders/summary are
// not two answers, because every framework here routes that request to the
// literal one. Choosing it is following the framework's own rule, not guessing
// between candidates — and within a tier, two qualifying routes still bind
// nothing.
func matchCall(
	routes []routeCandidate,
	method, path string,
	dynamic bool,
	conf model.Confidence,
) callMatch {
	m := canonMethod(method)
	segs := canonSegments(path)

	if dynamic {
		return matchByPrefix(routes, m, path, segs)
	}
	if len(segs) == 0 {
		// A literal call to "/" or to nothing. The root is a real route, but a
		// bare "/" is also what a mis-read target degrades to, and binding
		// every unreadable call to the root endpoint would be the invented
		// dependency this package exists to avoid.
		return callMatch{}
	}

	var exact, wild []routeCandidate
	for _, rt := range routes {
		if !methodsMatch(m, rt.method) {
			continue
		}
		used, ok := segmentsMatch(rt.segs, segs)
		if !ok {
			continue
		}
		if used == 0 {
			exact = append(exact, rt)
		} else {
			wild = append(wild, rt)
		}
	}

	if len(exact) == 1 {
		return callMatch{
			bound: true, endpointID: exact[0].id,
			// Nothing was absorbed and nothing was assumed, so the edge is
			// exactly as strong as the extraction that found the call — no
			// stronger, which is why the call's own confidence is carried
			// rather than a constant.
			confidence: conf,
			detail:     "literal path match",
		}
	}
	if len(exact) > 1 {
		if ids, same, ok := protoCopies(exact); ok {
			// One rpc of one contract, vendored into several services'
			// directories: the call consumes that contract wherever it is
			// declared, so it binds to every copy rather than to none.
			m := callMatch{
				bound: true, endpointID: ids[0], copies: ids[1:],
				confidence: conf,
				detail:     "literal path match; the same rpc is declared in " + strconv.Itoa(len(ids)) + " identical proto files",
			}
			if !same {
				m.confidence = demote(conf)
				m.detail = "literal path match; the rpc's service is declared identically in " + strconv.Itoa(len(ids)) + " proto files"
			}
			return m
		}
		return callMatch{ambiguous: true}
	}
	if len(wild) == 1 {
		return callMatch{
			bound: true, endpointID: wild[0].id,
			confidence: demote(conf),
			detail:     "path parameter match",
		}
	}
	if len(wild) > 1 {
		return callMatch{ambiguous: true}
	}
	return callMatch{}
}

// demote weakens a confidence by exactly one tier, floored at low.
//
// One tier, not a jump to low: a wildcard match is weaker evidence than a
// literal one, but it is not the same as no evidence about the path at all,
// and collapsing the two would make the ranking that thresholds exist to read
// (Confidence.AtLeast) meaningless.
func demote(c model.Confidence) model.Confidence {
	switch c {
	case model.ConfidenceExact, model.ConfidenceHigh:
		return model.ConfidenceMedium
	default:
		return model.ConfidenceLow
	}
}

// segmentsMatch compares a route's segments against a call's, and reports how
// many wildcards were spent.
//
// Segment count is compared first because it is the cheap discriminator and
// because a wildcard absorbs exactly ONE segment. A catch-all that swallowed
// the remainder would make /api/* match every call the repository makes, which
// is how a route table with one wildcard produces an impact report where
// everything depends on everything.
func segmentsMatch(route, call []string) (wildcards int, ok bool) {
	if len(route) != len(call) {
		return 0, false
	}
	for i, rs := range route {
		if rs == "*" {
			wildcards++
			continue
		}
		if rs != call[i] {
			return 0, false
		}
	}
	return wildcards, true
}

// matchByPrefix handles a call whose target was assembled at run time.
//
// Only whole literal segments are trusted. `/api/user${id}` yields the literal
// prefix "/api/user", whose last segment is half a word — matching it against
// the route /api/user would bind a call that actually requests /api/users/7. So
// a prefix that does not end at a segment boundary loses its final segment.
//
// A single surviving candidate binds at low confidence. Anything else — no
// candidate, several candidates, or no literal prefix at all — stages the call
// without binding it. It still counts: a dynamic call is a real outbound
// request, and dropping it would shrink the denominator of "how many of this
// component's calls did we resolve".
func matchByPrefix(routes []routeCandidate, method, rawPath string, segs []string) callMatch {
	if len(segs) > 0 && !strings.HasSuffix(strings.TrimSpace(rawPath), "/") {
		segs = segs[:len(segs)-1]
	}
	if len(segs) == 0 {
		return callMatch{}
	}

	var hits []routeCandidate
	for _, rt := range routes {
		if !methodsMatch(method, rt.method) {
			continue
		}
		if len(rt.segs) < len(segs) {
			continue
		}
		ok := true
		for i, s := range segs {
			if rt.segs[i] != "*" && rt.segs[i] != s {
				ok = false
				break
			}
		}
		if ok {
			hits = append(hits, rt)
		}
	}
	if len(hits) == 1 {
		return callMatch{
			bound: true, endpointID: hits[0].id,
			confidence: model.ConfidenceLow,
			detail:     "literal prefix, single candidate route",
		}
	}
	return callMatch{ambiguous: len(hits) > 1}
}

// markCallBindings records each call's outcome.
func (r *Registry) markCallBindings(ctx context.Context, bindings []accessBinding) error {
	return r.writeBindings(ctx, "call bindings",
		`UPDATE client_calls SET bound_symbol_id = ?, binding = ? WHERE id = ?`, bindings)
}

// ClientCallUsage is one staged call and what it resolved to, for reporting.
type ClientCallUsage struct {
	CallID     int64
	FilePath   string
	Line       int
	Method     string
	Path       string
	Client     string
	Dynamic    bool
	Caller     string
	EndpointID int64
	Endpoint   string
	Binding    string
}

// ClientCallReport lists every staged call and its binding outcome.
//
// Reads the staged rows rather than the edges, deliberately and for the reason
// TableUsageReport does: a call that bound to nothing has no edge, and those
// are exactly the rows that answer "which APIs does this repository consume
// that it does not own".
func (r *Registry) ClientCallReport(ctx context.Context, runID int64) ([]ClientCallUsage, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.id, f.path, c.start_line, c.method, c.path, c.client, c.dynamic,
		       COALESCE(src.name, ''), COALESCE(c.bound_symbol_id, 0),
		       COALESCE(ep.name, ''), c.binding
		  FROM client_calls c
		  JOIN files f        ON f.id = c.file_id
		  LEFT JOIN symbols src ON src.id = c.src_symbol_id
		  LEFT JOIN symbols ep  ON ep.id = c.bound_symbol_id
		 WHERE c.index_run_id = ?
		 ORDER BY f.path, c.start_line, c.path, c.id`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: client call report: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ClientCallUsage
	for rows.Next() {
		var u ClientCallUsage
		var dynamic int
		var endpointID sql.NullInt64
		if err := rows.Scan(&u.CallID, &u.FilePath, &u.Line, &u.Method, &u.Path,
			&u.Client, &dynamic, &u.Caller, &endpointID, &u.Endpoint, &u.Binding); err != nil {
			return nil, err
		}
		u.Dynamic = dynamic == 1
		if endpointID.Valid {
			u.EndpointID = endpointID.Int64
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ReplaceFileCalls re-stages one file's client calls after an incremental
// replace.
//
// Needed for the reason ReplaceFileAnalysis is: the incremental path writes
// through ReplaceFile rather than a Writer, ON DELETE CASCADE has already taken
// the file's previous client_calls with its old file row, and without this a
// re-indexed component would silently lose every outbound call it makes —
// exactly the erosion that made `graphlume api` report zero endpoints during a
// watch session.
func (r *Registry) ReplaceFileCalls(ctx context.Context, runID, fileID int64, calls []ClientCall) error {
	if len(calls) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: replace file calls: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceFileCallsTx(ctx, tx, runID, fileID, calls); err != nil {
		return err
	}
	return tx.Commit()
}

// replaceFileCallsTx is ReplaceFileCalls on a caller's transaction.
func replaceFileCallsTx(ctx context.Context, tx *sql.Tx, runID, fileID int64, calls []ClientCall) error {
	if len(calls) == 0 {
		return nil
	}
	st := newTxStmts(tx)
	for _, c := range calls {
		var src any
		if c.SrcID > 0 {
			src = c.SrcID
		}
		if _, err := st.exec(ctx, `
			INSERT INTO client_calls
				(index_run_id, file_id, method, path, client, src_symbol_id, start_line, dynamic, confidence, binding)
			VALUES (?,?,?,?,?,?,?,?,?, 'pending')`,
			runID, fileID, c.Method, c.Path, c.Client, src, c.Line,
			boolToInt(c.Dynamic), string(stageConfidence(c.Confidence)),
		); err != nil {
			return fmt.Errorf("registry: re-add client call %q: %w", c.Path, err)
		}
	}
	return nil
}

// gatewayClientPrefix marks a staged call that is a gateway route-table entry;
// the rest of the client column is the service it forwards to.
const gatewayClientPrefix = "gateway:"

// GatewayClient is the client column for a gateway entry forwarding to service.
func GatewayClient(service string) string { return gatewayClientPrefix + service }

// matchGateway returns the routes a gateway entry reaches: those whose path
// starts with prefix (whole segments; a route parameter matches any segment)
// and whose declaring file lies under a directory named service.
func matchGateway(routes []routeCandidate, prefix, service string) []int64 {
	want := canonSegments(prefix)
	if len(want) == 0 || service == "" {
		return nil
	}
	dir := "/" + strings.ToLower(service) + "/"
	var out []int64
	for _, r := range routes {
		if !strings.Contains("/"+strings.ToLower(r.file), dir) || len(r.segs) < len(want) {
			continue
		}
		ok := true
		for i, w := range want {
			if r.segs[i] != w && r.segs[i] != "*" {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, r.id)
		}
	}
	return out
}
