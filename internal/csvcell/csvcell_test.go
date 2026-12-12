package csvcell

import "testing"

func TestCSVCellSafe(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"a=b", "a=b"},
		{"'already", "'already"},
		{"=CMD('calc')!A0", "'=CMD('calc')!A0"},
		{"+1+1", "'+1+1"},
		{"-2+3", "'-2+3"},
		{"@babel/core/index.js:parse", "'@babel/core/index.js:parse"},
		{"\t=1+1", "'\t=1+1"},
		{"\r=1+1", "'\r=1+1"},
		{"＝1+1", "'＝1+1"},         // full-width equals
		{"＋1", "'＋1"},             // full-width plus
		{"－1", "'－1"},             // full-width hyphen-minus
		{"＠SUM(A1)", "'＠SUM(A1)"}, // full-width commercial at
		{"Ａ", "Ａ"},                // full-width A is text
		{" =1", " =1"},
		{"\xff=1", "\xff=1"}, // invalid UTF-8 is left as it is
	}
	for _, c := range cases {
		if got := Safe(c.in); got != c.want {
			t.Errorf("Safe(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCSVCellRow(t *testing.T) {
	got := Row("=a", "b", "@c")
	want := []string{"'=a", "b", "'@c"}
	if len(got) != len(want) {
		t.Fatalf("Row = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Row = %q, want %q", got, want)
		}
	}
}
