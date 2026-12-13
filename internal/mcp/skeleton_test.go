package mcp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// skeletonCanary is text that must never come back from a refused read.
const skeletonCanary = "CANARY-7f3a-never-served"

// skeletonFixture lays out a repository and a sibling directory outside it.
// The outside directory holds what an attacker wants: a credentials file.
func skeletonFixture(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	if r, err := filepath.EvalSymlinks(base); err == nil {
		base = r
	}
	root = filepath.Join(base, "repo")
	outside = filepath.Join(base, "outside")
	for _, d := range []string{root, outside, filepath.Join(root, "pkg"), filepath.Join(root, ".aws")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(outside, "credentials"), "aws_secret_access_key = "+skeletonCanary+"\n")
	write(filepath.Join(root, "pkg", "ok.go"), "package pkg\n\n// Add adds.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n")
	write(filepath.Join(root, ".env"), "DATABASE_PASSWORD="+skeletonCanary+"\n")
	write(filepath.Join(root, ".env.example"), "DATABASE_PASSWORD="+skeletonCanary+"\n")
	write(filepath.Join(root, "deploy.key"), skeletonCanary+"\n")
	write(filepath.Join(root, "id_rsa"), "-----BEGIN RSA PRIVATE KEY-----\n"+skeletonCanary+"\n")
	write(filepath.Join(root, "credentials.json"), `{"secret":"`+skeletonCanary+`"}`)
	write(filepath.Join(root, ".aws", "config"), "aws_secret_access_key = "+skeletonCanary+"\n")
	return root, outside
}

// TestSkeletonRefusesPathsOutsideTheRepository is the regression for the
// skeleton tool reading any file on the machine: it joined a relative path to
// the root without containment and read an absolute one as given, so
// ~/.aws/credentials came back almost verbatim, over HTTP too.
func TestSkeletonRefusesPathsOutsideTheRepository(t *testing.T) {
	parallelTest(t)
	root, outside := skeletonFixture(t)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(outside, "credentials"), filepath.Join(root, "pkg", "notes.go")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
			t.Fatal(err)
		}
	}
	fs := newFullServer(t, nil, withRepoRoot(root))

	refused := []string{
		filepath.Join(outside, "credentials"), // absolute, outside the root
		"../outside/credentials",              // dot-dot
		"pkg/../../outside/credentials",       // dot-dot after a real directory
		`C:\Windows\win.ini`,                  // Windows drive path, on every OS
		"C:/Windows/win.ini",
		`\\server\share\credentials`, // UNC
		"pkg/ok.go\x00../../outside/credentials",
	}
	if runtime.GOOS != "windows" {
		refused = append(refused,
			"pkg/notes.go",        // symlink whose target is outside
			"linkdir/credentials", // a directory link that leaves the root
		)
	}
	for _, p := range refused {
		res := callTool(t, fs.sess, "skeleton", map[string]any{"path": p})
		text := resultText(res)
		if !res.IsError {
			t.Errorf("skeleton(%q) was served:\n%s", p, text)
		}
		if strings.Contains(text, skeletonCanary) {
			t.Errorf("skeleton(%q) leaked file content:\n%s", p, text)
		}
		if strings.Contains(text, root) {
			t.Errorf("skeleton(%q) echoed the server's repository path:\n%s", p, text)
		}
	}
}

// TestSkeletonRefusesSecretBearingFiles: a file inside the repository whose
// identity is a credential is never served, whatever its suffix, and neither
// is a link with an innocent name that points at one.
func TestSkeletonRefusesSecretBearingFiles(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "pkg", "readme.txt")); err != nil {
			t.Fatal(err)
		}
	}
	fs := newFullServer(t, nil, withRepoRoot(root))
	paths := []string{".env", ".env.example", "deploy.key", "id_rsa", "credentials.json", ".aws/config"}
	if runtime.GOOS != "windows" {
		paths = append(paths, "pkg/readme.txt")
	}
	for _, p := range paths {
		res := callTool(t, fs.sess, "skeleton", map[string]any{"path": p})
		text := resultText(res)
		// An alias of outline, which answers a credentials file with a
		// notice instead of an error.
		if !res.IsError && !strings.Contains(text, "[REDACTED:sensitive-file]") {
			t.Errorf("skeleton(%q) served a credentials file:\n%s", p, text)
		}
		if strings.Contains(text, skeletonCanary) {
			t.Errorf("skeleton(%q) leaked a secret:\n%s", p, text)
		}
	}
}

