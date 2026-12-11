package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// EmbeddableKinds are the symbol kinds semantic search embeds; see
// registry.EmbeddableKinds, which the incremental path's vector writes use
// too.
var EmbeddableKinds = registry.EmbeddableKinds

// Bounds on the embedded text. The model reads only its first few hundred
// characters anyway; cutting here keeps a 10,000-character doc line from
// costing anything.
const (
	embedDocRunes       = 300
	embedSignatureRunes = 200
	embedContainerParts = 6
)

// EmbedOptions configures EmbedRun.
type EmbedOptions struct {
	// Model embeds the text. Required.
	Model semantic.Embedder
	// ModelSHA256 identifies the exact asset. A change of it, of the model
	// id or of the dimension invalidates every stored vector.
	ModelSHA256 string
	// MaxSymbols caps how many symbols are embedded; 0 is
	// config.DefaultSemanticMaxSymbols.
	MaxSymbols int
}

// EmbedStats reports one pass.
type EmbedStats struct {
	// Eligible symbols of the run, before the cap.
	Eligible int
	// Kept are the eligible symbols within the cap, which hold a vector
	// after the pass.
	Kept int
	// Embedded is how many of Kept were embedded by this pass (new, or
	// their text changed); Unchanged kept the vector they had.
	Embedded  int
	Unchanged int
	// Read is how many symbols' text the pass read from the index: every
	// eligible symbol on a full pass, only those without a vector on the
	// fast one.
	Read int
	// Reused is how many of Kept were new symbols (a rebuild's) that took
	// the vector of a published symbol with the same path, qualified name
	// and text instead of being embedded again.
	Reused int
	// Removed vectors belonged to symbols now beyond the cap.
	Removed int
	// Capped is Eligible - Kept; Cap is the limit applied.
	Capped int
	Cap    int
	// Invalidated is how many vectors a model change deleted first.
	Invalidated int64
}

// EmbedRun brings the vectors of runID up to date with its symbols, in one
// transaction: a reader sees the previous vectors or the new ones, never a
// half-written pass. The caller holds the index lock, as for every write.
//
// It is incremental: a symbol whose embedded text hashes the same as its
// stored vector's is left alone. Symbols are replaced, not updated, when a
// file changes (see registry.ReplaceFile), so a changed file's symbols have
// no vector and are embedded; a symbol that is deleted takes its vector with
// it through the foreign key. A rebuild's symbols are all new, so one with
// the path, qualified name and text of a published symbol copies that
// symbol's vector rather than being embedded again (Reused).
//
// When the vectors already describe runID, its cap and the text recipe, and
// the cap leaves every eligible symbol in, the pass reads only the symbols
// without a vector (Read): a refresh that changed one file does not read and
// hash the text of every symbol of the run.
//
// Above MaxSymbols, exported symbols come first, then top-level ones (every
// kind but method), then by path, line and name, so which symbols are left
// out does not depend on row ids. The cap and how many it left out are
// recorded in semantic_meta for `semantic status`.
func EmbedRun(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions) (EmbedStats, error) {
	if o.Model == nil {
		return EmbedStats{}, errors.New("pipeline: EmbedRun needs a model")
	}

	// The vectors are computed before the write lock is taken, and only
	// written under it. A first enable or a model change embeds up to the
	// cap (300,000 symbols by default), and doing that inside the write
	// transaction held SQLite's write lock for all of it.
	//
	// The plan is the same pass run against a read-only snapshot without
	// writing (dry): it embeds exactly the symbols the real pass would, and
	// keeps each vector under the symbol's id and text hash. The real pass
	// then runs unchanged under the write lock, deciding everything from what
	// the database holds THEN, and takes a planned vector only for the same
	// symbol with the same text hash: an embedding is a pure function of the
	// text and the model, so the vector is the one it would have computed.
	// Whatever changed between the two (nothing, while the caller holds the
	// index lock) is simply embedded under the lock as before. The answer,
	// the statistics and the single transaction a reader sees are those of
	// the pass alone.
	planned := map[int64]plannedVector{}
	budget := plannedVectorBudget
	read, err := reg.ReadEmbeddings(ctx)
	if err != nil {
		return EmbedStats{}, err
	}
	_, err = embedPass(ctx, read, runID, o, true, func(s registry.EmbeddingSource, text string, sum [sha256.Size]byte) registry.StoredEmbedding {
		if budget <= 0 {
			// Past the budget the rest is embedded under the lock.
			return registry.StoredEmbedding{}
		}
		e := embedOne(o.Model, s.SymbolID, text, sum)
		planned[s.SymbolID] = plannedVector{sum: sum, e: e}
		budget -= len(e.Q) + len(e.Bits) + len(e.TextHash) + plannedVectorOverhead
		return e
	})
	read.Rollback()
	if err != nil {
		return EmbedStats{}, err
	}

	tx, err := reg.BeginEmbeddings(ctx)
	if err != nil {
		return EmbedStats{}, err
	}
	defer tx.Rollback()
	st, err := embedPass(ctx, tx, runID, o, false, func(s registry.EmbeddingSource, text string, sum [sha256.Size]byte) registry.StoredEmbedding {
		if p, ok := planned[s.SymbolID]; ok && p.sum == sum {
			return p.e
		}
		return embedOne(o.Model, s.SymbolID, text, sum)
	})
	if err == nil && (st.Embedded > 0 || st.Reused > 0 || st.Removed > 0 || st.Invalidated > 0) {
		// The vectors moved: a new mutation sequence, so the semantic matrix
		// (and every view keyed on it) builds its next generation from the
		// files the change log recorded for these writes.
		reg.MarkMutated(ctx, runID)
	}
	return st, err
}

