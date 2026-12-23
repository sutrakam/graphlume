package cli

import (
	"context"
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

// CLI end-to-end CFG-3: index (which runs init to create a missing index)
// rewrote the tracked .graphlume.yml, and with a byte order mark the rewrite
// put the comment ahead of it, so every later index exited 3.
func TestIndexLeavesTheRepositoryConfigAlone(t *testing.T) {
	root := isolate(t)
	file := filepath.Join(root, ".graphlume.yml")
	body := []byte("\xef\xbb\xbfindex:\n  exclude: [\"x/**\"]\n")
	if err := os.WriteFile(file, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m.go"), []byte("package m\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "index", "-q"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(file); string(b) != string(body) {
		t.Fatalf("index rewrote .graphlume.yml: %q", b)
	}
	if out, err := run(t, root, "index", "-q"); err != nil {
		t.Fatalf("second index: %v\n%s", err, out)
	}
}

// init's schema comment is in the file before the index reads it: written
// afterwards, the first answers said .graphlume.yml differs from the index.
func TestInitIndexesTheConfigItTagged(t *testing.T) {
	root := isolate(t)
	file := filepath.Join(root, ".graphlume.yml")
	for f, body := range map[string]string{file: "project:\n  name: demo\n", filepath.Join(root, "a.go"): "package a\n\nfunc A() {}\n"} {
		if err := os.WriteFile(f, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err := os.ReadFile(file) //nolint:gosec // the test's own file
	if err != nil || !strings.Contains(string(b), "yaml-language-server:") {
		t.Fatalf("init did not tag the config: %q, %v", b, err)
	}
	db, err := openReadOnly(context.Background(), projectIndexPath(root))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var size int
	if err := db.QueryRowContext(context.Background(), `SELECT size_bytes FROM files WHERE path = '.graphlume.yml' ORDER BY id DESC LIMIT 1`).Scan(&size); err != nil {
		t.Fatal(err)
	}
	if size != len(b) {
		t.Errorf("the index holds %d bytes of .graphlume.yml, the file has %d", size, len(b))
	}
}

func TestSchemaTagKeepsTheByteOrderMarkAndMode(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, ".graphlume.yml")
	if err := os.WriteFile(file, []byte("\xef\xbb\xbfproject:\n  name: demo\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := tagConfigSchema(root); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(b), "\xef\xbb\xbf# yaml-language-server: $schema=") || !strings.HasSuffix(string(b), "\nproject:\n  name: demo\n") {
		t.Errorf("config = %q", b)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", fi.Mode().Perm())
	}
	ro := t.TempDir()
	rofile := filepath.Join(ro, ".graphlume.yml")
	if err := os.WriteFile(rofile, []byte("project:\n  name: demo\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := tagConfigSchema(ro); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(rofile); string(b) != "project:\n  name: demo\n" {
		t.Errorf("a read-only config was rewritten: %q", b)
	}
}

// TestConfigValidateFailsWhereTheLoadFails is the reproducer for CFG-7: each
// of these passed the schema check ("is valid", exit 0) while index refused it
// and the other commands ran on the defaults.
func TestConfigValidateFailsWhereTheLoadFails(t *testing.T) {
	for name, body := range map[string]string{
		"duplicate key": "index:\n  max_file_bytes: 4096\nindex:\n  max_file_bytes: 8192\n",
		"out of range":  "index:\n  max_file_bytes: -5\n",
		"bad engine":    "index:\n  incremental_engine: warp\n",
		"bad profile":   "mcp:\n  profile: nonsense\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := isolate(t)
			if err := os.WriteFile(filepath.Join(root, ".graphlume.yml"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := run(t, root, "config", "validate")
			if err == nil || strings.Contains(out, "is valid") {
				t.Fatalf("validate passed a config the load refuses: err=%v\n%s", err, out)
			}
		})
	}
}
