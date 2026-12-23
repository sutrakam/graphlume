package mcp

import (
	"context"
	"fmt"
	"strings"

	cfgscan "github.com/sutrakam/graphlume/internal/analyze/config"
)

// localeKeyProbe is how many full-text matches localeKeyNote reads looking
// for a locale file. It bounds the cost of a miss; a locale file ranked below
// it goes unnamed, and the note is then left out rather than made up.
const localeKeyProbe = 50

// localeKeyNote answers a symbol lookup that found nothing for a name shaped
// like a translation key (users.show.title, errors:blank).
//
// Translation and locale files are indexed as one node each (kind locale),
// not one per key, so a key that an earlier index held as a configuration
// symbol is no definition now. The key is still in the file's text. This
// note runs the full-text search the reader would run next and, when a
// locale file holds every word of the name, names it, so the miss is not
// read as "no such key". It is empty when the name is not key-shaped or no
// locale file among the best matches holds its words: the miss is then
// stated by the plain not-found note alone, as before.
func (s *Server) localeKeyNote(ctx context.Context, name string) string {
	name = strings.TrimSpace(name)
	if !strings.ContainsAny(name, ".:") || strings.ContainsAny(name, " \t\n") {
		return ""
	}
	words := wordRuns(name)
	if len(words) < 2 {
		return ""
	}
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = `"` + w + `"`
	}
	matches, err := s.deps.Registry.SearchFiles(ctx, strings.Join(quoted, " "), localeKeyProbe)
	if err != nil {
		return ""
	}
	var paths []string
	for _, m := range matches {
		if cfgscan.IsLocaleFile(m.Path) {
			paths = append(paths, m.Path)
		}
	}
	if len(paths) == 0 {
		return ""
	}
	count := fmt.Sprintf("%d translation or locale file(s)", len(paths))
	if len(matches) >= localeKeyProbe {
		count = "at least " + count
	}
	return fmt.Sprintf("The words of %q are in %s, e.g. %s. Such a file is one symbol of kind locale, "+
		"not one per key, so its keys are not definitions: search with query %q lists the files and lines.",
		name, count, paths[0], strings.Join(words, " "))
}
