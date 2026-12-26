package parse

import (
	"strings"
	"testing"
)

// TestSyntaxErrorDetailNeverCountsNothing: a tree can be flagged as having an
// error with no node to show for it, and the message must not then read as if
// there were none.
func TestSyntaxErrorDetailNeverCountsNothing(t *testing.T) {
	got := syntaxErrorDetail(0, 0, 7, "")
	if strings.Contains(got, "0 error") || !strings.Contains(got, "near line 7") {
		t.Errorf("detail = %q", got)
	}
	if got := syntaxErrorDetail(1, 2, 3, ""); got != "1 error node and 2 missing tokens, first at line 3; "+
		"definitions inside the regions the parser could not read may be missing" {
		t.Errorf("detail = %q", got)
	}
}
