package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/internal/sourcemap"
)

// svelteShadow is one component's TypeScript mirror for this compiler pass:
// the file staged beside the component for scip-typescript to read, and
// what is needed to carry what scip-typescript says about it back to the
// component.
type svelteShadow struct {
	// Component is the .svelte file and Mirror the file staged beside it,
	// both repository-relative slash paths.
	Component, Mirror string
	// Map is svelte2tsx's source map from the mirror to the component; nil
	// for a mirror whose positions are the component's own (its <script>
	// blocks in place and everything else blanked, transformVueToTS).
	Map *sourcemap.Map
	// source and generated are the component's and the mirror's lines in
	// UTF-16 code units, the unit scip-typescript and the map count in.
	source, generated [][]uint16
	// unmappable is set when the component or the mirror holds a line break
	// other than "\n" and "\r\n" (see otherLineBreak): no occurrence in the
	// mirror then maps.
	unmappable bool
}

func newSvelteShadow(component string, src, generated []byte, m *sourcemap.Map) *svelteShadow {
	s := &svelteShadow{Component: component, Mirror: component + ".ts", Map: m}
	s.unmappable = otherLineBreak(src) || otherLineBreak(generated)
	if m != nil {
		s.source, s.generated = utf16Lines(src), utf16Lines(generated)
	}
	return s
}

// otherLineBreak reports whether b holds a lone "\r" (one not followed by
// "\n"), U+2028 or U+2029. TypeScript, and so scip-typescript, ends a line
// at each of them; a source map and GraphLume end lines at "\n" only. In
// such a text scip-typescript's line N is not the map's or the component's
// line N, and an occurrence would be moved onto whatever text that other
// line holds, so the whole mirror is left unmapped. "\r\n" is one break
// for all of them, and the "\r" a split on "\n" leaves at a line's end is
// never part of a name (identUnit), so it maps as "\n" does.
func otherLineBreak(b []byte) bool {
	if bytes.Contains(b, []byte("\u2028")) || bytes.Contains(b, []byte("\u2029")) {
		return true
	}
	for i, c := range b {
		if c == '\r' && (i+1 == len(b) || b[i+1] != '\n') {
			return true
		}
	}
	return false
}

func utf16Lines(b []byte) [][]uint16 {
	parts := bytes.Split(b, []byte("\n"))
	out := make([][]uint16, len(parts))
	for i, p := range parts {
		out[i] = utf16.Encode([]rune(string(p)))
	}
	return out
}

// mapName moves an occurrence's range from the mirror to the component. It
// moves only a name svelte2tsx copied from the component unchanged: the map
// must place the first and the last unit of the range, on one line and the
// same distance apart; the component must spell there, unit for unit, what
// the mirror spells; and a name must not be the middle of a longer one.
// Anything else, a name svelte2tsx made up or text it rewrote, has no place
// in the component, and the caller drops the occurrence rather than put it
// on the nearest line.
func (s *svelteShadow) mapName(r scippb.Range) (scippb.Range, bool) {
	if s.unmappable {
		return scippb.Range{}, false
	}
	if s.Map == nil {
		return r, true
	}
	if r.Start.Line != r.End.Line || r.End.Character <= r.Start.Character {
		return scippb.Range{}, false
	}
	n := r.End.Character - r.Start.Character
	first, ok := s.Map.Exact(r.Start.Line, r.Start.Character)
	if !ok || !first.HasSource || first.Source != 0 {
		return scippb.Range{}, false
	}
	last, ok := s.Map.Exact(r.Start.Line, r.End.Character-1)
	if !ok || !last.HasSource || last.Source != 0 || last.Line != first.Line || last.Col-first.Col != n-1 {
		return scippb.Range{}, false
	}
	if !s.sameText(r.Start.Line, r.Start.Character, first.Line, first.Col, n) || !s.wholeWord(first.Line, first.Col, n) {
		return scippb.Range{}, false
	}
	return scippb.Range{
		Start: scippb.Position{Line: first.Line, Character: first.Col},
		End:   scippb.Position{Line: first.Line, Character: first.Col + n},
	}, true
}

// sameText reports whether the mirror's n units at genLine:genCol are the
// component's at srcLine:srcCol.
func (s *svelteShadow) sameText(genLine, genCol, srcLine, srcCol, n int32) bool {
	if genLine < 0 || srcLine < 0 || genCol < 0 || srcCol < 0 || n <= 0 ||
		int(genLine) >= len(s.generated) || int(srcLine) >= len(s.source) {
		return false
	}
	g, o := s.generated[genLine], s.source[srcLine]
	gFrom, oFrom, size := int(genCol), int(srcCol), int(n)
	if gFrom+size > len(g) || oFrom+size > len(o) {
		return false
	}
	for i := range size {
		if g[gFrom+i] != o[oFrom+i] {
			return false
		}
	}
	return true
}

// wholeWord reports whether the component's n units at line:col are not the
// inside of a longer name. Called after sameText, so the bounds hold.
func (s *svelteShadow) wholeWord(line, col, n int32) bool {
	src := s.source[line]
	from, to := int(col), int(col)+int(n)
	if identUnit(src[from]) && from > 0 && identUnit(src[from-1]) {
		return false
	}
	if identUnit(src[to-1]) && to < len(src) && identUnit(src[to]) {
		return false
	}
	return true
}

