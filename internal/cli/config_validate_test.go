package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigValidateReportsLine(t *testing.T) {
	root := isolate(t)
	file := filepath.Join(root, ".graphlume.yml")
	if err := os.WriteFile(file, []byte("project:\n  name: demo\nindex:\n  max_file_bytes: lots\n  nope: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "config", "validate")
	if err == nil {
		t.Fatalf("a bad config validated:\n%s", out)
	}
	for _, want := range []string{".graphlume.yml:4: index.max_file_bytes: got a string, want a whole number", ".graphlume.yml:5: index.nope: unknown key"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if err := os.WriteFile(file, []byte("project:\n  name: demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "config", "validate"); err != nil || !strings.Contains(out, "is valid") {
		t.Errorf("good config: err=%v\n%s", err, out)
	}
}

func TestInitTagsAnExistingConfigWithTheSchema(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, ".graphlume.yml")
	if err := os.WriteFile(file, []byte("project:\n  name: demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := tagConfigSchema(root); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(b), "# yaml-language-server: $schema=") || strings.Count(string(b), "yaml-language-server") != 1 {
		t.Errorf("config = %q", b)
	}
}

func TestConfigValidateRefusesAnOversizeConfig(t *testing.T) {
	root := isolate(t)
	file := filepath.Join(root, ".graphlume.yml")
	if err := os.WriteFile(file, append([]byte("# "), make([]byte, 2<<20)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "config", "validate"); err == nil || !strings.Contains(err.Error()+out, "limit") {
		t.Errorf("err=%v out=%s", err, out)
	}
	before, _ := os.ReadFile(file)
	if err := tagConfigSchema(root); err == nil {
		t.Error("tagConfigSchema rewrote an oversize config")
	}
	after, _ := os.ReadFile(file)
	if len(before) != len(after) {
		t.Error("oversize config was modified")
	}
}
