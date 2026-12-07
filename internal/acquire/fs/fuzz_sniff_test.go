package fs

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/langdetect"
)

// asciiUpper upper-cases the ASCII letters of b and nothing else.
func asciiUpper(b []byte) []byte {
	out := bytes.Clone(b)
	for i, c := range out {
		if c >= 'a' && c <= 'z' {
			out[i] = c - 'a' + 'A'
		}
	}
	return out
}

// FuzzSniff writes arbitrary bytes to a file and asks every reader of a
// file's head what it is. They must agree, because the walk, the hasher and
// a caller holding the bytes (IsBinaryHead) decide the same file: binary
// when a NUL is in the first binarySniffLen bytes, never otherwise. The
// detection head is the file's first langdetect.HeadBytes bytes. A .sql
// file's head is data exactly when headIsRows says so of those bytes.
func FuzzSniff(f *testing.F) {
	rows := strings.Repeat("INSERT INTO t VALUES (1);\n", 25)
	for _, s := range []string{
		"", "\x00", "package main\n", rows, "CREATE TABLE t (x);\n" + rows,
		"COPY t (a) FROM stdin;\n" + strings.Repeat("1\t2\n", 30) + "\\.\n",
		strings.Repeat("a", 7999) + "\x00", strings.Repeat("a", 8000) + "\x00",
		"insert into t values\n" + strings.Repeat("(1),\n", 30),
		"\xef\xbb\xbfINSERT x\r\n",
	} {
		f.Add([]byte(s))
	}
	dir := f.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = root.Close() })
	const name = "dump.sql"
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
		want := bytes.IndexByte(data[:min(len(data), binarySniffLen)], 0) >= 0
		if got := IsBinaryHead(data); got != want {
			t.Fatalf("IsBinaryHead = %v, want %v", got, want)
		}
		if got := headIsBinary(root, name); got != want {
			t.Fatalf("headIsBinary = %v, want %v", got, want)
		}
		var head []byte
		got, err := sniffFileHead(root, name, &head)
		if err != nil || got != want {
			t.Fatalf("sniffFileHead = %v, %v; want %v", got, err, want)
		}
		wantHead := data[:min(len(data), langdetect.HeadBytes)]
		if !want && !bytes.Equal(head, wantHead) {
			t.Fatalf("sniffFileHead head is %d bytes, want the first %d", len(head), len(wantHead))
		}
		var hashHead []byte
		sum, got, err := hashFileHead(root, name, 1<<20, &hashHead)
		if err != nil || got != want || (sum == "") != want {
			t.Fatalf("hashFileHead = %q, %v, %v; want binary %v", sum, got, err, want)
		}
		if !want && !bytes.Equal(hashHead, wantHead) {
			t.Fatalf("hashFileHead head is %d bytes, want the first %d", len(hashHead), len(wantHead))
		}

		sniff := data[:min(len(data), binarySniffLen)]
		isRows := headIsRows(sniff)
		if got := sqlHeadIsData(root, name); got != isRows {
			t.Fatalf("sqlHeadIsData = %v, headIsRows = %v", got, isRows)
		}
	})
}

// FuzzHeadIsRows is the in-memory half of FuzzSniff, which a slow file
// system makes slow: the binary test agrees with its definition, and
// headIsRows reads keywords without regard to ASCII case or CRLF line ends.
func FuzzHeadIsRows(f *testing.F) {
	rows := strings.Repeat("INSERT INTO t VALUES (1);\n", 25)
	for _, s := range []string{
		"", "\x00", rows, "CREATE TABLE t (x);\n" + rows, "insert into t values\n" + strings.Repeat("(1),\n", 30),
		"COPY t (a) FROM stdin;\n" + strings.Repeat("1\t2\n", 30) + "\\.\n", "replace into x\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		want := bytes.IndexByte(data[:min(len(data), binarySniffLen)], 0) >= 0
		if got := IsBinaryHead(data); got != want {
			t.Fatalf("IsBinaryHead = %v, want %v", got, want)
		}
		isRows := headIsRows(data)
		if got := headIsRows(asciiUpper(data)); got != isRows {
			t.Fatalf("headIsRows changed with ASCII case: %v then %v", isRows, got)
		}
		if got := headIsRows(bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))); !bytes.Contains(data, []byte("\r")) && got != isRows {
			t.Fatalf("headIsRows changed with CRLF line ends: %v then %v", isRows, got)
		}
	})
}

// FuzzParseIgnoreFileLineEnds: an ignore file saved with CRLF line ends
// holds the same rules as the one saved with LF, as git reads it.
func FuzzParseIgnoreFileLineEnds(f *testing.F) {
	for _, s := range []string{
		"*.log\n!keep.log\n", "build/\n", "a\\ \\ \n", "# c\n\n/x/**\n", "a \nb\t\n", "\\#x\n\\!y\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 8192 || strings.Contains(body, "\r") {
			t.Skip()
		}
		lf := parseIgnoreFile([]byte(body), "src")
		crlf := parseIgnoreFile([]byte(strings.ReplaceAll(body, "\n", "\r\n")), "src")
		if !reflect.DeepEqual(lf, crlf) {
			t.Fatalf("CRLF changed the rules of %q:\nLF   %+v\nCRLF %+v", body, lf, crlf)
		}
	})
}