// TestRepoFileRefusesStateDirectories: GraphLume's own state (.graphlume/,
// where the docs put the audit log, a map of what others are working on) and
// git's (.git/, which can hold credentials in config) are inside the
// repository but are not its files. skeleton and outline served the audit
// log verbatim, other sessions' ids and task text included.
func TestRepoFileRefusesStateDirectories(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	for _, d := range []string{".graphlume", ".git", filepath.Join("vendor", "dep", ".git")} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	audit := `{"session":"sess-abc","token_name":"alice-laptop","tool":"context","arguments":{"task":"` + skeletonCanary + `"}}` + "\n"
	for p, body := range map[string]string{
		".graphlume/audit.jsonl": audit,
		".git/config":            "[remote \"origin\"]\n\turl = https://u:" + skeletonCanary + "@example.com/r.git\n",
		"vendor/dep/.git/config": "[core]\n# " + skeletonCanary + "\n",
		".graphlume/config.toml": "# " + skeletonCanary + "\n",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{".graphlume/audit.jsonl", ".git/config", "vendor/dep/.git/config", ".graphlume/config.toml",
		"./.graphlume/audit.jsonl", "pkg/../.graphlume/audit.jsonl", filepath.Join(root, ".graphlume", "audit.jsonl")}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(root, ".graphlume", "audit.jsonl"), filepath.Join(root, "pkg", "log.txt")); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, "pkg/log.txt")
	}
	fs := newFullServer(t, nil, withRepoRoot(root))
	for _, tool := range []string{"skeleton", "outline"} {
		for _, p := range paths {
			res := callTool(t, fs.sess, tool, map[string]any{"path": p})
			text := resultText(res)
			if !res.IsError {
				t.Errorf("%s(%q) was served:\n%s", tool, p, text)
			}
			for _, leak := range []string{skeletonCanary, "sess-abc", "alice-laptop"} {
				if strings.Contains(text, leak) {
					t.Errorf("%s(%q) leaked %q:\n%s", tool, p, leak, text)
				}
			}
		}
	}
	// A file merely named like one is still served.
	if res := callTool(t, fs.sess, "skeleton", map[string]any{"path": "pkg/ok.go"}); res.IsError {
		t.Fatalf("pkg/ok.go was refused:\n%s", resultText(res))
	}
}

// TestSkeletonCapsTheFileSize: a file larger than index.max_file_bytes is
// refused rather than read whole into memory and answered.
func TestSkeletonCapsTheFileSize(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	big := "package pkg\n\n" + strings.Repeat("// padding line for the size cap\n", 200)
	if err := os.WriteFile(filepath.Join(root, "pkg", "big.go"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := newFullServer(t, nil, withRepoRoot(root), func(d *Deps) { d.Config.MaxFileBytes = 1024 })
	res := callTool(t, fs.sess, "skeleton", map[string]any{"path": "pkg/big.go"})
	if !res.IsError {
		t.Fatalf("a file over the size cap was served:\n%s", resultText(res))
	}
	if !strings.Contains(resultText(res), "limit") {
		t.Errorf("the refusal should name the size limit:\n%s", resultText(res))
	}
}

// TestSkeletonServesFilesInsideTheRepository: containment must not break the
// tool. A relative path works, and so does an absolute path inside the root,
// which an agent echoing back a path the index reported may send.
func TestSkeletonServesFilesInsideTheRepository(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, nil, withRepoRoot(root), withProfile(config.MCPFull))
	for _, p := range []string{"pkg/ok.go", "./pkg/ok.go", filepath.Join(root, "pkg", "ok.go")} {
		res := callTool(t, fs.sess, "skeleton", map[string]any{"path": p})
		text := resultText(res)
		if res.IsError {
			t.Errorf("skeleton(%q) refused a file inside the repository:\n%s", p, text)
			continue
		}
		if !strings.Contains(text, "func Add") {
			t.Errorf("skeleton(%q) lost the signature:\n%s", p, text)
		}
	}
}
