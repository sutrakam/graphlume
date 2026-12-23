package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type entry struct {
	name string
	body string
	typ  byte
	link string
	mode int64
}

func tgz(t *testing.T, es []entry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: mode, Size: int64(len(e.body)), Linkname: e.link}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	p := filepath.Join(t.TempDir(), "a.tgz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func stripPackage(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "package/")
	return rest, ok
}

func TestExtractTarGzStripsAndWrites(t *testing.T) {
	src := tgz(t, []entry{
		{name: "package/package.json", body: `{"name":"x"}`},
		{name: "package/dist/main.js", body: "console.log(1)", mode: 0o755},
	})
	dst := t.TempDir()
	got, err := ExtractTarGz(src, dst, Options{Select: stripPackage})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("extracted %v", got)
	}
	b, err := os.ReadFile(filepath.Join(dst, "dist", "main.js"))
	if err != nil || string(b) != "console.log(1)" {
		t.Fatalf("main.js = %q, %v", b, err)
	}
}

func TestExtractTarGzRefusesHostileEntries(t *testing.T) {
	for name, es := range map[string][]entry{
		"dotdot":   {{name: "package/../../evil", body: "x"}},
		"absolute": {{name: "/etc/evil", body: "x"}},
		"symlink":  {{name: "package/link", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"hardlink": {{name: "package/hl", typ: tar.TypeLink, link: "package/x"}},
		"device":   {{name: "package/dev", typ: tar.TypeChar}},
	} {
		t.Run(name, func(t *testing.T) {
			dst := t.TempDir()
			_, err := ExtractTarGz(tgz(t, es), dst, Options{Select: func(n string) (string, bool) { return n, true }})
			if err == nil {
				t.Fatal("hostile entry accepted")
			}
			ents, _ := os.ReadDir(dst)
			if len(ents) != 0 {
				t.Fatalf("partial output left: %v", ents)
			}
		})
	}
}

func TestExtractTarGzHonoursLimits(t *testing.T) {
	src := tgz(t, []entry{{name: "a", body: strings.Repeat("x", 100)}})
	if _, err := ExtractTarGz(src, t.TempDir(), Options{MaxFileBytes: 10}); err == nil {
		t.Fatal("over-size file accepted")
	}
	src = tgz(t, []entry{{name: "a", body: "1"}, {name: "b", body: "2"}, {name: "c", body: "3"}})
	if _, err := ExtractTarGz(src, t.TempDir(), Options{MaxEntries: 2}); err == nil {
		t.Fatal("too many entries accepted")
	}
}

func TestExtractTarGzSelectSkips(t *testing.T) {
	src := tgz(t, []entry{{name: "node-v24/bin/node", body: "ELF"}, {name: "node-v24/include/x.h", body: "h"}})
	dst := t.TempDir()
	got, err := ExtractTarGz(src, dst, Options{Select: func(n string) (string, bool) {
		if strings.HasSuffix(n, "/bin/node") {
			return "bin/node", true
		}
		return "", false
	}})
	if err != nil || len(got) != 1 || got[0] != "bin/node" {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "include")); !os.IsNotExist(err) {
		t.Fatal("unselected entry written")
	}
}

// A Node release ships bin/corepack, bin/npm and bin/npx as symlinks. An
// entry Select does not keep is never written, so its type does not matter;
// a link Select keeps is still refused.
func TestExtractTarGzSkipsUnselectedLinks(t *testing.T) {
	src := tgz(t, []entry{
		{name: "node-v24/bin/node", body: "ELF", mode: 0o755},
		{name: "node-v24/bin/corepack", typ: tar.TypeSymlink, link: "../lib/node_modules/corepack/dist/corepack.js"},
		{name: "node-v24/bin/hl", typ: tar.TypeLink, link: "node-v24/bin/node"},
	})
	onlyNode := func(n string) (string, bool) {
		if strings.HasSuffix(n, "/bin/node") {
			return "bin/node", true
		}
		return "", false
	}
	got, err := ExtractTarGz(src, t.TempDir(), Options{Select: onlyNode})
	if err != nil || len(got) != 1 || got[0] != "bin/node" {
		t.Fatalf("got %v, %v", got, err)
	}
	keepAll := func(n string) (string, bool) { return n, true }
	if _, err := ExtractTarGz(src, t.TempDir(), Options{Select: keepAll}); err == nil {
		t.Fatal("a selected symlink was accepted")
	}
	bad := tgz(t, []entry{{name: "../evil", typ: tar.TypeSymlink, link: "/etc/passwd"}})
	if _, err := ExtractTarGz(bad, t.TempDir(), Options{Select: onlyNode}); err == nil {
		t.Fatal("an unsafe link name was accepted because Select skipped it")
	}
}

func TestExtractZipRefusesDotDot(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../evil.txt")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	p := filepath.Join(t.TempDir(), "a.zip")
	_ = os.WriteFile(p, buf.Bytes(), 0o600)
	if _, err := ExtractZip(p, t.TempDir(), Options{}); err == nil {
		t.Fatal("zip slip accepted")
	}
}

func TestExtractZipWrites(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("node-v24-win-x64/node.exe")
	_, _ = w.Write([]byte("MZ"))
	_ = zw.Close()
	p := filepath.Join(t.TempDir(), "a.zip")
	_ = os.WriteFile(p, buf.Bytes(), 0o600)
	dst := t.TempDir()
	got, err := ExtractZip(p, dst, Options{Select: func(n string) (string, bool) {
		return "bin/node.exe", strings.HasSuffix(n, "/node.exe")
	}})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "bin", "node.exe")); string(b) != "MZ" {
		t.Fatalf("node.exe = %q", b)
	}
}

