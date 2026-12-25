package parse

// Syntax trees kept for the files an editor has open.
//
// WHY. Indexing parses a file once and drops its tree: the tree is large and
// the next parse of that file is a commit away. A file being edited is the
// opposite case. Its next version arrives a keystroke later and differs by a
// few bytes, and parsing 5,000 lines from nothing for every keystroke costs
// far more than an edit check can spend. So OpenTrees keeps the last tree of
// each open file, and an edit that arrives as a byte range is applied to that
// tree (Tree.Edit) and reparsed incrementally, reusing every subtree the edit
// did not touch.
//
// STATUS. OpenTrees is a library with no production caller yet: nothing in
// `serve` constructs it. It is for the editor's change path (a didChange that
// carries byte ranges), which is not built; until then every edit check
// parses in full. Whoever wires it passes the plain parse registry
// (parse.NewRegistry), not a wrapper such as the pipeline's parse-cache
// registry: parserFor needs the registry's own *genericParser, and every file
// of a wrapping registry would be refused.
//
// WHAT IS KEPT. At most DefaultOpenTrees trees (or the capacity given), least
// recently used first out. A tree is memory sized to its file, so the cap is
// what keeps an editor session with hundreds of tabs from holding hundreds of
// trees.
//
// WHEN IT FALLS BACK. An incremental reparse is only as right as the edit it is
// told about. Before an edit is applied it is checked against the two texts:
// the range lies inside both, the lengths add up, and the bytes before and
// after the range are the same in both. An edit that fails any of these, a
// file with no kept tree, and an incremental parse that errs or stops short are
// all parsed in full, the same as the first time the file was opened. A full
// parse is slower, never wrong, and leaves a tree for the next edit.
//
// NO FLAG, NO CLOCK. Every parse this file keeps a tree from runs without the
// cancellation flag and wall-clock limit indexing parses under. With either
// set, the library re-checks each incremental result by parsing the whole file
// again, and a tree produced under them taints every reparse made from it the
// same way: measured on a 5,000-line Go file, a one-word edit costs 5 ms
// without the controls and 40 ms with them, which is a full parse. So a file
// is first parsed under the budget, as indexing would, which proves it is read
// to the end in bounded time; only then is it parsed again without the
// controls for the tree that is kept. An incremental reparse reads only what
// the edit touched of a file already proven tractable. ctx is checked before
// and after each parse.
//
// WHAT IS READ. The definitions the language's tags query finds in the tree,
// as TaggedSymbols: the same seam the parser backends answer through. It is a
// check of what an edit changed, not an index update; the file's full Result
// (references, imports, receivers) still comes from Parse.

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/sutrakam/graphlume/internal/notebook"

	ts "github.com/odvcencio/gotreesitter"
)

// DefaultOpenTrees is how many open files keep their syntax tree when no
// capacity is given.
const DefaultOpenTrees = 64

// ByteEdit is one change to a file, in byte offsets: the bytes
// [Start, OldEnd) of the old text were replaced by [Start, NewEnd) of the new.
type ByteEdit struct {
	Start  int
	OldEnd int
	NewEnd int
}

// OpenTrees keeps the last syntax tree of each open file. Safe for concurrent
// use; edits are applied one at a time.
type OpenTrees struct {
	reg      Registry
	capacity int

	mu     sync.Mutex
	order  *list.List // of *openTree, most recently used first
	byPath map[string]*list.Element
}

type openTree struct {
	path string
	p    *genericParser
	src  []byte
	tree *ts.Tree
}

// NewOpenTrees keeps trees for files parsed with reg. A capacity of zero or
// less means DefaultOpenTrees.
func NewOpenTrees(reg Registry, capacity int) *OpenTrees {
	if capacity <= 0 {
		capacity = DefaultOpenTrees
	}
	return &OpenTrees{reg: reg, capacity: capacity, order: list.New(), byPath: make(map[string]*list.Element)}
}

// Len is how many trees are kept.
func (o *OpenTrees) Len() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.order.Len()
}

// Close drops the tree kept for path, if any.
func (o *OpenTrees) Close(path string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if el, ok := o.byPath[path]; ok {
		o.drop(el)
	}
}

// Open parses src in full, keeps its tree for path and returns the
// definitions it holds. A tree already kept for path is replaced.
func (o *OpenTrees) Open(ctx context.Context, path string, src []byte) ([]TaggedSymbol, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if el, ok := o.byPath[path]; ok {
		o.drop(el)
	}
	return o.full(ctx, path, src)
}

