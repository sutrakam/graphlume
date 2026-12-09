package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scipimport"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
	scippb "github.com/scip-code/scip/bindings/go/scip"
)

// The exact-edge provenance harness.
//
// `exact` promises that a compiler placed both ends of the edge. This harness
// checks the promise against the compiler's own facts rather than against
// what the importer decided. Every indexer fixture of this package's suite
// (the go/types trees and the SCIP stand-in indexes) is indexed, resolved and
// proven as the product does it; then, independently, the same compiler
// facts are collected again (gotypes.Check, scip.Collect) and every exact
// edge in the index is held up against them:
//
//   - its evidence (file, line) is an occurrence the compiler reported, of a
//     relation of the edge's kind;
//   - the edge's source is the definition the compiler says encloses that
//     occurrence: the same file and start line, and a span holding the
//     occurrence's line (or, for a file anchor, the occurrence's file);
//   - the edge's target is the definition the occurrence resolves to: the
//     same file and start line as the compiler's definition position.
//
// Each violation is reported with the edge's positions and every compiler
// occurrence at its evidence line, so a wrong join shows both sides.
//
// GRAPHLUME_PROVENANCE_TESTS=1 adds the long run (TestExactEdgeProvenanceLong):
// a generated corpus of many packages, and the repositories named in
// GRAPHLUME_PROVENANCE_REPOS, a comma-separated list of dir[@commit][+index.scip]
// (commit defaults to HEAD; the optional .scip file is an index of that
// commit to import and check as well).

const (
	envProvenanceTests = "GRAPHLUME_PROVENANCE_TESTS"
	envProvenanceRepos = "GRAPHLUME_PROVENANCE_REPOS"
)

// provFixture is one indexer fixture: a tree, and the SCIP documents (or an
// index file) a compiler indexer wrote for it, if any.
type provFixture struct {
	name     string
	tree     map[string]string
	docs     []*scippb.Document
	scipFile string
}

// provenanceFixtures lists the indexer fixtures of the suite: every tree with
// a go.mod (go/types proves its edges) and every SCIP stand-in index.
func provenanceFixtures() []provFixture {
	named := []struct {
		name string
		tree map[string]string
	}{
		{"goTypesFiles", goTypesFiles},
		{"scopedModule", scopedModule},
		{"carryBase", carryBase},
		{"parityBase", parityBase},
		{"crashTree", crashTree},
		{"crashAfter", crashAfter},
		{"mixTree", mixTree},
		{"returnsTree", returnsTree},
		{"hierarchyTree", hierarchyTree},
	}
	for i, tr := range goHistory {
		named = append(named, struct {
			name string
			tree map[string]string
		}{fmt.Sprintf("goHistory/%d", i), tr})
	}
	var out []provFixture
	for _, n := range named {
		if _, ok := n.tree["go.mod"]; ok {
			out = append(out, provFixture{name: n.name, tree: n.tree})
		}
	}
	shifted := map[string]string{}
	for k, v := range restoreFiles {
		shifted[k] = v
	}
	shifted["src/other.rs"] = "// edited\npub fn target() {\n}\n"
	out = append(out,
		provFixture{name: "scip/restore", tree: restoreFiles, docs: restoreIndex()},
		provFixture{name: "scip/restore-shifted", tree: shifted, docs: shiftedRestoreIndex()},
	)
	return out
}

func TestExactEdgeProvenance(t *testing.T) {
	total := 0
	for _, fx := range provenanceFixtures() {
		t.Run(fx.name, func(t *testing.T) { total += runProvenance(t, fx) })
	}
	if total == 0 && !t.Failed() {
		t.Fatal("no fixture produced an exact edge: the harness checked nothing")
	}
}

func TestExactEdgeProvenanceLong(t *testing.T) {
	if os.Getenv(envProvenanceTests) != "1" {
		t.Skip("set " + envProvenanceTests + "=1 for the long run (and " + envProvenanceRepos + "=dir[@commit][+index.scip],... for real repositories)")
	}
	t.Run("generated", func(t *testing.T) {
		if runProvenance(t, provFixture{name: "generated", tree: provenanceCorpus(48)}) == 0 {
			t.Error("the generated corpus produced no exact edge")
		}
	})
	spec := os.Getenv(envProvenanceRepos)
	if spec == "" {
		return
	}
	for _, item := range strings.Split(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		rest, index, _ := strings.Cut(item, "+")
		dir, commit, _ := strings.Cut(rest, "@")
		if commit == "" {
			commit = "HEAD"
		}
		t.Run(filepath.Base(dir), func(t *testing.T) {
			fx := provFixture{name: filepath.Base(dir), tree: gitTree(t, dir, commit), scipFile: index}
			t.Logf("%d exact edges checked", runProvenance(t, fx))
		})
	}
}