// plannedVector is a vector computed before the write lock, with the hash of
// the text it was computed from.
type plannedVector struct {
	sum [sha256.Size]byte
	e   registry.StoredEmbedding
}

// plannedVectorBudget bounds the bytes of vectors EmbedRun computes ahead of
// its write: about 400,000 vectors of 256 dimensions, so the default cap is
// planned whole, while a larger model or cap embeds what is past it under
// the lock rather than holding an unbounded plan in memory.
// plannedVectorOverhead is the map entry and slice headers per vector.
const (
	plannedVectorBudget   = 160 << 20
	plannedVectorOverhead = 120
)

// embedPass is one embedding pass over tx. With dry, tx is a read-only view:
// nothing is written (no model invalidation, no vector, no meta), and the
// pass stops once it knows which symbols it would embed, calling embed for
// each exactly as the written pass would. embed returns the symbol's vector.
func embedPass(ctx context.Context, tx *registry.EmbeddingTx, runID int64, o EmbedOptions, dry bool,
	embed func(s registry.EmbeddingSource, text string, sum [sha256.Size]byte) registry.StoredEmbedding) (EmbedStats, error) {
	var st EmbedStats
	st.Cap = o.MaxSymbols
	if st.Cap <= 0 {
		st.Cap = config.DefaultSemanticMaxSymbols
	}

	meta, err := tx.Meta(ctx)
	if err != nil {
		return st, err
	}
	dim := strconv.Itoa(o.Model.Dim())
	// invalid is a model change: every stored vector goes. A dry pass
	// deletes nothing and reads as if it had (no hashes, no prior vectors).
	invalid := false
	if meta["model_id"] != o.Model.ModelID() || meta["model_sha256"] != o.ModelSHA256 || meta["dim"] != dim {
		invalid = true
		if !dry {
			if st.Invalidated, err = tx.ClearAll(ctx); err != nil {
				return st, err
			}
		}
	}
	// asCleared: a dry pass after a model change reads as if the vectors
	// were already deleted, which is what the written pass will find.
	asCleared := dry && invalid

	kinds := embeddableKindNames()
	runStr := strconv.FormatInt(runID, 10)
	recipe := textRecipe()

	// The fast pass. Every vector the run holds matches its symbol's
	// current text (a write that changes the text drops the vector, see
	// registry.ReplaceFile and the endpoint writers), so when the vectors
	// already describe this run, cap and text recipe, and the cap leaves
	// every eligible symbol in, the only work is the symbols with no vector:
	// after a one-file update, that file's. Anything else is the full pass,
	// which reads and hashes every eligible symbol.
	//
	// The written pass decides by how many vectors the model change deleted,
	// as it always has; a dry pass, which deletes none, takes the full pass
	// on any model change, which plans the same symbols (with no vector left
	// there is nothing the fast pass would skip).
	var kept []registry.EmbeddingSource
	full := true
	if st.Invalidated == 0 && !asCleared && meta["run_id"] == runStr && meta["max_symbols"] == strconv.Itoa(st.Cap) &&
		meta["text_recipe"] == recipe {
		eligible, missing, err := tx.Missing(ctx, runID, kinds)
		if err != nil {
			return st, err
		}
		if eligible <= st.Cap {
			full = false
			kept = missing
			st.Eligible, st.Kept = eligible, eligible
			st.Unchanged = eligible - len(missing)
			st.Read = len(missing)
		}
	}
	if full {
		sources, err := tx.Sources(ctx, runID, kinds)
		if err != nil {
			return st, err
		}
		st.Eligible, st.Read = len(sources), len(sources)
		sort.SliceStable(sources, func(i, j int) bool { return embedsBefore(sources[i], sources[j]) })
		kept = sources
		if len(kept) > st.Cap {
			kept = kept[:st.Cap]
		}
		st.Kept = len(kept)
		st.Capped = st.Eligible - st.Kept
		// Written in id order, so the pass does the same work in the same
		// order whatever the cap ordering was.
		sort.Slice(kept, func(i, j int) bool { return kept[i].SymbolID < kept[j].SymbolID })
	}

	hashes := map[int64][]byte{}
	if full && !asCleared {
		if hashes, err = tx.Hashes(ctx, runID); err != nil {
			return st, err
		}
	}
	// Other runs' vectors, read the first time a symbol needs one: a
	// rebuild's run copies the published run's, and a pass over the run
	// the vectors already describe never reads them.
	var prior map[reuseKey]registry.StoredEmbedding
	priorFor := func(s registry.EmbeddingSource, sum [sha256.Size]byte) (registry.StoredEmbedding, bool, error) {
		if prior == nil {
			prior = map[reuseKey]registry.StoredEmbedding{}
			if meta["run_id"] != runStr && !asCleared {
				refs, err := tx.PriorVectors(ctx, runID)
				if err != nil {
					return registry.StoredEmbedding{}, false, err
				}
				for _, p := range refs {
					if k, ok := keyOf(p.Path, p.FQN, p.TextHash); ok {
						prior[k] = p.StoredEmbedding
					}
				}
			}
		}
		e, ok := prior[reuseKey{s.Path, s.FQN, sum}]
		return e, ok, nil
	}
	keep := make(map[int64]struct{}, len(kept))
	for i, s := range kept {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return st, err
			}
		}
		keep[s.SymbolID] = struct{}{}
		text := EmbeddingText(s)
		sum := sha256.Sum256([]byte(text))
		if old, ok := hashes[s.SymbolID]; ok && bytes.Equal(old, sum[:]) {
			st.Unchanged++
			continue
		}
		had, ok, err := priorFor(s, sum)
		if err != nil {
			return st, err
		}
		if ok {
			if !dry {
				had.SymbolID = s.SymbolID
				if err := tx.Put(ctx, had); err != nil {
					return st, err
				}
			}
			st.Reused++
			continue
		}
		e := embed(s, text, sum)
		if !dry {
			if err := tx.Put(ctx, e); err != nil {
				return st, err
			}
		}
		st.Embedded++
	}
	if dry {
		return st, nil
	}

	// Vectors of symbols the cap now leaves out. The fast pass read no
	// hashes: it runs only when the cap leaves every symbol in.
	stale := make([]int64, 0)
	for id := range hashes {
		if _, ok := keep[id]; !ok {
			stale = append(stale, id)
		}
	}
	sort.Slice(stale, func(i, j int) bool { return stale[i] < stale[j] })
	for _, id := range stale {
		if err := tx.Delete(ctx, id); err != nil {
			return st, err
		}
	}
	st.Removed = len(stale)
	if err := ctx.Err(); err != nil {
		return st, err
	}

	gen, _ := strconv.ParseInt(meta["generation"], 10, 64)
	if st.Embedded > 0 || st.Reused > 0 || st.Removed > 0 || st.Invalidated > 0 || meta["run_id"] != runStr {
		gen++
	}
	if err := tx.SetMeta(ctx, map[string]string{
		"model_id":     o.Model.ModelID(),
		"model_sha256": o.ModelSHA256,
		"dim":          dim,
		"run_id":       runStr,
		"generation":   strconv.FormatInt(gen, 10),
		"eligible":     strconv.Itoa(st.Eligible),
		"embedded":     strconv.Itoa(st.Kept),
		"capped":       strconv.Itoa(st.Capped),
		"max_symbols":  strconv.Itoa(st.Cap),
		"text_recipe":  recipe,
	}); err != nil {
		return st, err
	}
	if err := tx.Commit(); err != nil {
		return st, err
	}
	return st, nil
}

