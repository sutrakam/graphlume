package cli

import (
	"strings"
	"testing"
)

// CLI end-to-end M2: completion printed its script under --json, and
// licenses --notice wrote a file and printed text.
func TestTextOnlyCommandsRefuseJSON(t *testing.T) {
	for _, args := range [][]string{
		{"completion", "zsh", "--json"},
		{"completion", "bash", "--json"},
		{"licenses", "--notice", "--json"},
	} {
		out, err := runRoot(t, args...)
		if err == nil || !strings.Contains(err.Error()+out, "--json") {
			t.Errorf("%v: want a refusal naming --json, got err=%v\n%s", args, err, out)
		}
	}
}
