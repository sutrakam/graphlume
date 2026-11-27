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
// Above MaxSymbols, exported symbols come first, then top-level ones (every
// kind but method), then by path, line and name, so which symbols are left
// out does not depend on row ids. The cap and how many it left out are
// recorded in semantic_meta for `semantic status`.
func EmbedRun(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions) (EmbedStats, error) {
	var st EmbedStats
	if o.Model == nil {
		return st, errors.New("pipeline: EmbedRun needs a model")
	}
	st.Cap = o.MaxSymbols
	if st.Cap <= 0 {
		st.Cap = config.DefaultSemanticMaxSymbols
	}

	tx, err := reg.BeginEmbeddings(ctx)
	if err != nil {
		return st, err
	}
	defer tx.Rollback()

	meta, err := tx.Meta(ctx)
	if err != nil {
		return st, err
	}
	dim := strconv.Itoa(o.Model.Dim())
	if meta["model_id"] != o.Model.ModelID() || meta["model_sha256"] != o.ModelSHA256 || meta["dim"] != dim {
		if st.Invalidated, err = tx.ClearAll(ctx); err != nil {
			return st, err
		}
	}

	kinds := make([]string, len(EmbeddableKinds))
	for i, k := range EmbeddableKinds {
		kinds[i] = string(k)
	}
	sources, err := tx.Sources(ctx, runID, kinds)
	if err != nil {
		return st, err
	}
	st.Eligible = len(sources)
	sort.SliceStable(sources, func(i, j int) bool { return embedsBefore(sources[i], sources[j]) })
	kept := sources
	if len(kept) > st.Cap {
		kept = kept[:st.Cap]
	}
	st.Kept = len(kept)
	st.Capped = st.Eligible - st.Kept
	// Written in id order, so the pass does the same work in the same order
	// whatever the cap ordering was.
	sort.Slice(kept, func(i, j int) bool { return kept[i].SymbolID < kept[j].SymbolID })

	hashes, err := tx.Hashes(ctx, runID)
	if err != nil {
		return st, err
	}
	// Other runs' vectors, read the first time a symbol needs one: a
	// rebuild's run copies the published run's, and a pass over the run
	// the vectors already describe never reads them.
	var prior map[string]int64
	priorFor := func(s registry.EmbeddingSource, sum []byte) (int64, error) {
		if prior == nil {
			prior = map[string]int64{}
			if meta["run_id"] != strconv.FormatInt(runID, 10) {
				refs, err := tx.PriorVectors(ctx, runID)
				if err != nil {
					return 0, err
				}
				for _, p := range refs {
					prior[reuseKey(p.Path, p.FQN, p.TextHash)] = p.SymbolID
				}
			}
		}
		return prior[reuseKey(s.Path, s.FQN, sum)], nil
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
		from, err := priorFor(s, sum[:])
		if err != nil {
			return st, err
		}
		if from != 0 {
			if err := tx.Copy(ctx, s.SymbolID, from); err != nil {
				return st, err
			}
			st.Reused++
			continue
		}
		if err := tx.Put(ctx, embedOne(o.Model, s.SymbolID, text, sum)); err != nil {
			return st, err
		}
		st.Embedded++
	}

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
	runStr := strconv.FormatInt(runID, 10)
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
	}); err != nil {
		return st, err
	}
	if err := tx.Commit(); err != nil {
		return st, err
	}
	return st, nil
}

// reuseKey identifies a vector that a symbol with a new id may take: the
// symbol's file path, qualified name and the hash of its embedded text.
func reuseKey(path, fqn string, textHash []byte) string {
	return path + "\x00" + fqn + "\x00" + string(textHash)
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
	had := make(map[string]registry.StoredEmbedding, len(prior))
	for _, p := range prior {
		had[reuseKey("", p.FQN, p.TextHash)] = p.StoredEmbedding
	}
	out := make([]registry.StoredEmbedding, 0, len(sources))
	for _, s := range sources {
		text := EmbeddingText(s)
		sum := sha256.Sum256([]byte(text))
		if p, ok := had[reuseKey("", s.FQN, sum[:])]; ok {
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
	if meta["max_symbols"] != strconv.Itoa(limit) {
		return false, nil
	}
	kinds := make([]string, len(EmbeddableKinds))
	for i, k := range EmbeddableKinds {
		kinds[i] = string(k)
	}
	eligible, err := reg.CountEmbeddable(ctx, runID, kinds)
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
// the first non-empty line of its documentation.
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
	add(clipRunes(firstTextLine(s.Signature), embedSignatureRunes))
	add(clipRunes(firstTextLine(s.Doc), embedDocRunes))
	return strings.ToValidUTF8(strings.Join(parts, " "), "")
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
