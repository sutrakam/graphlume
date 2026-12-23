package pipeline

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/doclink"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/specdrift"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// SpecLinkStats reports what LinkSpecsAndDecisions linked.
type SpecLinkStats struct {
	// Operations is how many OpenAPI operations the run holds, and Served how
	// many of them a route in the code serves.
	Operations, Served int
	// Handlers and Schemas count operation -> handler and operation -> type
	// links.
	Handlers, Schemas int
	// Decisions is how many ADRs the run holds, and DecisionLinks how many
	// links they have to symbols and files.
	Decisions, DecisionLinks int
}

// Bounds on what one document contributes. An ADR naming more code than this
// is an inventory, and its tail carries nothing a reader acts on.
const (
	maxRefsPerDecision = 200
	// maxAmbiguousTargets is how many same-named definitions a mention may
	// link to, each at low confidence. More than this and the name says
	// nothing about which one is meant.
	maxAmbiguousTargets = 3
)

// schemaKinds are the definitions an OpenAPI schema name can map to.
var schemaKinds = map[string]bool{
	string(model.KindClass): true, string(model.KindInterface): true, string(model.KindTypeAlias): true,
}

// mentionKinds are the definitions an ADR's backticked name can denote.
var mentionKinds = map[string]bool{
	string(model.KindClass): true, string(model.KindInterface): true, string(model.KindTypeAlias): true,
	string(model.KindFunction): true, string(model.KindMethod): true, string(model.KindConstant): true,
	string(model.KindVariable): true, string(model.KindField): true, string(model.KindModule): true,
	string(model.KindPackage): true,
}

// LinkSpecsAndDecisions links the OpenAPI operations and the ADRs of a run
// to the code. It runs once the whole run has been seen, after route mounts
// and handler binding, because a handler, a type or a named file may be in
// any file. Every link is a DOCUMENTS edge from the document's node:
//
//   - an operation to the handler of each route serving it: high when method
//     and path are written alike, medium when only the parameter-folded
//     template matches (openapi.Match), among the routes in its spec's scope
//     (specdrift.Analyse);
//   - an operation to the type each request or response schema names: high
//     when exactly one non-test type has the name, low for each of a few;
//   - an ADR to each symbol or file it names in backticks: high for an
//     indexed file's exact path or a name exactly one definition has, low
//     for each of a few same-named definitions.
//
// Low links are kept for an agent that asks for them; answers drop them at
// their default floors. Each run makes the stored links equal to the ones the
// documents state now, writing only the difference.
func LinkSpecsAndDecisions(ctx context.Context, reg *registry.Registry, runID int64) (SpecLinkStats, error) {
	var st SpecLinkStats
	// One read of an index that holds document nodes only (migration 0049).
	// A run with no spec and no ADR stops here: no edge can start at a node
	// that does not exist, so there is nothing to delete either.
	nodes, err := reg.DocNodes(ctx, runID)
	if err != nil || len(nodes) == 0 {
		return st, err
	}
	var ops, decisions []registry.SymbolHit
	ids := make([]int64, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.ID)
		switch model.EntityKind(n.Kind) {
		case model.KindOperation:
			ops = append(ops, n)
		case model.KindDecision:
			decisions = append(decisions, n)
		}
	}
	st.Operations, st.Decisions = len(ops), len(decisions)
	l := &linker{ctx: ctx, reg: reg, runID: runID, byName: map[string][]registry.SymbolHit{}}

	var edges []model.Edge
	if len(ops) > 0 {
		e, err := l.operationEdges(ops, &st)
		if err != nil {
			return st, err
		}
		edges = append(edges, e...)
	}
	if len(decisions) > 0 {
		e, err := l.decisionEdges(decisions, &st)
		if err != nil {
			return st, err
		}
		edges = append(edges, e...)
	}
	if err := syncDocLinks(ctx, reg, runID, ids, edges); err != nil {
		return st, err
	}
	return st, nil
}

// docLinkKey is what makes two document links the same link.
type docLinkKey struct {
	src, dst         int64
	kind, conf, file string
	source, detail   string
	line             int
}

