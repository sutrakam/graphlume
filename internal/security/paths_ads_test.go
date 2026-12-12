package security

import (
	"errors"
	"testing"
)

// A colon after the volume names an alternate data stream on NTFS
// ("notes.txt:hidden", ".env::$DATA"): the name the classifier sees is not the
// file that is read. Refused on every OS, so the answer does not depend on the
// machine serving it.
func TestValidatePathRejectsADS(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "notes.txt", "hello\n")
	for _, rel := range []string{
		"notes.txt:hidden",
		".env::$DATA",
		"notes.txt::$DATA",
		"dir/file.go:stream:$DATA",
		"dir:x/file.go",
	} {
		got, err := ValidatePath(root, rel)
		if !errors.Is(err, ErrAmbiguousPath) {
			t.Errorf("ValidatePath(root, %q) = (%q, %v), want %v", rel, got, err, ErrAmbiguousPath)
		}
	}
}

// A component of the form NAME~<digit> can be an 8.3 short name on Windows
// (SECRET~1.ENV opens secrets.env), which slips past name-based sensitivity
// checks. Refused on every OS; a tilde not followed by a digit is fine.
func TestValidatePathRejectsShortName(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"ENVIRO~1",
		"SECRET~1.ENV",
		"config/CREDEN~2.JSO",
		"PROGRA~12/x.go",
		"a/b~3/c.go",
	} {
		got, err := ValidatePath(root, rel)
		if !errors.Is(err, ErrAmbiguousPath) {
			t.Errorf("ValidatePath(root, %q) = (%q, %v), want %v", rel, got, err, ErrAmbiguousPath)
		}
	}
	for _, rel := range []string{
		"main.go~",
		"~/notes.md",
		"docs/~draft.md",
		"a~b/c.go",
	} {
		if _, err := ValidatePath(root, rel); err != nil {
			t.Errorf("ValidatePath(root, %q) = %v, want success", rel, err)
		}
	}
}