// Edit applies edit, which turns the file's kept text into newSrc, and returns
// the definitions newSrc holds. incremental reports whether the kept tree was
// reparsed incrementally; false means the file was parsed in full (no kept
// tree, or an edit that does not describe the change). Either way the new tree
// is kept for the next edit.
func (o *OpenTrees) Edit(ctx context.Context, path string, edit ByteEdit, newSrc []byte) (syms []TaggedSymbol, incremental bool, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	el, ok := o.byPath[path]
	if !ok {
		syms, err = o.full(ctx, path, newSrc)
		return syms, false, err
	}
	ot := el.Value.(*openTree)
	src := prepareOpen(ot.p, newSrc)
	if limit := ot.p.cfg.sourceLimit(); len(src) > limit {
		// The kept tree no longer matches any text that will be read.
		o.drop(el)
		return nil, false, errors.New(openTooLarge(len(src), limit))
	}
	if !editApplies(edit, ot.src, src) || edit.NewEnd-edit.Start > maxIncrementalInsert {
		// A large insertion was not part of what the bounded first parse
		// proved tractable, so it goes through the bounded parse again.
		o.drop(el)
		syms, err = o.full(ctx, path, newSrc)
		return syms, false, err
	}
	tree, syms, err := ot.p.reparse(ctx, ot.tree, ot.src, src, edit)
	if cerr := ctx.Err(); cerr != nil {
		tree.Release()
		o.drop(el) // the kept tree carries the edit now and no longer matches its text
		return nil, false, cerr
	}
	if err != nil {
		o.drop(el)
		syms, err = o.full(ctx, path, newSrc)
		return syms, false, err
	}
	// The new tree may share nodes with the old one; each holds its own
	// handle, so releasing the old one leaves the new one whole.
	ot.tree.Release()
	ot.tree, ot.src = tree, src
	o.order.MoveToFront(el)
	return syms, true, nil
}

// full parses src from nothing and keeps the tree unless the parse stopped
// short. Called with o.mu held.
func (o *OpenTrees) full(ctx context.Context, path string, src []byte) ([]TaggedSymbol, error) {
	p, err := o.parserFor(path)
	if err != nil {
		return nil, err
	}
	src = prepareOpen(p, src)
	if limit := p.cfg.sourceLimit(); len(src) > limit {
		return nil, errors.New(openTooLarge(len(src), limit))
	}
	tree, stop, err := p.parseOnceWithin(ctx, src, 0)
	if cerr := ctx.Err(); cerr != nil {
		tree.Release()
		return nil, cerr
	}
	if err != nil {
		return nil, err
	}
	if stop.early {
		// A tree that stopped short is no base for the next edit: the
		// incremental parse would reuse its gaps as if they were the file.
		syms, err := p.editSymbols(tree, src)
		tree.Release()
		return syms, err
	}
	// The bounded parse read the whole file; the kept tree is parsed again
	// without the controls (see NO FLAG, NO CLOCK above).
	tree.Release()
	tree, _, err = p.parseOnceFrom(ctx, src, 0, nil, false)
	if cerr := ctx.Err(); cerr != nil {
		tree.Release()
		return nil, cerr
	}
	if err != nil {
		return nil, err
	}
	syms, err := p.editSymbols(tree, src)
	if err != nil {
		tree.Release()
		return nil, err
	}
	o.keep(&openTree{path: path, p: p, src: src, tree: tree})
	return syms, nil
}

// maxIncrementalInsert is the most bytes one edit may insert and still be
// reparsed incrementally. The incremental parse runs without the flag and the
// clock (see NO FLAG, NO CLOCK), and the file was proven tractable only as it
// was; inserted text was not part of that proof. A larger insertion is parsed
// in full, under the budget, like a file opened fresh.
const maxIncrementalInsert = 64 << 10

func openTooLarge(size, limit int) string {
	return fmt.Sprintf("parse: open file is %d bytes, over the %d-byte parse limit; no tree is kept", size, limit)
}

// parserFor is the tree-sitter parser for path. Files whose definitions are
// not read from one tree of their own grammar (single-file components,
// notebooks, text-only grammars) keep no tree.
func (o *OpenTrees) parserFor(path string) (*genericParser, error) {
	gp, ok := o.reg.ForFile(path).(*genericParser)
	if !ok || gp == nil {
		return nil, fmt.Errorf("parse: no syntax tree is kept for %s: its language is not read from a single tree", path)
	}
	if gp.initErr != nil {
		return nil, gp.initErr
	}
	if gp.entry.Name == "python" && notebook.Is(path) {
		return nil, fmt.Errorf("parse: no syntax tree is kept for notebook %s", path)
	}
	if readsWritten[gp.entry.Name] || lineRewriters[gp.entry.Name] != nil {
		// What is parsed is not the text an edit's offsets and a name's bytes
		// are of; see mask_written.go.
		return nil, fmt.Errorf("parse: no syntax tree is kept for %s: its text is adjusted before it is parsed", path)
	}
	return gp, nil
}

