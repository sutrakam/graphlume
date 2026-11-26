package dx

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testAllowed = map[string]int64{"index.db": 1 << 20, "manifest.json": 4096}

type tarEntry struct {
	name     string
	data     []byte
	typeflag byte
	size     int64 // declared size when not len(data); -1 means len(data)
	link     string
}

func reg(name string, data []byte) tarEntry {
	return tarEntry{name: name, data: data, typeflag: tar.TypeReg, size: -1}
}

func buildTarGz(t testing.TB, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		size := e.size
		if size < 0 {
			size = int64(len(e.data))
		}
		if e.typeflag != tar.TypeReg {
			size = 0
		}
		hdr := &tar.Header{Name: e.name, Typeflag: e.typeflag, Mode: 0o600, Size: size, Linkname: e.link}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.typeflag == tar.TypeReg {
			if _, err := tw.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func validEntries() []tarEntry {
	return []tarEntry{reg("index.db", []byte("SQLite format 3\x00payload")), reg("manifest.json", []byte(`{"format":"x"}`))}
}

// TestPackSnapshotRoundTrips: what PackSnapshot writes, ExtractSnapshot reads
// back byte for byte, and the checksum file it writes verifies the archive.
func TestPackSnapshotRoundTrips(t *testing.T) {
	src := t.TempDir()
	db := bytes.Repeat([]byte("SQLite format 3\x00"), 4096)
	mf := []byte(`{"format":"graphlume-index-artifact/v1"}`)
	if err := os.WriteFile(filepath.Join(src, "index.db"), db, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "manifest.json"), mf, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "nested", "snap.tar.gz")
	sum, err := PackSnapshot(src, []string{"index.db", "manifest.json"}, out)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("the snapshot is readable by others: %v", fi.Mode().Perm())
	}
	if di, err := os.Stat(filepath.Dir(out)); err != nil || di.Mode().Perm()&0o007 != 0 {
		t.Errorf("the snapshot directory is open to others: %v %v", di.Mode().Perm(), err)
	}
	got, err := ReadChecksumFile(out + ChecksumSuffix)
	if err != nil || got != sum {
		t.Fatalf("checksum file = %q, %v; want %q", got, err, sum)
	}
	if err := VerifySnapshotChecksum(out, sum); err != nil {
		t.Fatal(err)
	}
	if err := VerifySnapshotChecksum(out, strings.ToUpper(sum)); err != nil {
		t.Errorf("an upper-case checksum should verify: %v", err)
	}

	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	dst := t.TempDir()
	if err := ExtractSnapshot(f, dst, map[string]int64{"index.db": 1 << 20, "manifest.json": 4096}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{"index.db": db, "manifest.json": mf} {
		have, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil || !bytes.Equal(have, want) {
			t.Errorf("%s did not round-trip (%v)", name, err)
		}
	}
}

// TestSnapshotChecksumIsMandatory: an archive nobody vouched for is not
// unpacked, and a mismatch is refused before decompression.
func TestSnapshotChecksumIsMandatory(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(p, buildTarGz(t, validEntries()...), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"", "  ", "abc", strings.Repeat("0", 64), strings.Repeat("g", 64)} {
		if err := VerifySnapshotChecksum(p, want); !errors.Is(err, ErrSnapshotChecksum) {
			t.Errorf("VerifySnapshotChecksum(%q) = %v, want ErrSnapshotChecksum", want, err)
		}
	}
	bad := filepath.Join(t.TempDir(), "x.sha256")
	for _, body := range []string{"", "not-a-sum  a.tar.gz\n", strings.Repeat("z", 64) + "\n"} {
		if err := os.WriteFile(bad, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadChecksumFile(bad); err == nil {
			t.Errorf("ReadChecksumFile accepted %q", body)
		}
	}
}

// TestExtractSnapshotRefusesHostileArchives: every escape and bomb is refused,
// and nothing is ever written outside the extraction directory.
func TestExtractSnapshotRefusesHostileArchives(t *testing.T) {
	big := bytes.Repeat([]byte{0}, 2<<20) // compresses to a few KiB
	cases := map[string][]byte{
		"not gzip":       []byte("not a gzip file at all"),
		"truncated":      buildTarGz(t, validEntries()...)[:40],
		"dot-dot":        buildTarGz(t, reg("../index.db", []byte("x")), reg("manifest.json", []byte("{}"))),
		"absolute":       buildTarGz(t, reg("/tmp/index.db", []byte("x")), reg("manifest.json", []byte("{}"))),
		"nested":         buildTarGz(t, reg("a/index.db", []byte("x")), reg("manifest.json", []byte("{}"))),
		"dot-slash":      buildTarGz(t, reg("./index.db", []byte("x")), reg("manifest.json", []byte("{}"))),
		"extra entry":    buildTarGz(t, append(validEntries(), reg("evil.sh", []byte("x")))...),
		"duplicate":      buildTarGz(t, append(validEntries(), reg("index.db", []byte("y")))...),
		"missing":        buildTarGz(t, reg("index.db", []byte("x"))),
		"empty":          buildTarGz(t),
		"symlink":        buildTarGz(t, tarEntry{name: "index.db", typeflag: tar.TypeSymlink, link: "/etc/passwd", size: -1}, reg("manifest.json", []byte("{}"))),
		"hardlink":       buildTarGz(t, tarEntry{name: "index.db", typeflag: tar.TypeLink, link: "manifest.json", size: -1}, reg("manifest.json", []byte("{}"))),
		"directory":      buildTarGz(t, tarEntry{name: "index.db", typeflag: tar.TypeDir, size: -1}, reg("manifest.json", []byte("{}"))),
		"gzip bomb":      buildTarGz(t, reg("index.db", big), reg("manifest.json", []byte("{}"))),
		"manifest bomb":  buildTarGz(t, reg("index.db", []byte("x")), reg("manifest.json", bytes.Repeat([]byte(" "), 8192))),
		"windows drive":  buildTarGz(t, reg(`C:\index.db`, []byte("x")), reg("manifest.json", []byte("{}"))),
		"trailing bytes": trailingGarbage(t),
	}
	for name, archive := range cases {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			dst := filepath.Join(base, "x")
			if err := os.Mkdir(dst, 0o700); err != nil {
				t.Fatal(err)
			}
			err := ExtractSnapshot(bytes.NewReader(archive), dst, testAllowed)
			if err == nil {
				t.Fatal("a hostile archive was accepted")
			}
			assertOnlyInside(t, base, dst)
			if fi, err := os.Stat(filepath.Join(dst, "index.db")); err == nil && fi.Size() > testAllowed["index.db"]+1 {
				t.Errorf("wrote %d bytes past a %d-byte cap", fi.Size(), testAllowed["index.db"])
			}
		})
	}
}

