package store

import "testing"

func TestFoldName(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Transaction", "transaction"},
		{"STRASSE", "strasse"},
		{"Straße", "strasse"},
		{"İstanbul", "istanbul"},
		{"ISPARTA", "isparta"},
		{"ısparta", "isparta"},
		{"ΟΔΟΣ", "οδοσ"},
		{"οδος", "οδοσ"},
		{"café", "café"}, // decomposed é folds to the composed form
		{"", ""},
	} {
		if got := FoldName(c.in); got != c.want {
			t.Errorf("FoldName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
