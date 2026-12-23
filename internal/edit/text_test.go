package edit

import (
	"errors"
	"strings"
	"testing"
)

func TestTextKeepsTheFilesOwnForm(t *testing.T) {
	cases := []struct{ name, src, insert, want string }{
		{"LF", "a\nb\n", "x\r\ny", "a\nx\ny\nb\n"},
		{"CRLF", "a\r\nb\r\n", "x\ny", "a\r\nx\r\ny\r\nb\r\n"},
		{"no final newline", "a\nb", "x", "a\nx\nb"},
		{"BOM", "\xEF\xBB\xBFa\nb\n", "x", "\xEF\xBB\xBFa\nx\nb\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			txt, err := NewText([]byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(txt.View, "\r") || strings.HasPrefix(txt.View, "\xEF\xBB\xBF") {
				t.Errorf("view keeps a CR or BOM: %q", txt.View)
			}
			if got := string(txt.Bytes(txt.View)); got != tc.src {
				t.Errorf("unchanged view round trip: %q, want %q", got, tc.src)
			}
			lines := strings.SplitN(txt.View, "\n", 2)
			edited := lines[0] + "\n" + LF(tc.insert) + "\n" + lines[1]
			if got := string(txt.Bytes(edited)); got != tc.want {
				t.Errorf("edited: %q, want %q", got, tc.want)
			}
		})
	}
	for _, bad := range []string{"caf\xE9\n", "a\r\nb\n"} {
		if _, err := NewText([]byte(bad)); !errors.Is(err, ErrNotText) {
			t.Errorf("NewText(%q) err = %v, want ErrNotText", bad, err)
		}
	}
}
