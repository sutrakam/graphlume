package cli

import (
	"bytes"
	stdctx "context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/portal/static"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// `graphlume ui export` — one portal view as a file.
//
// The portal is a server; this is the same kind of picture as a single file
// that needs no server, no GraphLume and no network to open, so it can be
// attached to a ticket or kept with a design review. It is an explicit command
// and never a side effect of anything else, because the file carries the
// structure of the code: what calls what, where the routes and tables are.
//
// It reads the committed index read-only and draws only what the index holds.
// A node from a secret-bearing path (internal/security.IsSecretBearingPath) is
// left out, with the edges that touch it, and the header says how many were
// left out without naming them. The file's bytes depend on the index and the
// flags alone, so the same index exports the same file.

// Export views.
const (
	exportMap      = "map"
	exportPipeline = "pipeline"
	exportRadial   = "radial"
	exportCluster  = "cluster"
	exportSequence = "sequence"
	exportTables   = "tables"
)

var exportViews = []string{exportMap, exportPipeline, exportRadial, exportCluster, exportSequence, exportTables}

// Caps. A view is a picture to read, not a dump of the index: past these the
// page stops being legible, and the note under the heading says what was cut.
const (
	exportMaxChildren     = 40 // map entries
	exportMaxGroups       = 16 // cluster groups
	exportMaxMembers      = 8  // files listed in a cluster group
	exportMaxColumn       = 24 // nodes in one pipeline column, routes included
	exportMaxPerNode      = 12 // relationships followed out of one node
	exportMaxRing         = 32 // nodes on one radial ring
	exportMaxParticipants = 14 // sequence lifelines
	exportMaxMessages     = 80 // sequence messages
	exportMaxTables       = 40 // tables in the tables view
	exportMaxTableUsers   = 24 // readers and writers drawn per table
	exportMaxColumnFacts  = 400
	exportMaxDepth        = 6
)

// exportMapKinds are the relationships the map and cluster views sum: the
// portal Map's set, without REFERENCES, which would swamp every other kind.
var exportMapKinds = []string{
	string(model.EdgeCalls), string(model.EdgeInstantiates), string(model.EdgeImplements), string(model.EdgeExtends),
	string(model.EdgeReads), string(model.EdgeWrites), string(model.EdgePublishes), string(model.EdgeConsumes),
	string(model.EdgeDependsOn), string(model.EdgeExposes), string(model.EdgeConfigures),
}

// exportFlowKinds are what a request does next: the pipeline's walk.
var exportFlowKinds = []string{
	string(model.EdgeCalls), string(model.EdgeInstantiates), string(model.EdgeReads),
	string(model.EdgeWrites), string(model.EdgePublishes),
}

// exportRadialKinds are what a change to a symbol can reach, either way.
var exportRadialKinds = []string{
	string(model.EdgeCalls), string(model.EdgeInstantiates), string(model.EdgeImplements), string(model.EdgeExtends),
	string(model.EdgeReads), string(model.EdgeWrites), string(model.EdgePublishes), string(model.EdgeConsumes),
}

type uiExportOptions struct {
	View  string
	At    string
	Out   string
	SVG   bool
	Depth int
	Floor string
}

func newUIExportCmd(g *Global) *cobra.Command {
	var opts uiExportOptions
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write one portal view as a single self-contained HTML or SVG file",
		Long: `Writes one view of the index as a single file that opens in any browser,
offline, with nothing else installed.

Views:
  map        what the entries of a directory depend on, summed from the index
  pipeline   routes, their handlers, what those call, and the tables reached
  radial     what a symbol calls and what calls it, in rings by distance
  cluster    the directories under a path as groups, with their largest files
  sequence   the calls a symbol makes, in source order, as a sequence diagram
  tables     the tables used under a path, who reads and writes them, and the
             column facts the index read

--at is a directory, a file or a symbol name. map, cluster and tables take a
path; radial and sequence take a symbol, or a path, to start from the first
route handler under it; pipeline takes either.

The file is self-contained: its CSS, SVG and script are inline, it links to
nothing, and its Content-Security-Policy refuses every request, so opening it
fetches nothing. Its header names the index revision and the confidence
legend. Nodes from secret-bearing paths (.env files, keys, credentials,
secrets/ directories) are left out and counted, never named. The same index
and flags write the same bytes.

It carries the structure of your code, so it is written only when you ask for
it, with permissions for you alone (0600).

  graphlume ui export --view pipeline --out pipeline.html
  graphlume ui export --view radial --at CreateOrder --out create-order.html
  graphlume ui export --view map --at services/ --svg --out services.svg`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUIExport(cmd, g, opts)
		},
	}
	cmd.Flags().StringVar(&opts.View, "view", exportMap, "view to draw: "+strings.Join(exportViews, ", "))
	cmd.Flags().StringVar(&opts.At, "at", "", "directory, file or symbol name the view is drawn at (default: the whole index)")
	cmd.Flags().StringVarP(&opts.Out, "out", "o", "", "file to write (required); - writes to stdout")
	cmd.Flags().BoolVar(&opts.SVG, "svg", false, "write a standalone SVG instead of an HTML page")
	cmd.Flags().IntVar(&opts.Depth, "depth", 3, "hops to follow from the start, 1 to 6 (pipeline and sequence; radial draws at most 2)")
	cmd.Flags().StringVar(&opts.Floor, "min-confidence", string(model.ConfidenceMedium),
		"weakest relationship drawn: exact, high, medium or low")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

