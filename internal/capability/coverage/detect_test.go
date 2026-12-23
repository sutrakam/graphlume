package coverage

import (
	"os"
	"path/filepath"
	"testing"
)

// TestParseCoverageFileDetectsShortInput: format sniffing works on a file
// shorter than the sniff window, and input in no known format is refused
// instead of being read as an empty Go coverprofile.
func TestParseCoverageFileDetectsShortInput(t *testing.T) {
	dir := t.TempDir()
	for name, tc := range map[string]struct {
		body   string
		format string // "" wants an error
	}{
		"short-lcov":  {"SF:a.go\nDA:1,1\nend_of_record\n", "lcov"},
		"short-tn":    {"TN:\nSF:a.go\nDA:1,0\n", "lcov"},
		"short-xml":   {`<coverage><packages/></coverage>`, "cobertura"},
		"short-go":    {"mode: set\na.go:1.1,2.2 1 1\n", "go-cover"},
		"header-only": {"mode: set\n", "go-cover"},
		"garbage":     {"garbage\n", ""},
		"empty":       {"", ""},
		"blank":       {"\n\n  \n", ""},
		"go-no-mode":  {"a.go:1.1,2.2 1 1\n", ""},
	} {
		p := filepath.Join(dir, name) // no extension: the content decides
		if err := os.WriteFile(p, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := ParseCoverageFile(p)
		if tc.format == "" {
			if err == nil {
				t.Errorf("%s: accepted as %s", name, rep.Format)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if rep.Format != tc.format {
			t.Errorf("%s: format %s, want %s", name, rep.Format, tc.format)
		}
	}
}

// TestParseCoverageFileRefusesEmptyByExtension: an empty or record-less
// .info, .lcov or .xml file is refused like one without an extension.
func TestParseCoverageFileRefusesEmptyByExtension(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"a.info": "", "b.lcov": "garbage\n", "c.xml": "",
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if rep, err := ParseCoverageFile(p); err == nil {
			t.Errorf("%s: accepted as %s", name, rep.Format)
		}
	}
}