// embedTextVersion names the recipe EmbeddingText follows. Change it with
// any change to what EmbeddingText produces, or to the kinds embedded:
// vectors recorded under another recipe are then all read and re-hashed,
// rather than trusted by the fast pass.
const embedTextVersion = "2"

// textRecipe is what semantic_meta's text_recipe records: the recipe
// version and the embedded kinds.
func textRecipe() string {
	kinds := embeddableKindNames()
	sort.Strings(kinds)
	return embedTextVersion + ":" + strings.Join(kinds, ",")
}

func embeddableKindNames() []string {
	kinds := make([]string, len(EmbeddableKinds))
	for i, k := range EmbeddableKinds {
		kinds[i] = string(k)
	}
	return kinds
}

// reuseKey identifies a vector that a symbol with a new id may take: the
// symbol's file path, qualified name and the hash of its embedded text.
type reuseKey struct {
	path, fqn string
	hash      [sha256.Size]byte
}

// keyOf is the reuseKey of a stored vector, or false for a hash that is not
// a SHA-256 (the schema allows no other).
func keyOf(path, fqn string, textHash []byte) (reuseKey, bool) {
	k := reuseKey{path: path, fqn: fqn}
	if len(textHash) != len(k.hash) {
		return k, false
	}
	copy(k.hash[:], textHash)
	return k, true
}

