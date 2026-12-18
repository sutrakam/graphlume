// Package grammarset is the set of tree-sitter grammars GraphLume offers, and
// the only place the rest of GraphLume asks gotreesitter which languages exist.
//
// gotreesitter carries 206 grammars. Four of them come from repositories under
// a copyleft licence: caddy, disassembly and jq (GPL-3.0) and nim (MPL-2.0).
// GraphLume is Apache-2.0 and does not ship them. Two things keep them out:
//
//   - The build. Every build of GraphLume passes the tags scripts/grammar-tags.sh
//     prints: grammar_subset, gotreesitter_no_copyleft and one
//     grammar_subset_<name> for each line of grammars.tsv. Under them
//     gotreesitter compiles in the table and the scanner of the listed grammars
//     and of no other, so the four are not in the binary at all.
//     scripts/release/checkgrammars checks a built binary for that.
//   - This package. Its functions never return one of the four, whatever the
//     build. A build made without the tags (a bare `go build`, `go install`)
//     still carries the four tables, because gotreesitter embeds every table
//     unless told otherwise, but GraphLume does not detect, list or parse them,
//     so it behaves the same as a release build.
//
// Linked reports which of the two builds this is.
package grammarset

import (
	_ "embed"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter/grammars"
)

// excluded are the grammars GraphLume does not ship, with the SPDX identifier
// of the licence that is the reason.
var excluded = map[string]string{
	"caddy":       "GPL-3.0",
	"disassembly": "GPL-3.0",
	"jq":          "GPL-3.0",
	"nim":         "MPL-2.0",
}

//go:embed grammars.tsv
var grammarsFile string

// Excluded returns the names of the grammars GraphLume does not ship, sorted.
func Excluded() []string {
	out := make([]string, 0, len(excluded))
	for name := range excluded {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ExcludedLicence returns the licence a grammar is left out for, and whether
// it is left out.
func ExcludedLicence(name string) (string, bool) {
	licence, ok := excluded[strings.ToLower(strings.TrimSpace(name))]
	return licence, ok
}

// Grammar is one grammar a GraphLume binary links.
type Grammar struct {
	// Name is the language's name, as gotreesitter and the index spell it.
	Name string
	// Licence is the SPDX identifier of the licence of the grammar's repository.
	Licence string
	// Repository is where the grammar comes from.
	Repository string
}

// Shipped returns the grammars grammars.tsv lists, sorted by name: the ones a
// release build compiles in, each with its licence.
func Shipped() []Grammar {
	var out []Grammar
	for _, line := range strings.Split(grammarsFile, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		g := Grammar{Name: strings.TrimSpace(fields[0])}
		if len(fields) > 1 {
			g.Licence = strings.TrimSpace(fields[1])
		}
		if len(fields) > 2 {
			g.Repository = strings.TrimSpace(fields[2])
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// AllLanguages returns every language GraphLume offers.
func AllLanguages() []grammars.LangEntry {
	all := grammars.AllLanguages()
	out := all[:0:0]
	for _, entry := range all {
		if _, skip := excluded[entry.Name]; !skip {
			out = append(out, entry)
		}
	}
	return out
}

// DetectLanguage returns the language of a file name, or nil.
func DetectLanguage(filename string) *grammars.LangEntry {
	return offered(grammars.DetectLanguage(filename))
}

// DetectLanguageByName returns the language with this name, or nil.
func DetectLanguageByName(name string) *grammars.LangEntry {
	return offered(grammars.DetectLanguageByName(name))
}

// DetectLanguageByShebang returns the language a first line's interpreter
// names, or nil.
func DetectLanguageByShebang(firstLine string) *grammars.LangEntry {
	return offered(grammars.DetectLanguageByShebang(firstLine))
}

// BlobByName returns a language's grammar table, or nil when GraphLume does
// not offer the language.
func BlobByName(name string) []byte {
	if _, skip := ExcludedLicence(name); skip {
		return nil
	}
	return grammars.BlobByName(name)
}

func offered(entry *grammars.LangEntry) *grammars.LangEntry {
	if entry == nil {
		return nil
	}
	if _, skip := excluded[entry.Name]; skip {
		return nil
	}
	return entry
}
