package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/parse"
)

// The guide and the troubleshooting page state how many grammars extract
// definitions and how many are searchable by text alone, and name one of the
// second kind as the example. All three are this build's.
func TestTheGuideCountsTheGrammarsThisBuildHas(t *testing.T) {
	textOnly := parse.TextOnlyLanguages()
	total := len(parse.PureGoBackend().Languages())
	count := fmt.Sprintf("%d of the %d grammars", len(textOnly), total)
	guide := strings.Join(strings.Fields(repoFile(t, "docs/USER_GUIDE.md")), " ")
	help := strings.Join(strings.Fields(repoFile(t, "docs/troubleshooting.md")), " ")
	for page, text := range map[string]string{"docs/USER_GUIDE.md": guide, "docs/troubleshooting.md": help} {
		if !strings.Contains(text, count) {
			t.Errorf("%s does not say %q", page, count)
		}
		_, rest, ok := strings.Cut(text, "no definition query for \"")
		example, _, _ := strings.Cut(rest, `"`)
		if !ok || parse.ExtractsDefinitions(example) {
			t.Errorf("%s gives %q as a text-only language, and it has definitions", page, example)
		}
	}
	if want := fmt.Sprintf("%d have a definition query", total-len(textOnly)); !strings.Contains(guide, want) {
		t.Errorf("docs/USER_GUIDE.md does not say %q", want)
	}
}