// trailingGarbage is a valid archive with non-zero data after the tar's end
// inside the same gzip stream.
func trailingGarbage(t *testing.T) []byte {
	t.Helper()
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	for _, e := range validEntries() {
		_ = tw.WriteHeader(&tar.Header{Name: e.name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(e.data))})
		_, _ = tw.Write(e.data)
	}
	_ = tw.Close()
	tarBuf.WriteString("#!/bin/sh\necho appended\n")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write(tarBuf.Bytes())
	_ = gz.Close()
	return buf.Bytes()
}

// assertOnlyInside fails if anything exists under base other than dst and
// the files in it.
func assertOnlyInside(t testing.TB, base, dst string) {
	t.Helper()
	_ = filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			t.Errorf("walk %s: %v", p, err)
			return nil
		}
		if p == base || p == dst {
			return nil
		}
		if filepath.Dir(p) != dst {
			t.Errorf("extraction wrote outside its directory: %s", p)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("extraction created a symlink: %s", p)
		}
		return nil
	})
}

// FuzzExtractSnapshot: whatever the archive, extraction never panics, never
// writes outside its directory or past a cap, and writes only allowed names.
func FuzzExtractSnapshot(f *testing.F) {
	f.Add(buildTarGz(f, validEntries()...))
	f.Add(buildTarGz(f, reg("../index.db", []byte("x")), reg("manifest.json", []byte("{}"))))
	f.Add(buildTarGz(f, tarEntry{name: "index.db", typeflag: tar.TypeSymlink, link: "/etc/passwd", size: -1}))
	f.Add(buildTarGz(f, reg("index.db", bytes.Repeat([]byte{0}, 64<<10))))
	f.Add([]byte{0x1f, 0x8b, 0x08, 0x00})
	f.Add([]byte{})
	allowed := map[string]int64{"index.db": 32 << 10, "manifest.json": 1024}
	f.Fuzz(func(t *testing.T, data []byte) {
		base := t.TempDir()
		dst := filepath.Join(base, "x")
		if err := os.Mkdir(dst, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = ExtractSnapshot(bytes.NewReader(data), dst, allowed)
		assertOnlyInside(t, base, dst)
		entries, _ := os.ReadDir(dst)
		for _, e := range entries {
			limit, ok := allowed[e.Name()]
			if !ok {
				t.Fatalf("wrote a name that was not allowed: %q", e.Name())
			}
			if fi, err := e.Info(); err == nil && fi.Size() > limit+1 {
				t.Fatalf("%s is %d bytes, past its %d-byte cap", e.Name(), fi.Size(), limit)
			}
		}
	})
}

// An archive missing every expected file is refused with the same message
// every time, naming the missing files in order.
func TestExtractSnapshotNamesMissingFilesInOrder(t *testing.T) {
	allowed := map[string]int64{"index.db": 1 << 20, "manifest.json": 4096, "a.txt": 10}
	for i := 0; i < 20; i++ {
		err := ExtractSnapshot(bytes.NewReader(buildTarGz(t)), t.TempDir(), allowed)
		if err == nil || !strings.HasSuffix(err.Error(), "it has no a.txt and no index.db and no manifest.json") {
			t.Fatalf("run %d: %v", i, err)
		}
	}
}