// embedOne is one symbol's stored vector.
func embedOne(m semantic.Embedder, id int64, text string, sum [sha256.Size]byte) registry.StoredEmbedding {
	v := m.Embed(text)
	q := make([]byte, len(v.Q))
	for j, x := range v.Q {
		q[j] = byte(x) // #nosec G115 -- stored as its two's-complement byte
	}
	return registry.StoredEmbedding{SymbolID: id, TextHash: sum[:], Scale: float64(v.Scale), Q: q, Bits: v.Bits}
}

// VectorWriter returns the writer that embeds an incremental pass's replaced
// symbols in the transaction that writes them (registry.WithVectors). It
// makes the same vector, from the same text, as EmbedRun, so the pass that
// follows finds them unchanged; a symbol whose qualified name and text are
// those of one the file held before takes that vector instead of being
// embedded again. The cap is EmbedRun's to apply: a file replaced near the
// cap is embedded, and the next EmbedRun trims to it.
func VectorWriter(o EmbedOptions) registry.VectorWriter {
	if o.Model == nil {
		return nil
	}
	return vectorWriter{o}
}

type vectorWriter struct{ o EmbedOptions }

func (w vectorWriter) Identity() (string, string, string) {
	return w.o.Model.ModelID(), w.o.ModelSHA256, strconv.Itoa(w.o.Model.Dim())
}

func (w vectorWriter) Vectors(sources []registry.EmbeddingSource, prior []registry.PriorVector) []registry.StoredEmbedding {
	had := make(map[reuseKey]registry.StoredEmbedding, len(prior))
	for _, p := range prior {
		if k, ok := keyOf("", p.FQN, p.TextHash); ok {
			had[k] = p.StoredEmbedding
		}
	}
	out := make([]registry.StoredEmbedding, 0, len(sources))
	for _, s := range sources {
		text := EmbeddingText(s)
		sum := sha256.Sum256([]byte(text))
		if p, ok := had[reuseKey{fqn: s.FQN, hash: sum}]; ok {
			out = append(out, registry.StoredEmbedding{SymbolID: s.SymbolID, TextHash: sum[:], Scale: p.Scale, Q: p.Q, Bits: p.Bits})
			continue
		}
		out = append(out, embedOne(w.o.Model, s.SymbolID, text, sum))
	}
	return out
}

