package parse

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Fuzz targets for the input-facing code of this package. A source file is
// repository content, so every byte reaching Parse is untrusted.

// fuzzCeiling bounds one fuzzed parse. An input that takes longer than this
// plus fuzzSlack is reported as a hang.
const (
	fuzzCeiling   = 5 * time.Second
	fuzzSlack     = 10 * time.Second
	fuzzSeedBytes = 4 << 10
	fuzzMaxSource = 16 << 10
)

// fuzzLanguages is every language the registry serves, sorted, so a fuzzed
// index names the same language on every run.
func fuzzLanguages(reg Registry) []string {
	langs := reg.Languages()
	sort.Strings(langs)
	return langs
}

// addFixtureSeeds adds every language fixture under fixtures/langs as a seed,
// with the index of its language, plus CRLF and lone-CR forms of the first
// file of each language.
func addFixtureSeeds(f *testing.F, langs []string) {
	f.Helper()
	index := map[string]uint16{}
	for i, l := range langs {
		index[l] = uint16(i) //nolint:gosec // G115: a few hundred languages
	}
	dirs, err := os.ReadDir(langFixtureRoot)
	if err != nil {
		f.Fatalf("read %s: %v", langFixtureRoot, err)
	}
	for _, d := range dirs {
		li, ok := index[d.Name()]
		if !d.IsDir() || !ok {
			continue
		}
		files, err := os.ReadDir(filepath.Join(langFixtureRoot, d.Name()))
		if err != nil {
			f.Fatal(err)
		}
		first := true
		for _, e := range files {
			if e.IsDir() || e.Name() == "expected.tsv" || filepath.Ext(e.Name()) == ".md" {
				continue
			}
			src, err := os.ReadFile(filepath.Join(langFixtureRoot, d.Name(), e.Name()))
			if err != nil {
				f.Fatal(err)
			}
			if len(src) > fuzzSeedBytes {
				src = src[:fuzzSeedBytes]
			}
			f.Add(li, src)
			if first {
				first = false
				f.Add(li, bytes.ReplaceAll(src, []byte("\n"), []byte("\r\n")))
				f.Add(li, bytes.ReplaceAll(src, []byte("\n"), []byte("\r")))
			}
		}
	}
	f.Add(uint16(0), []byte{})
	f.Add(uint16(1), []byte("\xef\xbb\xbf\x00\xff\r"))
}

// lineLens is the length in bytes of each line of src, a line ending at "\n"
// (the "\r" of a CRLF stays on its line, as tree-sitter counts columns).
func lineLens(src []byte) []int {
	var out []int
	for {
		i := bytes.IndexByte(src, '\n')
		if i < 0 {
			return append(out, len(src))
		}
		out = append(out, i)
		src = src[i+1:]
	}
}

// checkPos reports a position that does not point into src: a line before
// the first or after the last, or a column past the end of its line.
func checkPos(lines []int, p model.Position) error {
	if p.Line < 1 || p.Line > len(lines) {
		return fmt.Errorf("line %d outside 1..%d", p.Line, len(lines))
	}
	if p.Col < 0 || p.Col > lines[p.Line-1] {
		return fmt.Errorf("column %d outside 0..%d on line %d", p.Col, lines[p.Line-1], p.Line)
	}
	return nil
}

func checkRange(lines []int, r model.Range) error {
	if err := checkPos(lines, r.Start); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	if err := checkPos(lines, r.End); err != nil {
		return fmt.Errorf("end: %w", err)
	}
	if r.End.Line < r.Start.Line || r.End.Line == r.Start.Line && r.End.Col < r.Start.Col {
		return fmt.Errorf("end %d:%d before start %d:%d", r.End.Line, r.End.Col, r.Start.Line, r.Start.Col)
	}
	return nil
}

// checkResult asserts the invariants every Result holds for src, which is the
// text as the parser read it (lone carriage returns already line feeds).
func checkResult(res *Result, src []byte) error {
	switch res.Status {
	case StatusOK, StatusPartial, StatusFailed, StatusSkipped:
	default:
		return fmt.Errorf("status %q is not a valid status", res.Status)
	}
	if res.Status == StatusOK && res.Reason != model.ParseReasonNone {
		return fmt.Errorf("status ok with reason %q", res.Reason)
	}
	if res.Status != StatusOK && res.Reason == model.ParseReasonNone {
		return fmt.Errorf("status %q with no reason", res.Status)
	}
	lines := lineLens(src)
	if res.FirstErrorLine < 0 || res.FirstErrorLine > len(lines) {
		return fmt.Errorf("first error line %d outside 0..%d", res.FirstErrorLine, len(lines))
	}
	if res.ErrorNodes < 0 || res.MissingTokens < 0 || res.ParsedBytes < 0 || res.ParsedBytes > len(src) {
		return fmt.Errorf("negative count or parsed bytes past the end: %d %d %d", res.ErrorNodes, res.MissingTokens, res.ParsedBytes)
	}
	for _, s := range res.Symbols {
		if err := checkRange(lines, s.Range); err != nil {
			return fmt.Errorf("symbol %q (%s): %w", s.Name, s.Kind, err)
		}
		if s.Confidence == model.ConfidenceExact {
			return fmt.Errorf("symbol %q claims exact confidence from a syntactic parse", s.Name)
		}
	}
	starts := map[model.Position]bool{}
	for _, r := range res.References {
		starts[r.Range.Start] = true
	}
	defs := map[model.Position]bool{}
	for _, s := range res.Symbols {
		defs[s.Range.Start] = true
	}
	for _, r := range res.References {
		if r.Nested || r.NestedOwner {
			if !defs[r.Value] {
				return fmt.Errorf("reference %q value %+v is the start of no definition", r.Name, r.Value)
			}
			continue
		}
		if r.Value != (model.Position{}) && !starts[r.Value] {
			return fmt.Errorf("reference %q value %+v is the start of no reference", r.Name, r.Value)
		}
		if err := checkRange(lines, r.Range); err != nil {
			return fmt.Errorf("reference %q (%s): %w", r.Name, r.Kind, err)
		}
		if r.Value != (model.Position{}) {
			if err := checkPos(lines, r.Value); err != nil {
				return fmt.Errorf("reference %q value: %w", r.Name, err)
			}
		}
	}
	for _, im := range res.Imports {
		if err := checkRange(lines, im.Range); err != nil {
			return fmt.Errorf("import %q: %w", im.Path, err)
		}
	}
	return nil
}