// syncDocLinks makes the stored links of the document nodes ids equal to
// want: it deletes the stored links want no longer has and writes the ones it
// adds, so a resolve in which no spec, ADR, route or named definition changed
// writes nothing. Links of a node whose file changed went with the node.
func syncDocLinks(ctx context.Context, reg *registry.Registry, runID int64, ids []int64, want []model.Edge) error {
	have, err := reg.DocLinks(ctx, runID, ids)
	if err != nil {
		return err
	}
	wanted := make(map[docLinkKey]bool, len(want))
	for _, e := range want {
		wanted[docLinkKey{e.SrcID, e.DstID, string(e.Kind), string(e.Confidence), e.Evidence.FilePath,
			string(e.Evidence.Source), e.Evidence.Detail, e.Evidence.Range.Start.Line}] = true
	}
	stored := make(map[docLinkKey]bool, len(have))
	var stale []int64
	for _, h := range have {
		k := docLinkKey{h.SrcID, h.DstID, h.Kind, h.Confidence, h.EvidenceFile, h.Source, h.Detail, h.EvidenceLine}
		if !wanted[k] || stored[k] {
			stale = append(stale, h.ID)
			continue
		}
		stored[k] = true
	}
	var add []model.Edge
	for _, e := range want {
		k := docLinkKey{e.SrcID, e.DstID, string(e.Kind), string(e.Confidence), e.Evidence.FilePath,
			string(e.Evidence.Source), e.Evidence.Detail, e.Evidence.Range.Start.Line}
		if !stored[k] {
			stored[k] = true
			add = append(add, e)
		}
	}
	if _, err := reg.DeleteDocLinks(ctx, runID, stale); err != nil {
		return err
	}
	if _, err := reg.AddResolvedEdges(ctx, runID, add); err != nil {
		return fmt.Errorf("write spec and decision links: %w", err)
	}
	return nil
}

type linker struct {
	ctx    context.Context
	reg    *registry.Registry
	runID  int64
	byName map[string][]registry.SymbolHit
}

func docEdge(src, dst int64, conf model.Confidence, file string, line int, detail string) model.Edge {
	return model.Edge{
		SrcID: src, DstID: dst, Kind: model.EdgeDocuments, Confidence: conf,
		Evidence: model.Evidence{
			FilePath: file,
			Range:    model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line}},
			Source:   model.SourceDocumentation,
			Detail:   detail,
		},
	}
}

func (l *linker) operationEdges(ops []registry.SymbolHit, st *SpecLinkStats) ([]model.Edge, error) {
	endpoints, err := l.reg.EndpointReport(l.ctx, l.runID)
	if err != nil {
		return nil, err
	}
	handlerOf := map[int64][]registry.Endpoint{}
	for _, e := range endpoints {
		handlerOf[e.SymbolID] = append(handlerOf[e.SymbolID], e)
	}
	scoped, _ := specdrift.Analyse(ops, endpoints)

	var edges []model.Edge
	for _, s := range ops {
		op := specdrift.OperationOf(s)
		matches := scoped[s.ID]
		if len(matches) > 0 {
			st.Served++
		}
		linked := map[int64]bool{}
		for _, m := range matches {
			for _, e := range handlerOf[m.Route.ID] {
				if e.HandlerID == 0 || linked[e.HandlerID] {
					continue
				}
				linked[e.HandlerID] = true
				how := "template"
				if m.Exact {
					how = "exact"
				}
				edges = append(edges, docEdge(s.ID, e.HandlerID, m.Confidence, s.FilePath, s.StartLine,
					fmt.Sprintf("openapi operation served by this handler (%s match with %s:%d)", how, e.FilePath, e.Line)))
				st.Handlers++
			}
		}
		for _, sc := range op.Schemas {
			targets, err := l.definitions(sc.Name, schemaKinds)
			if err != nil {
				return nil, err
			}
			conf := model.ConfidenceHigh
			if len(targets) != 1 {
				conf = model.ConfidenceLow
			}
			if len(targets) > maxAmbiguousTargets {
				continue
			}
			for _, t := range targets {
				edges = append(edges, docEdge(s.ID, t.ID, conf, s.FilePath, s.StartLine,
					fmt.Sprintf("openapi %s schema %s", sc.Role, sc.Name)))
				st.Schemas++
			}
		}
	}
	return edges, nil
}