// identUnit reports whether u can be part of a JavaScript name. Anything
// outside ASCII counts as one, which can only refuse more.
func identUnit(u uint16) bool {
	return u == '_' || u == '$' || u >= 0x80 ||
		(u >= '0' && u <= '9') || (u >= 'a' && u <= 'z') || (u >= 'A' && u <= 'Z')
}

// point maps the one unit at line:col: the map must place exactly that
// column, and the component must hold the same unit there.
func (s *svelteShadow) point(line, col int32) (scippb.Position, bool) {
	seg, ok := s.Map.Exact(line, col)
	if !ok || !seg.HasSource || seg.Source != 0 || !s.sameText(line, col, seg.Line, seg.Col, 1) {
		return scippb.Position{}, false
	}
	return scippb.Position{Line: seg.Line, Character: seg.Col}, true
}

// mapSpan moves an enclosing range, a definition's whole body: its first
// and its last unit must each map, as in point, and stay in order.
func (s *svelteShadow) mapSpan(r scippb.Range) (scippb.Range, bool) {
	if s.unmappable {
		return scippb.Range{}, false
	}
	if s.Map == nil {
		return r, true
	}
	if r.End.Character == 0 {
		return scippb.Range{}, false
	}
	start, ok := s.point(r.Start.Line, r.Start.Character)
	if !ok {
		return scippb.Range{}, false
	}
	last, ok := s.point(r.End.Line, r.End.Character-1)
	if !ok || last.Less(start) {
		return scippb.Range{}, false
	}
	return scippb.Range{Start: start, End: scippb.Position{Line: last.Line, Character: last.Character + 1}}, true
}

// spanHolds reports whether span contains name.
func spanHolds(span, name scippb.Range) bool {
	return span.Start.Compare(name.Start) <= 0 && name.End.Compare(span.End) <= 0
}

// remapStats count a mirror's occurrences kept and left out.
type remapStats struct {
	Kept, Dropped int
}

// rewrite turns the mirror's document into the component's: renamed, its
// text dropped (it is the mirror's), each occurrence moved or left out, and
// every symbol naming a mirror renamed.
func (s *svelteShadow) rewrite(d *scippb.Document, component string, r *shadowRenamer, st *remapStats) {
	d.RelativePath = component
	d.Text = ""
	kept := d.Occurrences[:0]
	for _, occ := range d.Occurrences {
		rng, ok := occ.SourceRange()
		if ok {
			rng, ok = s.mapName(rng)
		}
		if !ok {
			st.Dropped++
			continue
		}
		occ.SetSourceRange(rng)
		if enc, has := occ.EnclosingSourceRange(); has {
			if span, ok := s.mapSpan(enc); ok && spanHolds(span, rng) {
				occ.SetEnclosingSourceRange(span)
			} else {
				dropEnclosingRange(occ)
			}
		}
		occ.Symbol = r.symbol(occ.GetSymbol())
		occ.Diagnostics = nil
		kept = append(kept, occ)
		st.Kept++
	}
	d.Occurrences = kept
	r.infos(d.GetSymbols(), "")
}

// dropEnclosingRange removes an occurrence's enclosing range in both of its
// encodings. The deprecated one, which an older indexer may still write, is
// cleared by its field name in the schema: the bindings offer no setter
// that removes it without setting the typed one.
func dropEnclosingRange(occ *scippb.Occurrence) {
	occ.TypedEnclosingRange = nil
	m := occ.ProtoReflect()
	m.Clear(m.Descriptor().Fields().ByName("enclosing_range"))
}

// shadowRenamer rewrites a SCIP symbol whose descriptors name a mirror file
// so that they name its component: src/`Counter.svelte.ts`/increment().
// becomes src/`Counter.svelte`/increment(). scip-typescript writes the file
// into every global symbol it defines, and the graph keeps symbols verbatim.
type shadowRenamer struct {
	mirrors map[string]*svelteShadow // by path relative to the project
	cache   map[string]string
	texts   map[string]*strings.Replacer // by the file name it leaves alone
}

func (r *shadowRenamer) symbol(sym string) string {
	if !strings.Contains(sym, ".svelte.ts") || scippb.IsLocalSymbol(sym) {
		return sym
	}
	if v, ok := r.cache[sym]; ok {
		return v
	}
	out := sym
	if parsed, err := scippb.ParseSymbol(sym); err == nil {
		var dir []string
		for _, d := range parsed.GetDescriptors() {
			if d.GetSuffix() != scippb.Descriptor_Namespace {
				break
			}
			dir = append(dir, d.GetName())
			if _, ok := r.mirrors[strings.Join(dir, "/")]; ok {
				d.Name = strings.TrimSuffix(d.GetName(), ".ts")
				out = scippb.VerboseSymbolFormatter.FormatSymbol(parsed)
				break
			}
		}
	}
	r.cache[sym] = out
	return out
}

