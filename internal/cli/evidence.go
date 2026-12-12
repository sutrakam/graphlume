package cli

import (
	"bytes"
	stdctx "context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// evidenceSchema names the evidence file's format. A change that removes or
// renames a field is a new version; docs/reference/schemas/evidence.schema.json
// describes this one (generated from evidenceDoc by go run ./scripts/schemas).
const evidenceSchema = "graphlume.evidence/v1"

// evidenceDoc is the file --evidence writes for verify and pr-impact: the
// edges the answer relied on, each locatable at the commit the index names,
// so a reviewer can check every one against that commit. It holds names,
// repository-relative paths and line numbers, nothing read from a file body.
type evidenceDoc struct {
	Schema  string         `json:"schema"`
	Command string         `json:"command"`
	Index   evidenceIndex  `json:"index"`
	Range   *evidenceRange `json:"range,omitempty"`
	// Changed is the symbols the change touched that the answer started
	// from: for pr-impact every changed symbol the diff mapped, for verify
	// the changed definitions its walks started from. overlap compares it
	// across pull requests.
	Changed         []evidenceEnd  `json:"changed"`
	ConfidenceFloor string         `json:"confidence_floor"`
	EdgeCount       int            `json:"edge_count"`
	Edges           []evidenceEdge `json:"edges"`
}

type evidenceIndex struct {
	// Commit is the revision the index run was built from; "" when the run
	// recorded none (an index built outside git).
	Commit string `json:"commit"`
	// ProofSource names where pulled compiler proof came from (a CI run or a
	// snapshot); absent when any proof was computed on this machine.
	ProofSource string `json:"proof_source,omitempty"`
}

type evidenceRange struct {
	Base string `json:"base"`
	Head string `json:"head"`
}

type evidenceEdge struct {
	Kind       string             `json:"kind"`
	Confidence string             `json:"confidence"`
	From       evidenceEnd        `json:"from"`
	To         evidenceEnd        `json:"to"`
	Site       evidenceLoc        `json:"site"`
	Provenance evidenceProvenance `json:"provenance"`
}

// evidenceEnd is one end of an edge: the symbol and where it is defined.
type evidenceEnd struct {
	Symbol string `json:"symbol"`
	FQN    string `json:"fqn"`
	File   string `json:"file"`
	Line   int    `json:"line"`
}

// evidenceLoc is the source location that records the edge (a call site).
type evidenceLoc struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// evidenceProvenance is what produced the edge, as the store recorded it:
// source is "compiler" for proof, otherwise the producer's name; detail names
// the mechanism (the compiler indexer, or the resolver's rule). Prior is the
// producer's claim before a compiler upgraded the edge, when one did.
type evidenceProvenance struct {
	Source          string `json:"source"`
	Detail          string `json:"detail,omitempty"`
	PriorConfidence string `json:"prior_confidence,omitempty"`
	PriorSource     string `json:"prior_source,omitempty"`
}

// edgeKey identifies one edge row of a run.
type edgeKey struct {
	src, dst int64
	kind     string
	file     string
	line     int
}

// edgeFilter selects the rows of the run that the answer relied on.
type edgeFilter func(key edgeKey, conf model.Confidence) bool

// evidenceChunk bounds the ids bound into one IN list, well under SQLite's
// parameter limit.
const evidenceChunk = 500

// collectEvidence loads the run's edges whose source is in srcs and that
// keep says the answer relied on, with both ends located.
func collectEvidence(ctx stdctx.Context, s *session, srcs []int64, keep edgeFilter) ([]evidenceEdge, error) {
	srcs = uniqueIDs(srcs)
	type row struct {
		key  edgeKey
		conf model.Confidence
		prov evidenceProvenance
	}
	var rows []row
	ends := map[int64]bool{}
	for start := 0; start < len(srcs); start += evidenceChunk {
		part := srcs[start:min(start+evidenceChunk, len(srcs))]
		args := []any{s.runID}
		for _, id := range part {
			args = append(args, id)
		}
		q := `SELECT src_id, dst_id, kind, confidence, evidence_file, evidence_line,
		             source, COALESCE(detail, ''), prior_confidence, prior_source
		        FROM edges_v
		       WHERE index_run_id = ? AND src_id IN (?` + strings.Repeat(",?", len(part)-1) + `)`
		rs, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("evidence: read edges: %w", err)
		}
		for rs.Next() {
			var r row
			var conf string
			if err := rs.Scan(&r.key.src, &r.key.dst, &r.key.kind, &conf, &r.key.file, &r.key.line,
				&r.prov.Source, &r.prov.Detail, &r.prov.PriorConfidence, &r.prov.PriorSource); err != nil {
				_ = rs.Close()
				return nil, fmt.Errorf("evidence: read edges: %w", err)
			}
			r.conf = model.Confidence(conf)
			if !keep(r.key, r.conf) {
				continue
			}
			rows = append(rows, r)
			ends[r.key.src], ends[r.key.dst] = true, true
		}
		if err := rs.Err(); err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("evidence: read edges: %w", err)
		}
		_ = rs.Close()
	}

	syms, err := evidenceEnds(ctx, s, ends)
	if err != nil {
		return nil, err
	}
	out := make([]evidenceEdge, 0, len(rows))
	seen := map[evidenceEdge]bool{}
	for _, r := range rows {
		e := evidenceEdge{
			Kind: r.key.kind, Confidence: string(r.conf),
			From: syms[r.key.src], To: syms[r.key.dst],
			Site:       evidenceLoc{File: inRepoPath(r.key.file), Line: r.key.line},
			Provenance: r.prov,
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	sortEvidence(out)
	return out, nil
}

// evidenceEnds locates each symbol id: name, qualified name, file and line.
func evidenceEnds(ctx stdctx.Context, s *session, ids map[int64]bool) (map[int64]evidenceEnd, error) {
	all := make([]int64, 0, len(ids))
	for id := range ids {
		all = append(all, id)
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	out := make(map[int64]evidenceEnd, len(all))
	for start := 0; start < len(all); start += evidenceChunk {
		part := all[start:min(start+evidenceChunk, len(all))]
		args := make([]any, 0, len(part))
		for _, id := range part {
			args = append(args, id)
		}
		q := `SELECT s.id, s.name, s.fqn, f.path, s.start_line
		        FROM symbols s JOIN files f ON f.id = s.file_id
		       WHERE s.id IN (?` + strings.Repeat(",?", len(part)-1) + `)`
		rs, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("evidence: read symbols: %w", err)
		}
		for rs.Next() {
			var id int64
			var e evidenceEnd
			if err := rs.Scan(&id, &e.Symbol, &e.FQN, &e.File, &e.Line); err != nil {
				_ = rs.Close()
				return nil, fmt.Errorf("evidence: read symbols: %w", err)
			}
			e.File = inRepoPath(e.File)
			out[id] = e
		}
		if err := rs.Err(); err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("evidence: read symbols: %w", err)
		}
		_ = rs.Close()
	}
	return out, nil
}

