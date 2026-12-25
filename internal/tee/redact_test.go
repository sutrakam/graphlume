package tee

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testToken = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"
	testKey   = "MIIEowIBAAKCAQEA0EXAMPLEnotarealkey0000000000000000000000000000"
)

// leaky writes a file whose printing leaks a token and a key block, the key
// block placed so that a chunked copy would split it.
func leaky(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("GITHUB_TOKEN=" + testToken + "\n")
	for b.Len() < redactChunk-40 {
		b.WriteString("filler line that is not a secret\n")
	}
	b.WriteString("-----BEGIN RSA PRIVATE KEY-----\n" + testKey + "\n" +
		"AAAAB3NzaC1yc2EAAAADAQABAAABgQEXAMPLE0000000000000000000000000\n-----END RSA PRIVATE KEY-----\n")
	b.WriteString("FAIL: the end\n")
	p := filepath.Join(root, "leak.txt")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestTeeLogRedacted(t *testing.T) {
	root := t.TempDir()
	want := leaky(t, root)
	r := tryRun(t, root, "cat leak.txt; exit 1")
	if r.Log == "" || r.RawBytes != int64(len(want)) {
		t.Fatalf("%+v", r)
	}
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Log)))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testToken, testKey} {
		if strings.Contains(string(got), secret) {
			t.Errorf("the log keeps a secret: %q", secret)
		}
		if strings.Contains(r.Shown, secret) {
			t.Errorf("the shown output keeps a secret: %q", secret)
		}
	}
	if !strings.Contains(string(got), "FAIL: the end") || !strings.Contains(string(got), "GITHUB_TOKEN=") {
		t.Errorf("the log lost what was not a secret")
	}
	// The output is past what is read whole, so it was cut: the note says so.
	if !strings.HasSuffix(r.Shown, "\n"+ShortenedNote+r.Log) {
		t.Errorf("%q", r.Shown[max(0, len(r.Shown)-200):])
	}
	if r.RawLog != "" {
		t.Errorf("a raw copy without --keep-raw: %q", r.RawLog)
	}
	if e, _ := os.ReadDir(filepath.Join(root, filepath.FromSlash(RawDir))); len(e) != 0 {
		t.Errorf("a raw copy without --keep-raw: %v", e)
	}
}

func TestKeepRawNotMentionedToAgent(t *testing.T) {
	root := t.TempDir()
	want := leaky(t, root)
	r := tryRun(t, root, "cat leak.txt; exit 1", func(o *Options) { o.KeepRaw = true })
	if r.Log == "" || r.RawLog == "" || !strings.HasPrefix(r.RawLog, RawDir+"/") {
		t.Fatalf("%+v", r)
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.RawLog)))
	if err != nil || string(raw) != want {
		t.Errorf("the raw copy is not what the command printed: %v", err)
	}
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(r.RawLog)))
	if err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("raw copy mode: %v %v", fi, err)
	}
	for _, s := range []string{r.RawLog, "raw/", "raw output", "keep-raw", testToken, testKey} {
		if strings.Contains(r.Shown, s) {
			t.Errorf("the shown output mentions %q", s)
		}
	}
	// --keep-raw keeps no unredacted copy for a command that succeeds without
	// --always-tee, although its log is kept because a part was not shown.
	if r := tryRun(t, root, "cat leak.txt", func(o *Options) { o.KeepRaw = true }); r.RawLog != "" || r.Log == "" {
		t.Errorf("%+v", r)
	}
	if e, _ := os.ReadDir(filepath.Join(root, filepath.FromSlash(RawDir))); len(e) != 1 {
		t.Errorf("raw copies: %v", e)
	}
}
