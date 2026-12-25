package tee

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRedactAgain: a log written when the rules knew less is refused, and
// after RedactAgain it is readable, has lost the credential and keeps its age.
// A copy the user asked to keep raw, and a file this package did not write,
// are not touched.
func TestRedactAgain(t *testing.T) {
	root := t.TempDir()
	secret := "Fak3" + "Value77"
	old := "kind: Secret\ndata:\n  foo: " + secret + "\nrest\n"
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	write := func(rel, text string) string {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const name = "20260101-000000-0123abcd"
	logPath := write(Dir+"/"+name+".log", old)
	answer := write(AnswersDir+"/ans-0123456789abcdef.log", old)
	raw := write(RawDir+"/"+name+".log", old)
	other := write(Dir+"/notes.txt", old)

	if _, err := ReadKept(root, name); err == nil {
		t.Fatal("setup: the old log should be refused")
	}
	if err := RedactAgain(root); err != nil {
		t.Fatal(err)
	}
	text, err := ReadKept(root, name)
	if err != nil {
		t.Fatalf("the log is still refused: %v", err)
	}
	if strings.Contains(text, secret) || !strings.HasSuffix(text, "\nrest\n") {
		t.Fatalf("log reads:\n%s", text)
	}
	for p, want := range map[string]bool{logPath: false, answer: false, raw: true, other: true} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(b), secret); got != want {
			t.Errorf("%s holds the value: %v, want %v", filepath.Base(p), got, want)
		}
	}
	if fi, err := os.Stat(logPath); err != nil || !fi.ModTime().Equal(at) {
		t.Errorf("the log's time moved: %v, %v", fi, err)
	}
	if err := RedactAgain(t.TempDir()); err != nil {
		t.Errorf("a project with no logs: %v", err)
	}
}