// hasLoneCR reports whether src holds a carriage return not followed by a
// line feed.
func hasLoneCR(src []byte) bool {
	for i, c := range src {
		if c == '\r' && (i+1 == len(src) || src[i+1] != '\n') {
			return true
		}
	}
	return false
}

// timeBound reports whether a reason may depend on the wall clock, which
// makes two parses of the same text legitimately differ.
func timeBound(r model.ParseReason) bool {
	return r == model.ParseReasonBudgetExceeded || r == model.ParseReasonStoppedEarly
}

// FuzzParse drives every registered language through the public Parse entry,
// the SFC parsers for vue and svelte included. It must not panic (a panic the
// parser recovers counts too), must not hang, must return a valid Status, and
// every range it reports must lie within the source with lines from 1. A lone
// carriage return is promised to read as a line feed (normalizeLoneCR), so
// the text with each one replaced must parse to the same result; text with
// none must parse to the same result twice.
func FuzzParse(f *testing.F) {
	reg := NewRegistry(WithParseCeiling(fuzzCeiling), WithMaxSourceBytes(fuzzMaxSource))
	langs := fuzzLanguages(reg)
	addFixtureSeeds(f, langs)
	loaded := map[string]bool{}
	f.Fuzz(func(t *testing.T, li uint16, src []byte) {
		lang := langs[int(li)%len(langs)]
		p := reg.ForLanguage(lang)
		if p == nil {
			t.Skip()
		}
		path := "src/Input." + lang
		// The first parse of a language loads its grammar, which for the largest
		// takes longer than the watchdog allows under the race detector.
		if !loaded[lang] {
			loaded[lang] = true
			_, _ = p.Parse(context.Background(), path, []byte("x\n"))
		}
		run := func(text []byte) *Result {
			before := RecoveredPanics.Load()
			start := time.Now()
			// A parse that never returns would stall the fuzzer without a
			// report; panicking from the watchdog makes the input a crasher.
			watchdog := time.AfterFunc(fuzzCeiling+fuzzSlack, func() {
				panic(fmt.Sprintf("%s: parse of %d bytes still running after %v", lang, len(text), fuzzCeiling+fuzzSlack))
			})
			res, err := p.Parse(context.Background(), path, text)
			watchdog.Stop()
			if took := time.Since(start); took > fuzzCeiling+fuzzSlack {
				t.Fatalf("%s: parse took %v, past the %v ceiling", lang, took, fuzzCeiling)
			}
			if n := RecoveredPanics.Load() - before; n != 0 {
				t.Fatalf("%s: %d panics recovered during the parse", lang, n)
			}
			if err != nil {
				t.Fatalf("%s: run-level error: %v", lang, err)
			}
			if res == nil {
				t.Fatalf("%s: nil result", lang)
			}
			if res.Language != lang {
				t.Fatalf("%s: result language %q", lang, res.Language)
			}
			if err := checkResult(res, normalizeLoneCR(text)); err != nil {
				t.Fatalf("%s: %v", lang, err)
			}
			return res
		}
		res := run(src)
		var other *Result
		what := ""
		switch {
		case hasLoneCR(src):
			other, what = run(normalizeLoneCR(src)), "lone CR and LF read differently"
		case len(src) <= 2048:
			// The index is promised to be deterministic: the same text
			// parses the same on a second reading.
			other, what = run(src), "a second parse differs"
		default:
			return
		}
		if timeBound(res.Reason) || timeBound(other.Reason) {
			return
		}
		if res.Status != other.Status || res.Reason != other.Reason ||
			!reflect.DeepEqual(res.Symbols, other.Symbols) ||
			!reflect.DeepEqual(res.References, other.References) ||
			!reflect.DeepEqual(res.Imports, other.Imports) {
			t.Fatalf("%s: %s:\n%s %s %d symbols %d refs %d imports\n%s %s %d symbols %d refs %d imports",
				lang, what, res.Status, res.Reason, len(res.Symbols), len(res.References), len(res.Imports),
				other.Status, other.Reason, len(other.Symbols), len(other.References), len(other.Imports))
		}
	})
}
