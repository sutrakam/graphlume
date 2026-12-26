package relazy

import (
	"bytes"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// required is a set of literals of which every match of a pattern holds at
// least one. A text that holds none cannot match, so the engine, which reads
// most patterns one rune at a time, need not run on it: finding a literal
// takes a small part of the time. The zero value says nothing is known and
// rules nothing out.
type required struct {
	lits []literal
}

// literal is one of them. With fold set it is lower-case ASCII, found in any
// case.
type literal struct {
	text  string
	bytes []byte // text again, for a search in bytes
	fold  bool
}

// maxRequired is how many alternatives are looked for one after the other;
// past that, looking costs as much as the engine.
const maxRequired = 8

// requiredOf derives the literals from expr as the engine parses it, so an
// alternation, a flag or an optional part means here what it means there. An
// invalid expression yields the zero value; compiling it reports the error.
func requiredOf(expr string) required {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return required{}
	}
	return requiredIn(re)
}

func requiredIn(re *syntax.Regexp) required {
	switch re.Op {
	case syntax.OpLiteral:
		return literalIn(re.Rune, re.Flags&syntax.FoldCase != 0)
	case syntax.OpCapture, syntax.OpPlus:
		return requiredIn(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min > 0 {
			return requiredIn(re.Sub[0])
		}
	case syntax.OpConcat:
		// Every part must match, so any one part's literals will do: the
		// longest, as the rarest.
		var best required
		for _, sub := range re.Sub {
			if r := requiredIn(sub); r.better(best) {
				best = r
			}
		}
		return best
	case syntax.OpAlternate:
		// One branch matches, so every branch must name a literal.
		var all required
		for _, sub := range re.Sub {
			r := requiredIn(sub)
			if len(r.lits) == 0 {
				return required{}
			}
			for _, l := range r.lits {
				if !slices.ContainsFunc(all.lits, func(o literal) bool { return o.text == l.text && o.fold == l.fold }) {
					all.lits = append(all.lits, l)
				}
			}
		}
		if len(all.lits) > maxRequired {
			return required{}
		}
		return all
	}
	return required{}
}

// literalIn is the longest run of runes that a byte search finds exactly where
// the engine would match them. A run ends at the replacement character, which
// the engine also reads for a byte that is not UTF-8, and, under fold, at any
// rune with a spelling outside ASCII in the other case (k and s among them).
func literalIn(runes []rune, fold bool) required {
	var best, run []rune
	for _, r := range append(slices.Clone(runes), utf8.RuneError) {
		plain := r != utf8.RuneError
		if fold && plain {
			for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
				plain = plain && f < utf8.RuneSelf
			}
			plain = plain && r < utf8.RuneSelf
			r = unicode.ToLower(r)
		}
		if plain {
			run = append(run, r)
			continue
		}
		if len(run) > len(best) {
			best = run
		}
		run = nil
	}
	if len(best) == 0 {
		return required{}
	}
	return required{lits: []literal{{text: string(best), bytes: []byte(string(best)), fold: fold}}}
}

// better reports whether r is likelier to rule a text out than o: its shortest
// literal is longer, or as long and there are fewer of them.
func (r required) better(o required) bool {
	if len(r.lits) == 0 || len(o.lits) == 0 {
		return len(r.lits) > 0
	}
	if a, b := r.shortest(), o.shortest(); a != b {
		return a > b
	}
	return len(r.lits) < len(o.lits)
}

func (r required) shortest() int {
	n := len(r.lits[0].text)
	for _, l := range r.lits[1:] {
		n = min(n, len(l.text))
	}
	return n
}

// missingFrom reports that s holds none of the literals, so the pattern does
// not match in it.
func (r required) missingFrom(s string) bool {
	for _, l := range r.lits {
		if l.fold && foldContains(s, l.text) || !l.fold && strings.Contains(s, l.text) {
			return false
		}
	}
	return len(r.lits) > 0
}

// missingFromBytes is missingFrom without a copy of b.
func (r required) missingFromBytes(b []byte) bool {
	for _, l := range r.lits {
		if l.fold && foldContains(b, l.text) || !l.fold && bytes.Contains(b, l.bytes) {
			return false
		}
	}
	return len(r.lits) > 0
}

// foldContains reports whether s holds lower, lower-case ASCII, in any case.
func foldContains[T string | []byte](s T, lower string) bool {
	for i := 0; i+len(lower) <= len(s); i++ {
		n := 0
		for n < len(lower) && lowerByte(s[i+n]) == lower[n] {
			n++
		}
		if n == len(lower) {
			return true
		}
	}
	return false
}

func lowerByte(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