func runUIExport(cmd *cobra.Command, g *Global, opts uiExportOptions) error {
	ctx := cmd.Context()
	view := strings.ToLower(strings.TrimSpace(opts.View))
	if !slices.Contains(exportViews, view) {
		return fmt.Errorf("--view %q: want one of %s", opts.View, strings.Join(exportViews, ", "))
	}
	floor := model.Confidence(strings.ToLower(strings.TrimSpace(opts.Floor)))
	if !floor.Valid() {
		return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", opts.Floor)
	}
	if opts.Depth < 1 || opts.Depth > exportMaxDepth {
		return fmt.Errorf("--depth %d: want 1 to %d", opts.Depth, exportMaxDepth)
	}
	out := strings.TrimSpace(opts.Out)
	if out == "" {
		return errors.New("--out is required: the file to write, or - for stdout")
	}

	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()

	x := &exportBuilder{ctx: ctx, s: s, floor: floor, depth: opts.Depth, withheld: map[string]bool{}}
	stopBuild := busyOn(cmd.ErrOrStderr(), "Building the "+view+" view")
	doc, err := x.build(view, opts.At)
	stopBuild()
	if err != nil {
		return err
	}
	run, err := s.reg.Run(ctx, s.runID)
	if err != nil {
		return fmt.Errorf("read the index run: %w", err)
	}
	doc.Revision = run.GitRevision
	doc.Facts = append([][2]string{{"Run", strconv.FormatInt(run.ID, 10)}}, doc.Facts...)
	if run.FinishedUnix > 0 {
		doc.Facts = append(doc.Facts, [2]string{"Indexed", time.Unix(run.FinishedUnix, 0).UTC().Format("2006-01-02 15:04 UTC")})
	}
	doc.Facts = append(doc.Facts,
		[2]string{"Edges drawn", string(floor) + " or stronger"},
		[2]string{"Written by", "graphlume " + Version})
	doc.Withheld = len(x.withheld)

	var buf bytes.Buffer
	if opts.SVG {
		err = static.WriteSVG(&buf, doc)
	} else {
		err = static.WriteHTML(&buf, doc)
	}
	if err != nil {
		return err
	}

	w := cmd.OutOrStdout()
	if out == "-" {
		_, err = w.Write(buf.Bytes())
		return err
	}
	if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", out, err)
	}
	format := "html"
	if opts.SVG {
		format = "svg"
	}
	if g.JSON {
		return emitJSON(w, map[string]any{
			"out": out, "view": view, "format": format, "bytes": buf.Len(),
			"nodes": len(doc.Nodes), "edges": len(doc.Edges), "withheld": doc.Withheld,
			"git_revision": run.GitRevision, "run_id": run.ID,
		})
	}
	fmt.Fprintf(w, donePrefix(w)+"Wrote the %s view to %s (%s, %d bytes): %d nodes, %d edges.\n",
		view, out, format, buf.Len(), len(doc.Nodes), len(doc.Edges))
	if doc.Withheld > 0 {
		fmt.Fprintf(w, "Left out %s from secret-bearing paths.\n", exportCount(doc.Withheld, "item"))
	}
	fmt.Fprintln(w, "The file is self-contained: it opens offline and requests nothing.")
	return nil
}

// exportBuilder gathers one view from the index.
type exportBuilder struct {
	ctx   stdctx.Context
	s     *session
	floor model.Confidence
	depth int
	// withheld is every distinct item left out for its path.
	withheld map[string]bool
	files    []registry.FolderFile
}

// secret reports whether path is secret-bearing, and counts what it withholds.
func (x *exportBuilder) secret(path, item string) bool {
	if path == "" || !security.IsSecretBearingPath(path) {
		return false
	}
	x.withheld[path+"\x00"+item] = true
	return true
}

// exportScope is what --at named.
type exportScope struct {
	// base is "" for the whole index, a directory with a trailing slash, or a
	// file path.
	base string
	sym  *registry.SymbolHit
}

func (sc exportScope) where() string {
	switch {
	case sc.sym != nil:
		return sc.sym.Name
	case sc.base == "":
		return "the whole index"
	}
	return sc.base
}

func underBase(path, base string) bool {
	if base == "" {
		return true
	}
	if strings.HasSuffix(base, "/") {
		return strings.HasPrefix(path, base)
	}
	return path == base
}

func (x *exportBuilder) folderFiles() ([]registry.FolderFile, error) {
	if x.files != nil {
		return x.files, nil
	}
	files, err := x.s.reg.FolderFiles(x.ctx, x.s.runID)
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	x.files = files
	return files, nil
}