// runProvenance indexes fx, proves it, checks every exact edge and returns
// how many there were.
func runProvenance(t *testing.T, fx provFixture) int {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t, fx.tree)
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	var facts []scip.FileFacts
	if _, ok := fx.tree["go.mod"]; ok {
		out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root})
		if out.Err != nil {
			t.Fatalf("go types: %v", out.Err)
		}
		switch {
		case !out.Ran:
			t.Logf("go types did not run: %s", out.Reason)
		case out.Check.Goroot == "":
			t.Skip("no GOROOT can be found without running anything")
		default:
			res, err := gotypes.Check(ctx, gotypes.Options{Root: h.root, Files: indexedGoFiles(t, h)})
			if err != nil {
				t.Fatalf("go types, second run for the oracle: %v", err)
			}
			facts = append(facts, res.FileFacts()...)
		}
	}
	file := fx.scipFile
	if fx.docs != nil {
		file = filepath.Join(t.TempDir(), "index.scip")
		writeScip(t, file, "rust-analyzer", fx.docs...)
	}
	if file != "" {
		if _, err := scipimport.NewImporter(h.reg, h.runID, scip.Options{RepoRoot: h.root}).Import(ctx, file); err != nil {
			t.Fatalf("scip import: %v", err)
		}
		f, err := os.Open(file) //nolint:gosec // G304: the fixture this test wrote, or the index the developer named
		if err != nil {
			t.Fatal(err)
		}
		ff, _, err := scip.Collect(ctx, f, scip.Options{RepoRoot: h.root, MaxBytes: -1})
		_ = f.Close()
		if err != nil {
			t.Fatalf("scip collect for the oracle: %v", err)
		}
		scipEdgeKinds(t, h, ff)
		facts = append(facts, ff...)
	}
	edges := exactEdges(t, h)
	for _, v := range checkProvenance(edges, facts) {
		t.Error(v)
	}
	return len(edges)
}

