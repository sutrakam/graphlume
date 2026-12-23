package context

import (
	"math"
	"sort"
)

// Term rarity.
//
// ParseTask weighs a word by its part in the SENTENCE: an identifier over a
// noun over a verb. It cannot know how much the word says about THIS
// repository, and on a large one that is most of what matters. In a nine-file
// fixture every task noun is a fair pointer at code; in a repository of a
// thousand files "file", "never", "same" and "does" are in most of them, in
// hundreds of symbol names (test names are sentences), and a task's rare word —
// "password", "twice", "unreliable" — counted no more than they did. Seeds,
// text coverage and the corroboration count were all won by the common words,
// and the answer filled with code that merely spelled them.
//
// weighByRarity gives each term a Rarity: its inverse document frequency over
// the index's file text, relative to the task's rarest term. The word that
// separates the task from the rest of the repository keeps its full weight as
// text evidence, and a word most files contain keeps a fraction of it.
// Relative, so a task whose words are all equally common is weighed exactly
// as before. Names are not scaled (see Term.textWeight): a name the task
// spells is specific however common its words, and nameCoverage already tells
// a whole-name match from a common word inside a long name.

// rarityFloor is the least share of its weight a term keeps, however common.
// A word in every file still says something — it is the task's word — and a
// zero weight would drop it from every coverage count and every seed.
const rarityFloor = 0.2

// rarityPrior is a count of imaginary files that contain every term, added to
// both sides of the frequency. A frequency is evidence only over enough
// files: in a twelve-file fixture a word in one README and a word in nine
// files differ by chance as much as by meaning, and unsmoothed the README word
// would scale the fixture's real domain nouns down to half. With the prior,
// a small index weighs its words nearly as the sentence does, and the
// frequencies of a large one dominate it.
const rarityPrior = 20

// maxRarityTerms bounds how many terms are counted: a handful of indexed
// lookups each (queryForms), which are also the text evidence. A task longer than this is weighed on its first terms by
// grammar order; the rest keep their weight.
const maxRarityTerms = 16

// weighByRarity returns in with each term's Rarity set from tm, the files each
// term is in (see the comment at the top of this file). Terms are re-sorted
// so that, among terms of one weight, the text search's MaxQueryTerms are the
// most telling ones rather than the alphabetically first.
//
// A term no file contains is left as it is: it matches nothing, so its weight
// changes no score, and it must not become the reference every other term is
// scaled against.
func weighByRarity(tm termMatches, files int, in Intent) Intent {
	if files <= 1 || len(in.Terms) < 2 {
		return in
	}
	idf := make([]float64, len(in.Terms))
	best := 0.0
	for i, t := range in.Terms {
		if i >= maxRarityTerms {
			break
		}
		df := len(tm[t.Text])
		if df == 0 {
			continue
		}
		idf[i] = math.Log(1 + float64(files+rarityPrior)/float64(df+rarityPrior))
		if idf[i] > best {
			best = idf[i]
		}
	}
	if best <= 0 {
		return in
	}
	out := in
	out.Terms = make([]Term, len(in.Terms))
	copy(out.Terms, in.Terms)
	for i := range out.Terms {
		if idf[i] <= 0 {
			continue
		}
		share := idf[i] / best
		if share < rarityFloor {
			share = rarityFloor
		}
		out.Terms[i].Rarity = share
	}
	// Grammar first, as ParseTask ordered them; among terms of one weight the
	// rarer first, so the MaxQueryTerms the text search asks are the most
	// telling ones and not the alphabetically first.
	sort.SliceStable(out.Terms, func(i, j int) bool {
		a, b := out.Terms[i], out.Terms[j]
		if a.Weight != b.Weight {
			return a.Weight > b.Weight
		}
		if a.textWeight() != b.textWeight() {
			return a.textWeight() > b.textWeight()
		}
		return a.Text < b.Text
	})
	return out
}