// VectorsCurrent reports whether runID's stored vectors are complete and
// current for the model o names: semantic_meta names that model, asset and
// dimension and this run, and the run holds exactly one vector for each
// eligible symbol within the cap. A pass that skipped embedding (the model
// unreadable, a crash or a cancel between a write and its embedding, a
// writer without the model) leaves it false, so the next pass repairs it
// even when no file changed.
func VectorsCurrent(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions) (bool, error) {
	if o.Model == nil {
		return false, errors.New("pipeline: VectorsCurrent needs a model")
	}
	meta, err := reg.SemanticMeta(ctx)
	if err != nil {
		return false, err
	}
	if meta["model_id"] != o.Model.ModelID() || meta["model_sha256"] != o.ModelSHA256 ||
		meta["dim"] != strconv.Itoa(o.Model.Dim()) || meta["run_id"] != strconv.FormatInt(runID, 10) {
		return false, nil
	}
	limit := o.MaxSymbols
	if limit <= 0 {
		limit = config.DefaultSemanticMaxSymbols
	}
	if meta["max_symbols"] != strconv.Itoa(limit) || meta["text_recipe"] != textRecipe() {
		return false, nil
	}
	eligible, err := reg.CountEmbeddable(ctx, runID, embeddableKindNames())
	if err != nil {
		return false, err
	}
	have, _, err := reg.EmbeddingStats(ctx, runID)
	if err != nil {
		return false, err
	}
	return have == min(eligible, int64(limit)), nil
}

// embedsBefore is the cap's priority order.
func embedsBefore(a, b registry.EmbeddingSource) bool {
	if a.Exported != b.Exported {
		return a.Exported
	}
	if at, bt := a.Kind != string(model.KindMethod), b.Kind != string(model.KindMethod); at != bt {
		return at
	}
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	if a.FQN != b.FQN {
		return a.FQN < b.FQN
	}
	return a.SymbolID < b.SymbolID
}

// EmbeddingText is what is embedded for a symbol: its name split into
// words, its container split the same way (the enclosing type, or the
// file's stem for a top-level symbol), the first line of its signature and
// the first non-empty line of its documentation. An endpoint adds its route
// (method and path as written); a caller adds the names of up to three
// symbols it calls (exact or high), first by name.
func EmbeddingText(s registry.EmbeddingSource) string {
	var parts []string
	add := func(t string) {
		if t = strings.TrimSpace(t); t != "" {
			parts = append(parts, t)
		}
	}
	name := strings.ToValidUTF8(s.Name, "")
	if words := search.SplitIdentifier(name); len(words) > 0 {
		add(strings.Join(words, " "))
	} else {
		add(name)
	}
	add(strings.Join(container(s, name), " "))
	if s.Kind == string(model.KindEndpoint) {
		add("route " + name)
	}
	add(clipRunes(firstTextLine(s.Signature), embedSignatureRunes))
	add(clipRunes(firstTextLine(s.Doc), embedDocRunes))
	if callees := calleeWords(s.Callees); callees != "" {
		add("calls " + callees)
	}
	return strings.ToValidUTF8(strings.Join(parts, " "), "")
}

// calleeWords is the words of up to registry.EmbeddingCallees callee names:
// the first by name, so the text does not depend on the order they came in.
func calleeWords(names []string) string {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	if len(sorted) > registry.EmbeddingCallees {
		sorted = sorted[:registry.EmbeddingCallees]
	}
	var words []string
	for _, n := range sorted {
		n = strings.ToValidUTF8(n, "")
		if w := search.SplitIdentifier(n); len(w) > 0 {
			words = append(words, strings.Join(w, " "))
		} else if n != "" {
			words = append(words, n)
		}
	}
	return strings.Join(words, " ")
}

// container returns the words of what encloses the symbol: the qualified
// name's segment before the name (after the file part `path:`), or else the
// file's stem.
func container(s registry.EmbeddingSource, name string) []string {
	rest := strings.ToValidUTF8(s.FQN, "")
	if i := strings.LastIndex(rest, ":"); i >= 0 {
		rest = rest[i+1:]
	}
	rest = strings.TrimSuffix(rest, name)
	words := search.SplitIdentifier(rest)
	if len(words) == 0 {
		stem := path.Base(strings.ToValidUTF8(s.Path, ""))
		stem = strings.TrimSuffix(stem, path.Ext(stem))
		words = search.SplitIdentifier(stem)
	}
	if len(words) > embedContainerParts {
		words = words[len(words)-embedContainerParts:]
	}
	return words
}

// firstTextLine is the first line of s that is not blank.
func firstTextLine(s string) string {
	for _, l := range strings.Split(strings.ToValidUTF8(s, ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for k := range s {
		if i == n {
			return s[:k]
		}
		i++
	}
	return s
}
