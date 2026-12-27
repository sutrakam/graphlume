package context

import (
	"sort"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Text ranks.
//
// A name match is worth up to 3.0 in score and text at most 0.9, which is
// right for a task that names code and wrong for one that describes it: a
// sentence of ordinary words matches hundreds of names ("build", "keep",
// "read"), and those names, and what the graph reaches from them, filled the
// pack ahead of the file whose text the sentence is about. Measured on 60 of
// this repository's own commits, with the commit's subject as the task, the
// share of changed files in the pack rose from 67% to 79% with these ranks, and
// in its first five code files from 41% to 57%. On 60 more commits kept out of
// the tuning: 57% to 65%, and 39% to 51%.
//
// bm25 values cannot be weighed against a name score: they are not comparable
// across queries. A PLACE is, so each text ranking contributes by place, as
// reciprocal rank fusion does.

// fuseTextRanks gives one unit of each file what the file's place among files,
// and its best definition's among definitions, adds to the pack's order.
//
// One unit per file: the place is the file's, and given to all of its units a
// long file would fill the page. It is the file's strongest, whose own evidence
// the place adds to. Tests are left out of both rankings:
// a test's name and body restate the task in its own words, so tests would
// hold the first places, and the code they cover brings them in (fromTests).
//
// It admits nothing by itself, though it can lift an admitted unit over the
// cut-off. A file is ranked only when it, or one definition in it,
// says MinLexicalTerms of the task's words, which is what admit asks as well.
func (b *builder) fuseTextRanks(hits map[int64]*lexicalHit, ev map[int64]unitEvidence) {
	w, th := b.tuning.Weights, b.tuning.Thresholds
	if th.TextRankDepth <= 0 || (w.FileTextRank <= 0 && w.DefinitionTextRank <= 0) {
		return
	}

	var strongest float64
	for _, h := range hits {
		strongest = min(strongest, h.best)
	}
	files := map[int64]float64{}
	for id, h := range hits {
		if len(h.terms) < th.MinLexicalTerms || isTestFilePath(b.cat.files[id].Path) {
			continue
		}
		strength := 1.0
		if strongest < 0 {
			strength = h.best / strongest
		}
		files[id] = h.weight * (0.5 + 0.5*strength) // as fromLexical scores a file
	}

	defs := map[int64]float64{}
	for _, e := range ev {
		f := e.hit.fileID
		if len(e.hit.terms) < th.MinLexicalTerms || isTestFilePath(b.cat.files[f].Path) {
			continue
		}
		defs[f] = max(defs[f], e.value)
	}

	lead := map[int64]*candidate{}
	for _, id := range b.sortedUnits() {
		c := b.units[id]
		if id <= 0 || c.score <= 0 || c.kind == string(model.KindTest) {
			continue
		}
		f := b.cat.symbols[id].FileID
		if cur := lead[f]; cur == nil || c.score > cur.score {
			lead[f] = c
		}
	}

	filePlace, defPlace := places(files), places(defs)
	worth := func(place map[int64]float64, f int64) float64 {
		p, ok := place[f]
		if !ok {
			return 0
		}
		depth := float64(th.TextRankDepth)
		return depth / (depth + p)
	}
	for f, c := range lead {
		c.textRank = w.FileTextRank*worth(filePlace, f) + w.DefinitionTextRank*worth(defPlace, f)
		if c.sampleData && w.SampleData > 0 {
			c.textRank *= w.SampleData
		}
	}
}

// places ranks files by value, the highest at 0. Files of one value take the
// middle of the places they fill: the order among them is not evidence, and a
// place thirty look-alike files share says as little of each as the fifteenth.
func places(value map[int64]float64) map[int64]float64 {
	ids := make([]int64, 0, len(value))
	for id := range value {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if value[ids[i]] != value[ids[j]] {
			return value[ids[i]] > value[ids[j]]
		}
		return ids[i] < ids[j]
	})
	out := make(map[int64]float64, len(ids))
	for i := 0; i < len(ids); {
		end := i + 1
		for end < len(ids) && value[ids[end]] == value[ids[i]] {
			end++
		}
		for _, id := range ids[i:end] {
			out[id] = float64(i+end-1) / 2
		}
		i = end
	}
	return out
}