// inRepoPath keeps a stored path only when it is inside the repository:
// the index stores repository-relative paths, and anything absolute or
// climbing out is replaced rather than published.
func inRepoPath(p string) string {
	if p == "" {
		return ""
	}
	slash := filepath.ToSlash(p)
	if filepath.IsAbs(p) || strings.HasPrefix(slash, "/") || slash == ".." ||
		strings.HasPrefix(slash, "../") || (len(slash) > 1 && slash[1] == ':') {
		return "(outside repository)"
	}
	return slash
}

func sortEvidence(es []evidenceEdge) {
	sort.Slice(es, func(i, j int) bool {
		a, b := es[i], es[j]
		for _, c := range []int{
			strings.Compare(a.From.File, b.From.File), a.From.Line - b.From.Line,
			strings.Compare(a.From.FQN, b.From.FQN),
			strings.Compare(a.To.File, b.To.File), a.To.Line - b.To.Line,
			strings.Compare(a.To.FQN, b.To.FQN),
			strings.Compare(a.Kind, b.Kind),
			strings.Compare(a.Site.File, b.Site.File), a.Site.Line - b.Site.Line,
			strings.Compare(a.Confidence, b.Confidence),
			strings.Compare(a.Provenance.Source, b.Provenance.Source),
			strings.Compare(a.Provenance.Detail, b.Provenance.Detail),
		} {
			if c != 0 {
				return c < 0
			}
		}
		return false
	})
}

func uniqueIDs(ids []int64) []int64 {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := ids[:0]
	for i, id := range ids {
		if i == 0 || id != ids[i-1] {
			out = append(out, id)
		}
	}
	return out
}

// newEvidenceDoc fills the header: the index commit and any pulled proof.
func newEvidenceDoc(ctx stdctx.Context, g *Global, s *session, command string, floor model.Confidence) (evidenceDoc, error) {
	doc := evidenceDoc{Schema: evidenceSchema, Command: command, ConfidenceFloor: string(floor)}
	run, err := s.reg.Run(ctx, s.runID)
	if err != nil {
		return doc, fmt.Errorf("evidence: read index run: %w", err)
	}
	if run != nil {
		doc.Index.Commit = run.GitRevision
	}
	if rec, ok := proofsource.Load(filepath.Dir(g.DBPath())); ok {
		doc.Index.ProofSource = rec.Label()
	}
	return doc, nil
}

// writeEvidenceFile writes doc to path as the --json documents are written:
// schema_version first, indented, collections never null.
func writeEvidenceFile(path string, doc evidenceDoc) error {
	doc.EdgeCount = len(doc.Edges)
	var b bytes.Buffer
	if err := emitJSON(&b, doc); err != nil {
		return err
	}
	if err := safefile.WriteAtomic(path, b.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write evidence %s: %w", path, err)
	}
	return nil
}