// scope reads --at: an indexed file, a directory holding indexed files, or a
// symbol name, tried in that order.
func (x *exportBuilder) scope(at string) (exportScope, error) {
	at = strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(at), `\`, "/"), "./")
	if at == "" || at == "." || at == "/" {
		return exportScope{}, nil
	}
	if security.IsSecretBearingPath(at) {
		return exportScope{}, fmt.Errorf("--at %q is a secret-bearing path; an export leaves those out", at)
	}
	files, err := x.folderFiles()
	if err != nil {
		return exportScope{}, err
	}
	dir := strings.TrimSuffix(at, "/") + "/"
	for _, f := range files {
		if f.Path == at {
			return exportScope{base: at}, nil
		}
		if strings.HasPrefix(f.Path, dir) {
			return exportScope{base: dir}, nil
		}
	}
	if strings.HasSuffix(at, "/") {
		return exportScope{}, fmt.Errorf("--at %q: no indexed file is under that directory", at)
	}
	target, _, err := resolveTarget(x.ctx, x.s, at, "")
	if err != nil {
		return exportScope{}, fmt.Errorf("--at %q is not an indexed path, and %w", at, err)
	}
	if security.IsSecretBearingPath(target.FilePath) {
		return exportScope{}, fmt.Errorf("--at %q is defined in a secret-bearing path; an export leaves those out", at)
	}
	return exportScope{sym: &target}, nil
}

func (x *exportBuilder) build(view, at string) (*static.Doc, error) {
	sc, err := x.scope(at)
	if err != nil {
		return nil, err
	}
	switch view {
	case exportMap, exportCluster, exportTables:
		if sc.sym != nil {
			return nil, fmt.Errorf("the %s view is drawn at a path; --at %q names a symbol", view, at)
		}
	}
	var d *static.Doc
	switch view {
	case exportMap:
		d, err = x.mapView(sc)
	case exportCluster:
		d, err = x.clusterView(sc)
	case exportPipeline:
		d, err = x.pipelineView(sc)
	case exportRadial:
		d, err = x.radialView(sc)
	case exportSequence:
		d, err = x.sequenceView(sc)
	default:
		d, err = x.tablesView(sc)
	}
	if err != nil {
		return nil, err
	}
	d.Facts = append([][2]string{{"View", view}, {"At", sc.where()}}, d.Facts...)
	return d, nil
}

// childKey is the entry of base that path is in: a directory with a trailing
// slash, or the file itself.
func exportChildKey(path, base string) string {
	rest := path[len(base):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return base + rest[:i+1]
	}
	return path
}

type exportChild struct {
	key     string
	files   int
	symbols int64
	members []registry.FolderFile
}

// children are base's entries holding indexed files, largest first, and how
// many were cut. A file id maps to its entry.
func (x *exportBuilder) children(base string, limit int) ([]*exportChild, map[int64]string, int, error) {
	if base != "" && !strings.HasSuffix(base, "/") {
		return nil, nil, 0, fmt.Errorf("--at %q is a file; this view is drawn at a directory", base)
	}
	files, err := x.folderFiles()
	if err != nil {
		return nil, nil, 0, err
	}
	byKey := map[string]*exportChild{}
	var all []*exportChild
	for _, f := range files {
		if !underBase(f.Path, base) || x.secret(f.Path, "") {
			continue
		}
		k := exportChildKey(f.Path, base)
		c := byKey[k]
		if c == nil {
			c = &exportChild{key: k}
			byKey[k] = c
			all = append(all, c)
		}
		c.files++
		c.symbols += f.Symbols
		c.members = append(c.members, f)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].symbols != all[j].symbols {
			return all[i].symbols > all[j].symbols
		}
		return all[i].key < all[j].key
	})
	cut := 0
	if len(all) > limit {
		cut = len(all) - limit
		all = all[:limit]
	}
	owner := map[int64]string{}
	for _, c := range all {
		for _, f := range c.members {
			owner[f.ID] = c.key
		}
	}
	return all, owner, cut, nil
}

type pairSum struct {
	from, to                 string
	exact, high, medium, low int64
}

func (p *pairSum) strongest() string {
	switch {
	case p.exact > 0:
		return string(model.ConfidenceExact)
	case p.high > 0:
		return string(model.ConfidenceHigh)
	case p.medium > 0:
		return string(model.ConfidenceMedium)
	}
	return string(model.ConfidenceLow)
}

// childEdges sums the file rollup by entry: one edge per ordered pair of
// entries, at its strongest tier, counting every relationship it stands for.
func (x *exportBuilder) childEdges(owner map[int64]string, order map[string]int) ([]static.Edge, error) {
	rollup, err := x.s.reg.FileEdgeRollup(x.ctx, x.s.runID, exportMapKinds, x.floor)
	if err != nil {
		return nil, err
	}
	sums := map[[2]string]*pairSum{}
	var pairs []*pairSum
	for _, r := range rollup {
		a, okA := owner[r.SrcID]
		z, okZ := owner[r.DstID]
		if !okA || !okZ || a == z {
			continue
		}
		k := [2]string{a, z}
		p := sums[k]
		if p == nil {
			p = &pairSum{from: a, to: z}
			sums[k] = p
			pairs = append(pairs, p)
		}
		p.exact += r.Exact
		p.high += r.High
		p.medium += r.Medium
		p.low += r.Low
	}
	sort.Slice(pairs, func(i, j int) bool {
		if order[pairs[i].from] != order[pairs[j].from] {
			return order[pairs[i].from] < order[pairs[j].from]
		}
		return order[pairs[i].to] < order[pairs[j].to]
	})
	edges := make([]static.Edge, 0, len(pairs))
	for _, p := range pairs {
		edges = append(edges, static.Edge{
			From: "p:" + p.from, To: "p:" + p.to, Kind: "relationships", Confidence: p.strongest(),
			Count: int(p.exact + p.high + p.medium + p.low),
		})
	}
	return edges, nil
}

// exportCount is n and the word for n of them.
func exportCount(n int, word string) string {
	return strconv.Itoa(n) + " " + plural(n, word, word+"s")
}

func (x *exportBuilder) mapView(sc exportScope) (*static.Doc, error) {
	kids, owner, cut, err := x.children(sc.base, exportMaxChildren)
	if err != nil {
		return nil, err
	}
	order := map[string]int{}
	nodes := make([]static.Node, 0, len(kids))
	for i, c := range kids {
		order[c.key] = i
		tag := "FILE"
		label := strings.TrimPrefix(c.key, sc.base)
		if strings.HasSuffix(c.key, "/") {
			tag = "DIRECTORY · " + exportCount(c.files, "file")
		}
		nodes = append(nodes, static.Node{ID: "p:" + c.key, Label: label, Tag: tag + " · " + exportCount(int(c.symbols), "definition"), Path: c.key})
	}
	edges, err := x.childEdges(owner, order)
	if err != nil {
		return nil, err
	}
	static.AssignLayers(nodes, edges)
	notes := []string{fmt.Sprintf("Each entry of %s and the relationships between them, summed from the index by file: "+
		"an arrow stands for every relationship from one entry into the other, drawn at the strongest confidence among them, "+
		"and its number is how many there are.", sc.where())}
	if cut > 0 {
		notes = append(notes, fmt.Sprintf("The %d entries with the most definitions are drawn; %d more are not.", len(kids), cut))
	}
	return &static.Doc{
		Title: "Map of " + sc.where(), Layout: static.Layered, Nodes: nodes, Edges: edges, Notes: notes,
	}, nil
}

func (x *exportBuilder) clusterView(sc exportScope) (*static.Doc, error) {
	kids, owner, cut, err := x.children(sc.base, exportMaxGroups)
	if err != nil {
		return nil, err
	}
	// Files directly in base share one group, so a group is always a place.
	loose := "(files in " + sc.where() + ")"
	order := map[string]int{}
	var groups []*exportChild
	var looseGroup *exportChild
	for _, c := range kids {
		if strings.HasSuffix(c.key, "/") {
			groups = append(groups, c)
			continue
		}
		if looseGroup == nil {
			looseGroup = &exportChild{key: loose}
			groups = append(groups, looseGroup)
		}
		looseGroup.files++
		looseGroup.symbols += c.symbols
		looseGroup.members = append(looseGroup.members, c.members...)
		for _, f := range c.members {
			owner[f.ID] = loose
		}
	}
	var nodes []static.Node
	for i, gr := range groups {
		order[gr.key] = i
		label := strings.TrimPrefix(gr.key, sc.base)
		if gr == looseGroup {
			label = loose
		}
		gid := "p:" + gr.key
		nodes = append(nodes, static.Node{ID: gid, Label: label, Path: gr.key,
			Tag: strings.ToUpper(exportCount(gr.files, "file")) + " · " + strings.ToUpper(exportCount(int(gr.symbols), "definition"))})
		members := append([]registry.FolderFile(nil), gr.members...)
		sort.SliceStable(members, func(i, j int) bool {
			if members[i].Symbols != members[j].Symbols {
				return members[i].Symbols > members[j].Symbols
			}
			return members[i].Path < members[j].Path
		})
		for k, m := range members {
			if k == exportMaxMembers {
				break
			}
			rel := strings.TrimPrefix(m.Path, sc.base)
			if gr != looseGroup {
				rel = strings.TrimPrefix(m.Path, gr.key)
			}
			nodes = append(nodes, static.Node{ID: "f:" + m.Path, Label: rel, Path: m.Path, Group: gid,
				Tag: strconv.FormatInt(m.Symbols, 10) + " defs"})
		}
	}
	edges, err := x.childEdges(owner, order)
	if err != nil {
		return nil, err
	}
	notes := []string{fmt.Sprintf("The directories of %s as groups, each listing up to %d of its files with the most definitions. "+
		"A line joins two groups when the index holds relationships from one into the other; it is thicker for more, "+
		"drawn at the strongest confidence among them, and its number is how many there are.", sc.where(), exportMaxMembers)}
	if cut > 0 {
		notes = append(notes, fmt.Sprintf("The %d entries with the most definitions are drawn; %d more are not.", len(kids), cut))
	}
	return &static.Doc{
		Title: "Clusters under " + sc.where(), Layout: static.Clusters, Nodes: nodes, Edges: edges, Notes: notes,
	}, nil
}

// graphAcc collects the nodes and edges of a walk, each once.
type graphAcc struct {
	nodes []static.Node
	index map[int64]int
	edges []static.Edge
	seen  map[[3]string]bool
}

func newGraphAcc() *graphAcc {
	return &graphAcc{index: map[int64]int{}, seen: map[[3]string]bool{}}
}

func symID(id int64) string { return "s" + strconv.FormatInt(id, 10) }

func symNode(h registry.SymbolHit, col int) static.Node {
	tag := strings.ToUpper(h.Kind)
	if dir := dirOf(h.FilePath); dir != "" {
		tag += " · " + dir
	}
	return static.Node{ID: symID(h.ID), Label: h.Name, Tag: tag, Path: h.FilePath, Line: h.StartLine, Col: col}
}

// dirOf is the last two directories a file is in, enough to tell services
// and layers apart on a box; the full path is in the node's tooltip.
func dirOf(path string) string {
	i := strings.LastIndexByte(path, '/')
	if i <= 0 {
		return ""
	}
	dir := path[:i]
	parts := strings.Split(dir, "/")
	if len(parts) > 2 {
		return strings.Join(parts[len(parts)-2:], "/")
	}
	return dir
}

func (a *graphAcc) has(id int64) bool { _, ok := a.index[id]; return ok }

func (a *graphAcc) add(h registry.SymbolHit, col int) {
	if !a.has(h.ID) {
		a.index[h.ID] = len(a.nodes)
		a.nodes = append(a.nodes, symNode(h, col))
	}
}

func (a *graphAcc) edge(e static.Edge) {
	k := [3]string{e.From, e.To, e.Kind}
	if !a.seen[k] {
		a.seen[k] = true
		a.edges = append(a.edges, e)
	}
}

// neighbour is one relationship of a symbol, with the symbol at its far end.
type neighbour struct {
	hit   registry.EdgeHit
	other registry.SymbolHit
}

// neighbours lists a symbol's relationships of the given kinds at or above
// the floor, the far end resolved, secret-bearing ends left out, in an order
// that depends on the index alone: strongest first, then by where the
// evidence is.
func (x *exportBuilder) neighbours(id int64, incoming bool, kinds []string, limit int, within string) ([]neighbour, error) {
	filter := registry.EdgeFilter{Kinds: kinds, MinConfidence: x.floor, Within: within}
	var hits []registry.EdgeHit
	var err error
	if incoming {
		hits, err = x.s.reg.IncomingEdges(x.ctx, x.s.runID, id, limit, filter)
	} else {
		hits, err = x.s.reg.OutgoingEdges(x.ctx, x.s.runID, id, limit, filter)
	}
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(hits))
	for _, h := range hits {
		if incoming {
			ids = append(ids, h.SrcID)
		} else {
			ids = append(ids, h.DstID)
		}
	}
	syms, err := x.s.reg.SymbolsByIDs(x.ctx, x.s.runID, ids)
	if err != nil {
		return nil, err
	}
	out := make([]neighbour, 0, len(hits))
	for i, h := range hits {
		other, ok := syms[ids[i]]
		if !ok {
			continue
		}
		if x.secret(other.FilePath, other.Name) || x.secret(h.EvidenceFile, other.Name) {
			continue
		}
		out = append(out, neighbour{hit: h, other: other})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].hit, out[j].hit
		if ra, rb := model.Confidence(a.Confidence).Rank(), model.Confidence(b.Confidence).Rank(); ra != rb {
			return ra > rb
		}
		if a.EvidenceFile != b.EvidenceFile {
			return a.EvidenceFile < b.EvidenceFile
		}
		if a.EvidenceLine != b.EvidenceLine {
			return a.EvidenceLine < b.EvidenceLine
		}
		if a.EvidenceCol != b.EvidenceCol {
			return a.EvidenceCol < b.EvidenceCol
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return out[i].other.ID < out[j].other.ID
	})
	return out, nil
}

func (x *exportBuilder) symbol(id int64) (registry.SymbolHit, bool, error) {
	m, err := x.s.reg.SymbolsByIDs(x.ctx, x.s.runID, []int64{id})
	if err != nil {
		return registry.SymbolHit{}, false, err
	}
	h, ok := m[id]
	return h, ok, nil
}

func flowEdge(from, to int64, h registry.EdgeHit) static.Edge {
	return static.Edge{From: symID(from), To: symID(to), Kind: h.Kind, Confidence: h.Confidence}
}

func (x *exportBuilder) pipelineView(sc exportScope) (*static.Doc, error) {
	eps, err := x.s.reg.EndpointReport(x.ctx, x.s.runID)
	if err != nil {
		return nil, err
	}
	acc := newGraphAcc()
	routes, handlers, hiddenRoutes := 0, 0, 0
	var frontier []registry.SymbolHit
	if sc.sym != nil && sc.sym.Kind != string(model.KindEndpoint) {
		// A handler named directly: the routes it serves, then what it calls.
		for _, ep := range eps {
			if ep.HandlerID != sc.sym.ID || x.secret(ep.FilePath, ep.Signature) {
				continue
			}
			if h, ok, err := x.symbol(ep.SymbolID); err != nil {
				return nil, err
			} else if ok && routes < exportMaxColumn {
				acc.add(h, 0)
				routes++
			}
		}
		acc.add(*sc.sym, 1)
		handlers = 1
		frontier = append(frontier, *sc.sym)
		for _, ep := range eps {
			if ep.HandlerID == sc.sym.ID && acc.has(ep.SymbolID) {
				acc.edge(static.Edge{From: symID(ep.SymbolID), To: symID(sc.sym.ID), Kind: string(model.EdgeExposes),
					Confidence: x.exposesConfidence(ep.SymbolID, sc.sym.ID)})
			}
		}
	} else {
		for _, ep := range eps {
			if sc.sym != nil && ep.SymbolID != sc.sym.ID {
				continue
			}
			if sc.sym == nil && !underBase(ep.FilePath, sc.base) && !underBase(ep.HandlerPath, sc.base) {
				continue
			}
			if x.secret(ep.FilePath, ep.Signature) || acc.has(ep.SymbolID) {
				continue
			}
			if routes == exportMaxColumn {
				hiddenRoutes++
				continue
			}
			route, ok, err := x.symbol(ep.SymbolID)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			acc.add(route, 0)
			routes++
			served, err := x.neighbours(ep.SymbolID, false, []string{string(model.EdgeExposes)}, exportMaxPerNode, "")
			if err != nil {
				return nil, err
			}
			for _, n := range served {
				if !acc.has(n.other.ID) {
					if handlers == exportMaxColumn {
						continue
					}
					acc.add(n.other, 1)
					handlers++
					frontier = append(frontier, n.other)
				}
				acc.edge(flowEdge(ep.SymbolID, n.other.ID, n.hit))
			}
		}
	}
	if routes == 0 && handlers == 0 {
		return nil, fmt.Errorf("no HTTP route is served from %s at %s confidence or stronger; "+
			"name a directory that declares routes, a handler, or lower --min-confidence", sc.where(), x.floor)
	}

	// Walk what the handlers do, hop by hop; tables collect in the last column.
	type placed struct {
		hit registry.SymbolHit
		hop int
	}
	var walked, data []placed
	perHop := map[int]int{}
	cutNodes := 0
	for hop := 1; hop <= x.depth && len(frontier) > 0; hop++ {
		var next []registry.SymbolHit
		for _, from := range frontier {
			out, err := x.neighbours(from.ID, false, exportFlowKinds, exportMaxPerNode, "")
			if err != nil {
				return nil, err
			}
			for _, n := range out {
				if !acc.has(n.other.ID) {
					isData := n.other.Kind == string(model.KindTable)
					if isData {
						if len(data) == exportMaxColumn {
							cutNodes++
							continue
						}
						data = append(data, placed{n.other, hop})
					} else {
						if perHop[hop] == exportMaxColumn {
							cutNodes++
							continue
						}
						perHop[hop]++
						walked = append(walked, placed{n.other, hop})
						next = append(next, n.other)
					}
					acc.add(n.other, 1+hop)
				}
				acc.edge(flowEdge(from.ID, n.other.ID, n.hit))
			}
		}
		frontier = next
	}
	lastHop := 0
	for _, p := range walked {
		lastHop = max(lastHop, p.hop)
	}
	columns := []string{"1. ROUTES", "2. HANDLERS"}
	for hop := 1; hop <= lastHop; hop++ {
		title := fmt.Sprintf("%d. CALL %d", hop+2, hop)
		if hop == 1 {
			title = "3. WHAT THEY CALL"
		}
		columns = append(columns, title)
	}
	if len(data) > 0 {
		columns = append(columns, fmt.Sprintf("%d. DATA", len(columns)+1))
		for _, p := range data {
			acc.nodes[acc.index[p.hit.ID]].Col = len(columns) - 1
		}
	}
	notes := []string{fmt.Sprintf("%s under %s, the handlers that serve them, what those call (%s deep), and the tables reached. "+
		"Every arrow is an edge in the index; hover one for its kind and confidence.",
		exportCount(routes, "route"), sc.where(), exportCount(x.depth, "hop"))}
	if hiddenRoutes > 0 || cutNodes > 0 {
		notes = append(notes, fmt.Sprintf("Cut for legibility: %s and %s not drawn (at most %d per column, %d relationships followed per node).",
			exportCount(hiddenRoutes, "route"), exportCount(cutNodes, "further node"), exportMaxColumn, exportMaxPerNode))
	}
	return &static.Doc{
		Title: "Request pipeline under " + sc.where(), Layout: static.Layered, Columns: columns,
		Nodes: acc.nodes, Edges: acc.edges, Notes: notes,
	}, nil
}

// exposesConfidence is the confidence of the route's EXPOSES edge to the
// handler, or low when no edge at the floor says so.
func (x *exportBuilder) exposesConfidence(route, handler int64) string {
	out, err := x.neighbours(route, false, []string{string(model.EdgeExposes)}, exportMaxPerNode, "")
	if err == nil {
		for _, n := range out {
			if n.other.ID == handler {
				return n.hit.Confidence
			}
		}
	}
	return string(model.ConfidenceLow)
}

// startSymbol is the symbol a radial or sequence view starts from: the one
// --at named, else the handler of the first route under the path.
func (x *exportBuilder) startSymbol(sc exportScope, view string) (registry.SymbolHit, error) {
	if sc.sym != nil {
		return *sc.sym, nil
	}
	eps, err := x.s.reg.EndpointReport(x.ctx, x.s.runID)
	if err != nil {
		return registry.SymbolHit{}, err
	}
	for _, ep := range eps {
		if ep.HandlerID == 0 || !underBase(ep.FilePath, sc.base) || security.IsSecretBearingPath(ep.HandlerPath) {
			continue
		}
		if h, ok, err := x.symbol(ep.HandlerID); err != nil {
			return registry.SymbolHit{}, err
		} else if ok {
			return h, nil
		}
	}
	return registry.SymbolHit{}, fmt.Errorf("the %s view starts at a symbol, and no route handler is under %s; "+
		"give --at a symbol name", view, sc.where())
}

func (x *exportBuilder) radialView(sc exportScope) (*static.Doc, error) {
	centre, err := x.startSymbol(sc, exportRadial)
	if err != nil {
		return nil, err
	}
	acc := newGraphAcc()
	acc.add(centre, 0)
	rings := min(x.depth, 2)
	frontier := []registry.SymbolHit{centre}
	cut := 0
	for ring := 1; ring <= rings; ring++ {
		var next []registry.SymbolHit
		onRing := 0
		limit := exportMaxPerNode * 2
		if ring > 1 {
			limit = exportMaxPerNode / 2
		}
		for _, from := range frontier {
			for _, incoming := range []bool{true, false} {
				ns, err := x.neighbours(from.ID, incoming, exportRadialKinds, limit, "")
				if err != nil {
					return nil, err
				}
				for _, n := range ns {
					if !acc.has(n.other.ID) {
						if onRing == exportMaxRing {
							cut++
							continue
						}
						onRing++
						acc.add(n.other, ring)
						next = append(next, n.other)
					}
					if incoming {
						acc.edge(flowEdge(n.other.ID, from.ID, n.hit))
					} else {
						acc.edge(flowEdge(from.ID, n.other.ID, n.hit))
					}
				}
			}
		}
		frontier = next
	}
	notes := []string{fmt.Sprintf("What %s calls, reads and writes, and what calls it, in rings by distance (%s). "+
		"Arrows point from caller to callee.", centre.Name, exportCount(rings, "ring"))}
	if cut > 0 {
		notes = append(notes, fmt.Sprintf("%s not drawn: at most %d per ring.", exportCount(cut, "further symbol"), exportMaxRing))
	}
	return &static.Doc{
		Title: "Radial view of " + centre.Name, Layout: static.Radial, Columns: []string{"", "1 HOP", "2 HOPS"},
		Nodes: acc.nodes, Edges: acc.edges, Notes: notes,
	}, nil
}

func (x *exportBuilder) sequenceView(sc exportScope) (*static.Doc, error) {
	entry, err := x.startSymbol(sc, exportSequence)
	if err != nil {
		return nil, err
	}
	acc := newGraphAcc()
	acc.add(entry, 0)
	visited := map[int64]bool{entry.ID: true}
	seq, skippedLines, skippedMsgs := 0, 0, 0
	calls := []string{string(model.EdgeCalls)}
	var visit func(id int64, depth int) error
	visit = func(id int64, depth int) error {
		out, err := x.neighbours(id, false, calls, exportMaxPerNode, "")
		if err != nil {
			return err
		}
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i].hit, out[j].hit
			if a.EvidenceLine != b.EvidenceLine {
				return a.EvidenceLine < b.EvidenceLine
			}
			return a.EvidenceCol < b.EvidenceCol
		})
		for _, n := range out {
			if !acc.has(n.other.ID) {
				if len(acc.nodes) == exportMaxParticipants {
					skippedLines++
					continue
				}
				acc.add(n.other, len(acc.nodes))
			}
			if seq == exportMaxMessages {
				skippedMsgs++
				continue
			}
			seq++
			label := n.other.Name
			if n.hit.EvidenceLine > 0 {
				label += " · line " + strconv.Itoa(n.hit.EvidenceLine)
			}
			acc.edges = append(acc.edges, static.Edge{From: symID(id), To: symID(n.other.ID), Kind: n.hit.Kind,
				Confidence: n.hit.Confidence, Seq: seq, Label: label})
			if !visited[n.other.ID] && depth < x.depth {
				visited[n.other.ID] = true
				if err := visit(n.other.ID, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(entry.ID, 1); err != nil {
		return nil, err
	}
	notes := []string{fmt.Sprintf("The calls %s makes, in source order, followed %s deep: each message is a CALLS edge in the index, "+
		"numbered in the order a reader meets it, and each callee's own calls follow it the first time it is reached.",
		entry.Name, exportCount(x.depth, "call"))}
	if skippedLines > 0 || skippedMsgs > 0 {
		notes = append(notes, fmt.Sprintf("Cut for legibility: %s and %s not drawn (at most %d lifelines and %d messages).",
			exportCount(skippedLines, "call to a further symbol"), exportCount(skippedMsgs, "further message"),
			exportMaxParticipants, exportMaxMessages))
	}
	return &static.Doc{
		Title: "Call sequence from " + entry.Name, Layout: static.Sequence, Nodes: acc.nodes, Edges: acc.edges, Notes: notes,
	}, nil
}

func (x *exportBuilder) tablesView(sc exportScope) (*static.Doc, error) {
	usage, err := x.s.reg.TableUsageReportWithin(x.ctx, x.s.runID, sc.base)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(usage, func(i, j int) bool {
		if usage[i].Accesses != usage[j].Accesses {
			return usage[i].Accesses > usage[j].Accesses
		}
		if usage[i].Table != usage[j].Table {
			return usage[i].Table < usage[j].Table
		}
		return usage[i].SymbolID < usage[j].SymbolID
	})
	acc := newGraphAcc()
	var tableNodes []static.Node
	shown := map[string]bool{}
	cut := 0
	var facts [][]string
	factsCut := 0
	for _, u := range usage {
		if shown[u.Table] {
			continue
		}
		if len(tableNodes) == exportMaxTables {
			cut++
			continue
		}
		shown[u.Table] = true
		id := "t:" + u.Table
		path := ""
		if u.SymbolID > 0 {
			id = symID(u.SymbolID)
			h, ok, err := x.symbol(u.SymbolID)
			if err != nil {
				return nil, err
			}
			if ok {
				path = h.FilePath
			}
		}
		if x.secret(path, u.Table) {
			continue
		}
		tag := fmt.Sprintf("TABLE · %d READ · %d WRITE", u.Readers, u.Writers)
		if !u.Declared {
			tag = fmt.Sprintf("NOT DECLARED HERE · %d READ · %d WRITE", u.Readers, u.Writers)
		}
		tableNodes = append(tableNodes, static.Node{ID: id, Label: u.Table, Tag: tag, Path: path, Col: 1})
		if u.SymbolID > 0 {
			users, err := x.neighbours(u.SymbolID, true,
				[]string{string(model.EdgeReads), string(model.EdgeWrites)}, exportMaxTableUsers, sc.base)
			if err != nil {
				return nil, err
			}
			for _, n := range users {
				acc.add(n.other, 0)
				acc.edge(static.Edge{From: symID(n.other.ID), To: id, Kind: n.hit.Kind, Confidence: n.hit.Confidence})
			}
		}
		cols, err := x.s.reg.TableColumns(x.ctx, x.s.runID, u.Table)
		if err != nil {
			return nil, err
		}
		for _, c := range cols {
			if x.secret(c.Path, u.Table+"."+c.Column) {
				continue
			}
			if len(facts) == exportMaxColumnFacts {
				factsCut++
				continue
			}
			where := c.Path
			if c.Line > 0 {
				where += ":" + strconv.Itoa(c.Line)
			}
			facts = append(facts, []string{u.Table, c.Column, c.DataType, c.Confidence, c.Operation, c.Origin, where})
		}
	}
	if len(tableNodes) == 0 {
		return nil, fmt.Errorf("no table is read or written under %s in this index", sc.where())
	}
	doc := &static.Doc{
		Title: "Tables used under " + sc.where(), Layout: static.Layered,
		Columns: []string{"CODE THAT READS OR WRITES", "TABLES"},
		Nodes:   append(acc.nodes, tableNodes...), Edges: acc.edges,
		Notes: []string{fmt.Sprintf("The tables %s reads or writes, with up to %d of the definitions whose READS or WRITES edges reach each one. "+
			"A table not declared here is named by a query only: the repository uses it but does not own it.",
			sc.where(), exportMaxTableUsers)},
	}
	if cut > 0 {
		doc.Notes = append(doc.Notes, fmt.Sprintf("The %d tables with the most accesses are drawn; %d more are not.", exportMaxTables, cut))
	}
	if len(facts) > 0 {
		note := "One row per statement that declares or changes a column, at the confidence its source earns; a migration's facts are medium or low."
		if factsCut > 0 {
			note += fmt.Sprintf(" The first %d rows are listed; %d more are not.", exportMaxColumnFacts, factsCut)
		}
		doc.Sections = append(doc.Sections, static.Section{
			Title:  "Column facts",
			Header: []string{"Table", "Column", "Type", "Confidence", "Statement", "Source", "Where"},
			Rows:   facts, Note: note,
		})
	}
	return doc, nil
}
