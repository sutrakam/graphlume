package indexer

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// readmeLanguageKeys maps the language names README's "Reaches `exact`
// with" table uses to the languages files are indexed as.
var readmeLanguageKeys = map[string]string{
	"Go": "go", "TypeScript": "typescript", "JavaScript": "javascript", "TSX": "tsx", "JSX": "jsx",
	"Vue": "vue", "Svelte": "svelte", "Python": "python", "Java": "java", "Scala": "scala",
	"Kotlin": "kotlin", "C": "c", "C++": "cpp", "C#": "c_sharp", "Rust": "rust", "Ruby": "ruby",
}

// TestReadmeExactLanguagesMatchTheIndexers holds README's table of which
// languages reach `exact`, and with which indexer, to indexerLanguage and the
// pins: every language the map routes to an indexer is in the table, under
// the indexer the pin names, and Go under the built-in type checker.
func TestReadmeExactLanguagesMatchTheIndexers(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "| Languages | Reaches `exact` with |")
	if start < 0 {
		t.Fatal("README.md has no \"Reaches `exact` with\" table")
	}
	end := strings.Index(text[start:], "\n\n")
	if end < 0 {
		end = len(text) - start
	}
	row := regexp.MustCompile(`(?m)^\| ([^|]+) \| ([^|]+) \|$`)
	seen := map[string]bool{}
	for _, m := range row.FindAllStringSubmatch(text[start:start+end], -1) {
		if strings.HasPrefix(m[1], "Languages") || strings.HasPrefix(m[1], "---") {
			continue
		}
		indexerCell := strings.TrimSpace(m[2])
		for _, name := range strings.Split(m[1], ",") {
			name = strings.TrimSpace(name)
			if i := strings.Index(name, " ("); i > 0 {
				name = name[:i]
			}
			key, ok := readmeLanguageKeys[name]
			if !ok {
				t.Errorf("README.md's exact table names %q, which is not a language GraphLume indexes", name)
				continue
			}
			seen[key] = true
			if key == "go" {
				if !strings.Contains(indexerCell, "Go type checker") {
					t.Errorf("README.md says Go reaches exact with %q; it is the built-in type checker", indexerCell)
				}
				continue
			}
			lang, ok := indexerLanguage[key]
			if !ok {
				t.Errorf("README.md says %s reaches exact, but no indexer reads it", name)
				continue
			}
			pin, ok := PinFor(lang)
			if !ok {
				t.Errorf("no pin for %s's indexer", name)
				continue
			}
			if !strings.Contains(indexerCell, "`"+string(pin.Indexer)+"`") {
				t.Errorf("README.md says %s reaches exact with %s; the pin is %s", name, indexerCell, pin.Indexer)
			}
		}
	}
	var missing []string
	for key := range indexerLanguage {
		if key == "csharp" { // an alias of c_sharp
			continue
		}
		if !seen[key] {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("README.md's exact table leaves out %v, which an indexer reads", missing)
	}
	if !seen["go"] {
		t.Error("README.md's exact table leaves out Go")
	}
}