func gzFile(t *testing.T, body []byte) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write(body)
	_ = gz.Close()
	p := filepath.Join(t.TempDir(), "a.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractGzWritesOneExecutable(t *testing.T) {
	const body = "#!/bin/sh\necho ra\n"
	dest := t.TempDir()
	got, err := ExtractGz(gzFile(t, []byte(body)), dest, "bin/rust-analyzer", 0o755, Options{})
	if err != nil || len(got) != 1 || got[0] != "bin/rust-analyzer" {
		t.Fatalf("ExtractGz = %v, %v", got, err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "bin", "rust-analyzer"))
	if err != nil || string(b) != body {
		t.Fatalf("content = %q, %v", b, err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(filepath.Join(dest, "bin", "rust-analyzer")); fi.Mode()&0o111 == 0 {
			t.Errorf("mode = %v, want executable", fi.Mode())
		}
	}
}

func TestExtractGzRefusesAnUnsafeName(t *testing.T) {
	for _, name := range []string{"../x", "/etc/x", "a/../../x"} {
		if _, err := ExtractGz(gzFile(t, []byte("x")), t.TempDir(), name, 0o755, Options{}); !errors.Is(err, ErrUnsafe) {
			t.Errorf("%q: err = %v, want ErrUnsafe", name, err)
		}
	}
}

func TestExtractGzHonoursTheFileLimit(t *testing.T) {
	dest := t.TempDir()
	_, err := ExtractGz(gzFile(t, bytes.Repeat([]byte("a"), 2048)), dest, "bin/x", 0o755, Options{MaxFileBytes: 1024})
	if !errors.Is(err, ErrUnsafe) {
		t.Fatalf("err = %v, want ErrUnsafe", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "bin", "x")); !os.IsNotExist(err) {
		t.Errorf("an oversize file was left behind: %v", err)
	}
}

func TestExtractGzLeavesNothingOnATruncatedStream(t *testing.T) {
	src := gzFile(t, bytes.Repeat([]byte("abcdefgh"), 4096))
	raw, _ := os.ReadFile(src)
	_ = os.WriteFile(src, raw[:len(raw)/2], 0o600)
	dest := t.TempDir()
	if _, err := ExtractGz(src, dest, "bin/x", 0o755, Options{}); err == nil {
		t.Fatal("a truncated stream extracted without error")
	}
	if _, err := os.Stat(filepath.Join(dest, "bin", "x")); !os.IsNotExist(err) {
		t.Errorf("a partial file was left behind: %v", err)
	}
}

func TestExtractGzRefusesInputThatIsNotGzip(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.gz")
	_ = os.WriteFile(src, []byte("not gzip"), 0o600)
	if _, err := ExtractGz(src, t.TempDir(), "bin/x", 0o755, Options{}); err == nil {
		t.Fatal("non-gzip input extracted without error")
	}
}

func TestExtractTarGzLeavesNothingWhenTheTotalTrips(t *testing.T) {
	src := tgz(t, []entry{{name: "a", body: "12345"}, {name: "b", body: "67890"}})
	dest := t.TempDir()
	if _, err := ExtractTarGz(src, dest, Options{MaxTotalBytes: 8}); err == nil {
		t.Fatal("an archive past MaxTotalBytes extracted")
	}
	ents, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		t.Errorf("%s was left behind", e.Name())
	}
}