// evidenceWalk is one impact walk: the symbols it started from and the
// symbols it reached. The edges it relied on run from a reached symbol to a
// start or another reached symbol.
type evidenceWalk struct {
	starts  []int64
	reached []int64
}

// walkOf is the walk behind one impact report.
func walkOf(target int64, rep impact.Report) evidenceWalk {
	w := evidenceWalk{starts: []int64{target}}
	for _, group := range [][]impact.Impacted{rep.Direct, rep.Indirect} {
		for _, im := range group {
			w.reached = append(w.reached, im.ID)
		}
	}
	return w
}

// walkKinds are the edge kinds an impact walk follows to callers: the
// default kinds less the subtype kinds, which the dispatch expansion reads
// and which have no call site.
func walkKinds() map[string]bool {
	kinds := map[string]bool{}
	for _, k := range impact.DefaultKinds {
		if k != model.EdgeImplements && k != model.EdgeExtends {
			kinds[string(k)] = true
		}
	}
	return kinds
}

// walkEdges collects the edges a set of walks relied on, plus the explicit
// edges in keys, at or above floor.
func walkEdges(ctx stdctx.Context, s *session, floor model.Confidence, walks []evidenceWalk, keys []edgeKey) ([]evidenceEdge, error) {
	kinds := walkKinds()
	// A walk's edge joins two of its own symbols; edges between symbols of
	// two different walks were not walked.
	inWalk := map[int64][]int{}
	isReached := map[int64][]int{}
	var srcs []int64
	for i, w := range walks {
		for _, id := range w.starts {
			inWalk[id] = append(inWalk[id], i)
		}
		for _, id := range w.reached {
			inWalk[id] = append(inWalk[id], i)
			isReached[id] = append(isReached[id], i)
			srcs = append(srcs, id)
		}
	}
	want := make(map[edgeKey]bool, len(keys))
	for _, k := range keys {
		want[k] = true
		srcs = append(srcs, k.src)
	}
	return collectEvidence(ctx, s, srcs, func(k edgeKey, c model.Confidence) bool {
		if want[k] {
			return true
		}
		if !kinds[k.kind] || !c.AtLeast(floor) {
			return false
		}
		for _, i := range isReached[k.src] {
			for _, j := range inWalk[k.dst] {
				if i == j {
					return true
				}
			}
		}
		return false
	})
}

// verifyEvidence is the evidence for a verify run: the call edges its caller
// question read and the edges its upstream walks followed, at or above the
// floor.
func verifyEvidence(ctx stdctx.Context, g *Global, s *session, base string, floor model.Confidence, rec *edgeRecorder) (evidenceDoc, error) {
	doc, err := newEvidenceDoc(ctx, g, s, "verify", floor)
	if err != nil {
		return doc, err
	}
	if base == "" {
		base = "HEAD"
	}
	doc.Range = &evidenceRange{Base: base, Head: "working tree"}
	var starts []int64
	for _, w := range rec.walks {
		starts = append(starts, w.starts...)
	}
	if doc.Changed, err = changedEnds(ctx, s, starts); err != nil {
		return doc, err
	}
	doc.Edges, err = walkEdges(ctx, s, floor, rec.walks, rec.keys)
	return doc, err
}

// prImpactEvidence is the evidence for a pr-impact run: the edges the blast
// radius was walked along, from a symbol the change puts at risk to a
// changed symbol or another symbol at risk, at or above the floor.
func prImpactEvidence(ctx stdctx.Context, g *Global, s *session, rep impact.DiffReport) (evidenceDoc, error) {
	floor := model.Confidence(rep.ConfidenceFloor)
	if !floor.Valid() {
		floor = impact.DefaultMinConfidence
	}
	doc, err := newEvidenceDoc(ctx, g, s, "pr-impact", floor)
	if err != nil {
		return doc, err
	}
	doc.Range = &evidenceRange{Base: rep.BaseRev, Head: rep.HeadRev}
	// Each seed is its own walk; its report says what it reached.
	walks := make([]evidenceWalk, 0, len(rep.Seeds))
	seeds := make([]int64, 0, len(rep.Seeds))
	for _, sd := range rep.Seeds {
		walks = append(walks, walkOf(sd.ID, sd.Report))
		seeds = append(seeds, sd.ID)
	}
	if doc.Changed, err = changedEnds(ctx, s, seeds); err != nil {
		return doc, err
	}
	doc.Edges, err = walkEdges(ctx, s, floor, walks, nil)
	return doc, err
}

// changedEnds locates the changed symbols ids, sorted by file, line and
// qualified name.
func changedEnds(ctx stdctx.Context, s *session, ids []int64) ([]evidenceEnd, error) {
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	located, err := evidenceEnds(ctx, s, set)
	if err != nil {
		return nil, err
	}
	out := make([]evidenceEnd, 0, len(located))
	for _, e := range located {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.FQN < b.FQN
	})
	return out, nil
}
