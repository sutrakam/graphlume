package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnknownChoicesAreRefused covers CFG-8 and M9: an unknown --format fell
// back to the default output, and an empty --base= fell back to the default
// base, so a CI job whose $BASE was unset compared main with itself and passed.
func TestUnknownChoicesAreRefused(t *testing.T) {
	for _, args := range [][]string{
		{"ci", "check", "--format", "xml"},
		{"pack", "--format", "docx"},
		{"pack", "--format", "plain"},
		{"ci", "check", "--base="},
		{"pr-impact", "--base="},
		{"guard", "diff", "--base="},
		{"ci", "check", "--head", " "},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root := isolate(t)
			out, err := run(t, root, args...)
			var ec *ExitCodeError
			if !errors.As(err, &ec) || ec.Code != exitCodeUsage {
				t.Fatalf("want a usage error (exit 2), got err=%v\n%s", err, out)
			}
		})
	}
}

func TestConfigValidateRefusesAnUnknownLanguage(t *testing.T) {
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, ".graphlume.yml"), []byte("languages: [go, klingon]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "config", "validate")
	if err == nil || !strings.Contains(out, `"klingon"`) || strings.Contains(out, `"go"`) {
		t.Fatalf("err=%v\n%s", err, out)
	}
}