// keep stores t as the most recent tree and evicts past the cap. Called with
// o.mu held.
func (o *OpenTrees) keep(t *openTree) {
	o.byPath[t.path] = o.order.PushFront(t)
	for o.order.Len() > o.capacity {
		o.drop(o.order.Back())
	}
}

// drop forgets el and releases its tree. Called with o.mu held.
func (o *OpenTrees) drop(el *list.Element) {
	t := o.order.Remove(el).(*openTree)
	delete(o.byPath, t.path)
	t.tree.Release()
}

// prepareOpen applies the same-length rewrites parseFile makes before the
// first parse, so a kept text and a fresh parse read the same bytes. Being
// same-length, they leave every edit offset valid.
func prepareOpen(p *genericParser, src []byte) []byte {
	src = normalizeLoneCR(src)
	if norm := sourceNormalizers[p.entry.Name]; norm != nil {
		src = norm(src)
	}
	return src
}

// editApplies reports whether edit describes the change from old to next:
// the range lies inside both texts, the lengths add up, and the bytes outside
// the range are the same in both.
func editApplies(e ByteEdit, old, next []byte) bool {
	if e.Start < 0 || e.Start > e.OldEnd || e.OldEnd > len(old) || e.Start > e.NewEnd || e.NewEnd > len(next) {
		return false
	}
	if len(old)-e.OldEnd != len(next)-e.NewEnd {
		return false
	}
	return bytes.Equal(old[:e.Start], next[:e.Start]) && bytes.Equal(old[e.OldEnd:], next[e.NewEnd:])
}

// pointAt is the row and byte column of offset off in src.
func pointAt(src []byte, off int) ts.Point {
	head := src[:off]
	row := bytes.Count(head, []byte{'\n'})
	col := off - (bytes.LastIndexByte(head, '\n') + 1)
	return ts.Point{Row: uint32(row), Column: uint32(col)} //nolint:gosec // G115: off is inside a source under the parse size limit, far below 4 GiB
}

// reparse applies edit to old (whose text is oldSrc) and reparses src from
// it. The returned tree is new; old carries the edit afterwards and is the
// caller's to release. An error, or a parse that stopped short, means the
// caller parses in full.
func (p *genericParser) reparse(ctx context.Context, old *ts.Tree, oldSrc, src []byte, e ByteEdit) (tree *ts.Tree, syms []TaggedSymbol, err error) {
	defer func() {
		if r := recover(); r != nil {
			RecoveredPanics.Add(1)
			tree.Release()
			tree, syms, err = nil, nil, fmt.Errorf("incremental reparse panicked: %v", r)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	old.Edit(ts.InputEdit{
		StartByte:   uint32(e.Start),  //nolint:gosec // G115: editApplies and the source limit bound every offset, far below 4 GiB
		OldEndByte:  uint32(e.OldEnd), //nolint:gosec // G115: as above
		NewEndByte:  uint32(e.NewEnd), //nolint:gosec // G115: as above
		StartPoint:  pointAt(oldSrc, e.Start),
		OldEndPoint: pointAt(oldSrc, e.OldEnd),
		NewEndPoint: pointAt(src, e.NewEnd),
	})
	tree, stop, err := p.parseOnceFrom(ctx, src, 0, old, false)
	if err != nil {
		return nil, nil, err
	}
	if stop.early {
		tree.Release()
		return nil, nil, errors.New("incremental reparse stopped short")
	}
	syms, err = p.editSymbols(tree, src)
	if err != nil {
		tree.Release()
		return nil, nil, err
	}
	return tree, syms, nil
}

// editSymbols reads the definitions in tree, sorted and de-duplicated the way
// the backends report them.
func (p *genericParser) editSymbols(tree *ts.Tree, src []byte) ([]TaggedSymbol, error) {
	if deeper(tree.RootNode(), maxQueryDepth) {
		return nil, fmt.Errorf("parse: the syntax tree nests more than %d levels deep; no definitions are read", maxQueryDepth)
	}
	tags, _, err := p.tagTree(tree, src)
	if err != nil {
		return nil, err
	}
	if adjust := tagAdjusters[p.entry.Name]; adjust != nil {
		tags = adjust(src, tags)
	}
	unmarkHostedTags(tags)
	out := make([]TaggedSymbol, 0, len(tags))
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition.") {
			continue
		}
		out = append(out, TaggedSymbol{Name: tag.Name, Kind: kindFromTag(tag.Kind), RawKind: tag.Kind, Range: toRange(tag.Range)})
	}
	sortSymbols(out)
	return dedupeTagged(out), nil
}