// scipEdgeKinds gives each SCIP relation of ff the kind the importer stores
// it under. A SCIP index says only that an occurrence refers to a symbol
// (rust-analyzer, like most indexers, sets no call role); the importer makes a
// REFERENCES occurrence a CALLS edge where the parser recorded a call of that
// name there, paired one to one by column (scip.PromoteCalls), and a call of a
// type an INSTANTIATES edge (scip.InstantiateTypes). The oracle applies the
// same two functions, over the compiler's own definitions and the parser's
// call sites, so an edge's kind is checked against the rule rather than taken
// from the importer: the relation's file, line and endpoints are untouched.
func scipEdgeKinds(t *testing.T, h *harness, ff []scip.FileFacts) {
	t.Helper()
	parsed, err := h.reg.ParsedCallSites(context.Background(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	calls := scip.NewCallSiteSet(len(parsed))
	for _, cs := range parsed {
		calls.AddAt(cs.Path, cs.Line, cs.Col, cs.Name, cs.Receiver)
	}
	// Each compiler symbol under an id of the oracle's own, named and kinded
	// as the compiler defines it.
	ids := map[string]int64{}
	names := map[int64]string{}
	kinds := map[int64]model.EntityKind{}
	idOf := func(fqn string) int64 {
		if id, ok := ids[fqn]; ok {
			return id
		}
		id := int64(len(ids) + 1)
		ids[fqn] = id
		return id
	}
	for _, f := range ff {
		for _, s := range f.Symbols {
			id := idOf(s.FQN)
			names[id], kinds[id] = s.Name, s.Kind
		}
	}
	for i := range ff {
		f := &ff[i]
		edges := make([]model.Edge, len(f.Relations))
		for j, r := range f.Relations {
			if edges[j], err = r.Edge(idOf(r.SrcFQN), idOf(r.DstFQN)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := scip.PromoteCalls(f.Path, edges, names, calls); err != nil {
			t.Fatal(err)
		}
		scip.InstantiateTypes(edges, func(id int64) model.EntityKind { return kinds[id] })
		for j := range edges {
			f.Relations[j].Kind = edges[j].Kind
		}
	}
}

// indexedGoFiles is the file list CheckGoTypes hands the type check.
func indexedGoFiles(t *testing.T, h *harness) []string {
	t.Helper()
	files, err := h.reg.Files(context.Background(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if f.Language == "go" && f.ParseStatus != "failed" && f.ParseStatus != "skipped" {
			out = append(out, f.Path)
		}
	}
	return out
}

// provEdge is one exact edge with both endpoints placed.
type provEdge struct {
	kind                      string
	evFile                    string
	evLine, evCol             int
	detail                    string
	srcKind, srcName, srcFile string
	srcStart, srcEnd          int
	dstKind, dstName, dstFile string
	dstStart                  int
}

func (e provEdge) String() string {
	return fmt.Sprintf("%s %s %s:%d-%d -> %s %s:%d [evidence %s:%d:%d, %s]",
		e.kind, e.srcName, e.srcFile, e.srcStart, e.srcEnd, e.dstName, e.dstFile, e.dstStart, e.evFile, e.evLine, e.evCol, e.detail)
}

func exactEdges(t *testing.T, h *harness) []provEdge {
	t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT e.kind, e.evidence_file, e.evidence_line, e.evidence_col, COALESCE(e.detail,''),
		       s.kind, s.name, sf.path, s.start_line, s.end_line,
		       d.kind, d.name, df.path, d.start_line
		  FROM edges_v e
		  JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
		  JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
		 WHERE e.index_run_id = ? AND e.confidence = 'exact'
		 ORDER BY e.evidence_file, e.evidence_line, e.evidence_col`, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []provEdge
	for rows.Next() {
		var e provEdge
		if err := rows.Scan(&e.kind, &e.evFile, &e.evLine, &e.evCol, &e.detail,
			&e.srcKind, &e.srcName, &e.srcFile, &e.srcStart, &e.srcEnd,
			&e.dstKind, &e.dstName, &e.dstFile, &e.dstStart); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// provDef is where the compiler says a symbol is defined.
type provDef struct {
	file string
	line int
	kind model.EntityKind
}

type provSite struct {
	file string
	line int
}

// checkProvenance returns one message per exact edge the compiler's facts do
// not place exactly.
func checkProvenance(edges []provEdge, facts []scip.FileFacts) []string {
	defs := map[string]provDef{}
	sites := map[provSite][]scip.Relation{}
	for _, f := range facts {
		for _, s := range f.Symbols {
			defs[s.FQN] = provDef{file: f.Path, line: s.Range.Start.Line, kind: s.Kind}
		}
	}
	for _, f := range facts {
		for _, r := range f.Relations {
			k := provSite{r.Evidence.FilePath, r.Evidence.Range.Start.Line}
			sites[k] = append(sites[k], r)
		}
	}
	var out []string
	for _, e := range edges {
		cands := sites[provSite{e.evFile, e.evLine}]
		if len(cands) == 0 {
			out = append(out, fmt.Sprintf("exact edge %s: the compiler reported no occurrence at its evidence line", e))
			continue
		}
		var why []string
		ok := false
		for _, r := range cands {
			if string(r.Kind) != e.kind {
				continue
			}
			if reason := placed(e, r, defs); reason != "" {
				why = append(why, reason)
				continue
			}
			ok = true
			break
		}
		if ok {
			continue
		}
		if len(why) == 0 {
			why = append(why, "no occurrence of kind "+e.kind)
		}
		out = append(out, fmt.Sprintf("exact edge %s is not where the compiler put it:\n\t%s\n\tcompiler occurrences at %s:%d:\n\t%s",
			e, strings.Join(why, "\n\t"), e.evFile, e.evLine, strings.Join(describeOccurrences(cands, defs), "\n\t")))
	}
	return out
}

// placed returns "" when r places both ends of e, and why not otherwise.
func placed(e provEdge, r scip.Relation, defs map[string]provDef) string {
	src, srcOK := defs[r.SrcFQN]
	dst, dstOK := defs[r.DstFQN]
	switch {
	case e.srcKind == string(model.KindFile):
		// The file's own top-level code: the compiler placed the occurrence
		// in no definition (a SCIP file anchor, or a go/types use with no
		// enclosing declaration), so the anchor must be the occurrence's file
		// and the compiler must not have named a definition instead.
		if e.srcFile != e.evFile || (srcOK && src.kind != model.KindFile) {
			return fmt.Sprintf("source is the file anchor of %s; the compiler's source is %s (%s:%d)", e.srcFile, r.SrcFQN, src.file, src.line)
		}
	case !srcOK:
		return fmt.Sprintf("source %s has no definition in the compiler's facts", r.SrcFQN)
	case src.file != e.srcFile || src.line != e.srcStart:
		return fmt.Sprintf("source %s is at %s:%d; the compiler's is %s at %s:%d", e.srcName, e.srcFile, e.srcStart, r.SrcFQN, src.file, src.line)
	case e.srcFile != e.evFile || e.evLine < e.srcStart || (e.srcEnd > 0 && e.evLine > e.srcEnd):
		return fmt.Sprintf("the occurrence %s:%d is outside the source's span %s:%d-%d", e.evFile, e.evLine, e.srcFile, e.srcStart, e.srcEnd)
	}
	switch {
	case !dstOK:
		return fmt.Sprintf("target %s has no definition in the compiler's facts", r.DstFQN)
	case dst.file != e.dstFile || dst.line != e.dstStart:
		return fmt.Sprintf("target %s is at %s:%d; the compiler's definition of %s is at %s:%d", e.dstName, e.dstFile, e.dstStart, r.DstFQN, dst.file, dst.line)
	}
	return ""
}

func describeOccurrences(rs []scip.Relation, defs map[string]provDef) []string {
	var out []string
	pos := func(fqn string) string {
		if d, ok := defs[fqn]; ok {
			return fmt.Sprintf("%s:%d", d.file, d.line)
		}
		return "outside the facts"
	}
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%s col %d: %s (%s) -> %s (%s)",
			r.Kind, r.Evidence.Range.Start.Col, r.SrcFQN, pos(r.SrcFQN), r.DstFQN, pos(r.DstFQN)))
	}
	sort.Strings(out)
	return out
}

// provenanceCorpus is a generated Go module of n packages, each calling into
// the one before it through functions, methods on values and pointers,
// embedded methods, interface methods, generics, closures and method values,
// with declarations spread over several files and lines so a join by line
// that is off by one shows.
func provenanceCorpus(n int) map[string]string {
	tree := map[string]string{"go.mod": "module example.com/corpus\n\ngo 1.22\n"}
	for i := 0; i < n; i++ {
		p := fmt.Sprintf("p%02d", i)
		var types, funcs strings.Builder
		fmt.Fprintf(&types, "package %s\n\n", p)
		if i > 0 {
			fmt.Fprintf(&types, "import prev \"example.com/corpus/p%02d\"\n\n", i-1)
		}
		types.WriteString("// Base is embedded.\ntype Base struct{ n int }\n\n")
		types.WriteString("// Get is promoted through embedding.\nfunc (b Base) Get() int { return b.n }\n\n")
		types.WriteString("func (b *Base) Set(v int) { b.n = v }\n\n")
		types.WriteString("type Getter interface {\n\tGet() int\n}\n\n")
		types.WriteString("type Wrap struct {\n\tBase\n\tname string\n}\n\n")
		types.WriteString("func Map[T any](xs []T, f func(T) T) []T {\n\tfor i := range xs {\n\t\txs[i] = f(xs[i])\n\t}\n\treturn xs\n}\n")
		if i > 0 {
			types.WriteString("\nvar Upstream = prev.Run\n")
		}
		fmt.Fprintf(&funcs, "package %s\n\n", p)
		if i > 0 {
			fmt.Fprintf(&funcs, "import prev \"example.com/corpus/p%02d\"\n\n", i-1)
		}
		funcs.WriteString("func helper(x int) int {\n\treturn x + 1\n}\n\n")
		funcs.WriteString("func use(g Getter) int { return g.Get() }\n\n")
		funcs.WriteString("// Run calls everything once.\nfunc Run() int {\n\tw := &Wrap{name: \"w\"}\n\tw.Set(helper(2))\n\ttotal := w.Get() + use(w)\n")
		funcs.WriteString("\tdouble := func(v int) int {\n\t\treturn helper(v) * 2\n\t}\n\ttotal += Map([]int{1, 2}, double)[0]\n\tget := w.Get\n\ttotal += get()\n")
		if i > 0 {
			funcs.WriteString("\ttotal += prev.Run()\n\tvar pw prev.Wrap\n\tpw.Set(total)\n\ttotal += pw.Get()\n")
		}
		funcs.WriteString("\treturn total\n}\n")
		tree[p+"/types.go"] = types.String()
		tree[p+"/run.go"] = funcs.String()
	}
	return tree
}