func (l *linker) decisionEdges(decisions []registry.SymbolHit, st *SpecLinkStats) ([]model.Edge, error) {
	var edges []model.Edge
	for _, d := range decisions {
		text, err := l.reg.FileContent(l.ctx, l.runID, d.FilePath)
		if err != nil {
			// A record whose text the index did not keep has nothing to link.
			continue
		}
		seen := map[string]bool{}
		refs := doclink.ExtractRefs([]byte(text))
		if len(refs) > maxRefsPerDecision {
			refs = refs[:maxRefsPerDecision]
		}
		for _, ref := range refs {
			if seen[ref.Text] {
				continue
			}
			seen[ref.Text] = true
			switch ref.Kind {
			case doclink.RefPath:
				node, err := l.fileNode(strings.TrimPrefix(ref.Text, "./"), d.FilePath)
				if err != nil {
					return nil, err
				}
				if node == 0 {
					// A directory, a file the index does not hold, or the
					// record itself: nothing exact to link to.
					continue
				}
				edges = append(edges, docEdge(d.ID, node, model.ConfidenceHigh, d.FilePath, ref.Line, "adr names this file"))
				st.DecisionLinks++
			case doclink.RefSymbol:
				targets, err := l.definitions(ref.Text, mentionKinds)
				if err != nil {
					return nil, err
				}
				if len(targets) == 0 || len(targets) > maxAmbiguousTargets {
					continue
				}
				conf, detail := model.ConfidenceHigh, "adr names this symbol"
				if len(targets) > 1 {
					conf, detail = model.ConfidenceLow, fmt.Sprintf("adr names %s, which %d definitions share", ref.Text, len(targets))
				}
				for _, t := range targets {
					edges = append(edges, docEdge(d.ID, t.ID, conf, d.FilePath, ref.Line, detail))
					st.DecisionLinks++
				}
			}
		}
	}
	return edges, nil
}

// fileNode is the node of the indexed file at p, created when the file has
// none, or 0 when p is self or no file the run holds. It reads first, so a
// file whose node exists costs no write.
func (l *linker) fileNode(p, self string) (int64, error) {
	if p == self {
		return 0, nil
	}
	ids, err := l.reg.FileIDsByPath(l.ctx, l.runID, []string{p})
	if err != nil {
		return 0, err
	}
	id, ok := ids[p]
	if !ok {
		return 0, nil
	}
	if node, err := l.reg.FileNode(l.ctx, l.runID, id); err != nil || node != 0 {
		return node, err
	}
	return l.reg.FileCaller(l.ctx, l.runID, id, p)
}

// definitions returns the non-test definitions of the kinds given that a
// name written in a document denotes. A qualified name (Type.method,
// pkg.Func) keeps the candidates of its last part whose qualified name ends
// with it, or failing that whose directory is named like its qualifier.
func (l *linker) definitions(name string, kinds map[string]bool) ([]registry.SymbolHit, error) {
	last, qual := name, ""
	if i := strings.LastIndex(name, "."); i > 0 {
		qual, last = name[:i], name[i+1:]
	}
	cands, ok := l.byName[last]
	if !ok {
		hits, err := l.reg.FindSymbolsByName(l.ctx, l.runID, last, "", 32)
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			if capability.IsTestPath(h.FilePath) {
				continue
			}
			cands = append(cands, h)
		}
		l.byName[last] = cands
	}
	var out []registry.SymbolHit
	for _, c := range cands {
		if kinds[c.Kind] && c.Name == last {
			out = append(out, c)
		}
	}
	if qual == "" {
		return out, nil
	}
	var byFQN, byDir []registry.SymbolHit
	for _, c := range out {
		switch {
		case strings.HasSuffix(c.FQN, ":"+name), strings.HasSuffix(c.FQN, "."+name), strings.HasSuffix(c.FQN, "/"+name):
			byFQN = append(byFQN, c)
		case path.Base(path.Dir(c.FilePath)) == qual:
			byDir = append(byDir, c)
		}
	}
	if len(byFQN) > 0 {
		return byFQN, nil
	}
	return byDir, nil
}