// infos renames the mirrors that symbol informations name: in their
// symbols, and in their documentation and signature, which the graph keeps
// as a symbol's doc and signature. own is the file name of the document
// they belong to, "" for a mirror's or an external symbol.
func (r *shadowRenamer) infos(infos []*scippb.SymbolInformation, own string) {
	for _, si := range infos {
		si.Symbol = r.symbol(si.GetSymbol())
		si.EnclosingSymbol = r.symbol(si.GetEnclosingSymbol())
		for _, rel := range si.GetRelationships() {
			rel.Symbol = r.symbol(rel.GetSymbol())
		}
		for i, doc := range si.GetDocumentation() {
			si.Documentation[i] = r.text(doc, own)
		}
		if sig := si.GetSignatureDocumentation(); sig != nil {
			sig.Text = r.text(sig.GetText(), own)
			for _, occ := range sig.GetOccurrences() {
				occ.Symbol = r.symbol(occ.GetSymbol())
			}
		}
	}
}

// text renames each mirror a documentation text names to its component:
// its path, relative to the project or to the repository, and its file
// name, which scip-typescript writes into every file's module symbol
// (```ts module "Counter.svelte.ts"```). own is the file name of the user's
// file the text documents, which a mirror elsewhere may share; that name is
// the user's and stays. Longer names are tried first, so a path is renamed
// whole rather than by its file name.
func (r *shadowRenamer) text(s, own string) string {
	if !strings.Contains(s, ".svelte.ts") {
		return s
	}
	if rep, ok := r.texts[own]; ok {
		return rep.Replace(s)
	}
	names := map[string]string{}
	for rel, sh := range r.mirrors {
		names[rel] = strings.TrimSuffix(rel, ".ts")
		names[sh.Mirror] = sh.Component
		if base := path.Base(rel); base != own {
			names[base] = strings.TrimSuffix(base, ".ts")
		}
	}
	olds := make([]string, 0, len(names))
	for old := range names {
		olds = append(olds, old)
	}
	sort.Slice(olds, func(i, j int) bool {
		if len(olds[i]) != len(olds[j]) {
			return len(olds[i]) > len(olds[j])
		}
		return olds[i] < olds[j]
	})
	pairs := make([]string, 0, 2*len(olds))
	for _, old := range olds {
		pairs = append(pairs, old, names[old])
	}
	rep := strings.NewReplacer(pairs...)
	if r.texts == nil {
		r.texts = map[string]*strings.Replacer{}
	}
	r.texts[own] = rep
	return rep.Replace(s)
}

// svelteShadows are the mirrors staged for one compiler pass, by Mirror.
type svelteShadows struct {
	byMirror map[string]*svelteShadow
}

// under returns the mirrors inside project directory dir, keyed by their
// path relative to dir: the path scip-typescript gives a document it read
// in a project run from dir.
func (ss *svelteShadows) under(dir string) map[string]*svelteShadow {
	out := map[string]*svelteShadow{}
	if ss == nil {
		return out
	}
	prefix := ""
	if dir != "" && dir != "." {
		prefix = dir + "/"
	}
	for m, s := range ss.byMirror {
		if strings.HasPrefix(m, prefix) {
			out[strings.TrimPrefix(m, prefix)] = s
		}
	}
	return out
}

// rewriteSvelteIndex rewrites, in place, the index scip-typescript wrote for
// the project in dir, so that it speaks of components and never of the
// mirrors staged for them: each mirror's document becomes its component's,
// each occurrence moved to the component line and column the map gives or
// left out when it gives none, and every symbol naming a mirror renamed,
// in every document. It runs before the index is cached, so a reused or
// pulled index carries no mirror either.
func rewriteSvelteIndex(ctx context.Context, indexPath, dir string, ss *svelteShadows) (remapStats, error) {
	var st remapStats
	mirrors := ss.under(dir)
	if len(mirrors) == 0 {
		return st, nil
	}
	in, err := os.Open(filepath.Clean(indexPath))
	if err != nil {
		return st, err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(indexPath), filepath.Base(indexPath)+".svelte-*")
	if err != nil {
		return st, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	r := &shadowRenamer{mirrors: mirrors, cache: map[string]string{}}
	werr := scip.Rewrite(ctx, in, tmp, scip.Options{}, scip.Editor{
		Document: func(d *scippb.Document) bool {
			rel := path.Clean(filepath.ToSlash(d.GetRelativePath()))
			if s, ok := mirrors[rel]; ok {
				s.rewrite(d, strings.TrimSuffix(rel, ".ts"), r, &st)
				return true
			}
			for _, occ := range d.GetOccurrences() {
				occ.Symbol = r.symbol(occ.GetSymbol())
			}
			r.infos(d.GetSymbols(), path.Base(rel))
			return true
		},
		External: func(si *scippb.SymbolInformation) { r.infos([]*scippb.SymbolInformation{si}, "") },
	})
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return st, fmt.Errorf("map the Svelte mirrors back to their components: %w", werr)
	}
	// Closed before the rename: Windows refuses to replace an open file.
	_ = in.Close()
	if err := os.Rename(tmp.Name(), indexPath); err != nil {
		return st, err
	}
	return st, nil
}
