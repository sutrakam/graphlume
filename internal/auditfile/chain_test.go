package auditfile

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var chainTestKey = []byte("chain-test-key-0123456789abcdef")

// writeChained writes n JSON lines to a chained log that rotates every few
// lines, half of them one at a time and half as batches, and returns the
// log's path.
func writeChained(t *testing.T, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	opts := Options{MaxBytes: 600, Chain: true, ChainKey: chainTestKey}
	opts.now = func() time.Time { at = at.Add(time.Second); return at }
	w, err := Open(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		line := []byte(fmt.Sprintf(`{"time":"2026-12-01T09:00:00Z","tool":"search","n":%d}`+"\n", i))
		if i%2 == 0 {
			_, err = w.Write(line)
		} else {
			_, err = w.WriteBatch(line)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func verifyT(t *testing.T, path string, key []byte) VerifyReport {
	t.Helper()
	rep, err := Verify(path, key)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// linesOf returns the file's lines without their newlines.
func linesOf(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func writeLines(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAuditChainVerifies(t *testing.T) {
	path := writeChained(t, 30)
	w := &Writer{path: path}
	if len(w.backups()) < 3 {
		t.Fatalf("want at least three rotated files, got %d", len(w.backups()))
	}
	for _, l := range linesOf(t, path) {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("line %q is not JSON: %v", l, err)
		}
		if m["chain_v"] != float64(1) || m["prev"] == nil {
			t.Fatalf("line %q carries no chain link", l)
		}
	}
	rep := verifyT(t, path, chainTestKey)
	if rep.Status() != ChainOK || len(rep.Problems) != 0 {
		t.Fatalf("status %s, problems %+v", rep.Status(), rep.Problems)
	}
	if rep.Chained != 30+len(w.backups()) {
		t.Errorf("chained lines = %d, want 30 plus a seal per rotated file", rep.Chained)
	}
	if rep.SealsChecked != len(w.backups()) {
		t.Errorf("seals checked = %d, want %d", rep.SealsChecked, len(w.backups()))
	}
	// Another key: every seal fails its signature, and so does the head file.
	bad := verifyT(t, path, []byte("another key"))
	if bad.Status() != ChainBroken || len(bad.Problems) != len(w.backups())+1 {
		t.Errorf("with another key: status %s, problems %+v", bad.Status(), bad.Problems)
	}
	// No key: the chain still verifies, the seals' signatures are not checked.
	if nokey := verifyT(t, path, nil); nokey.Status() != ChainOK || nokey.SealsChecked != 0 {
		t.Errorf("without a key: status %s, seals checked %d", nokey.Status(), nokey.SealsChecked)
	}
}

func TestAuditEditedLineDetected(t *testing.T) {
	path := writeChained(t, 31)
	lines := linesOf(t, path)
	if len(lines) < 3 {
		t.Fatalf("live log has %d lines, want at least 3", len(lines))
	}
	lines[1] = strings.Replace(lines[1], `"tool":"search"`, `"tool":"symbol"`, 1)
	writeLines(t, path, lines)
	rep := verifyT(t, path, chainTestKey)
	if rep.Status() != ChainBroken || len(rep.Problems) != 1 {
		t.Fatalf("status %s, problems %+v", rep.Status(), rep.Problems)
	}
	if p := rep.Problems[0]; p.File != "audit.jsonl" || p.Line != 3 {
		t.Errorf("problem at %s:%d, want audit.jsonl:3 (the line after the edit)", p.File, p.Line)
	}

	// An edit inside a rotated file also breaks its seal's file hash.
	path = writeChained(t, 30)
	first := (&Writer{path: path}).backups()[0].path
	lines = linesOf(t, first)
	lines[0] = strings.Replace(lines[0], `"n":0`, `"n":9`, 1)
	writeLines(t, first, lines)
	rep = verifyT(t, path, chainTestKey)
	if rep.Status() != ChainBroken {
		t.Fatalf("an edit in a rotated file: status %s", rep.Status())
	}
	if p := rep.Problems[0]; p.File != filepath.Base(first) || p.Line != 2 {
		t.Errorf("first problem at %s:%d, want %s:2", p.File, p.Line, filepath.Base(first))
	}

	// Re-hashing every later link and seal after the edit and dropping the
	// seals' signatures does not get past a verifier that has the key.
	path = writeChained(t, 30)
	w := &Writer{path: path}
	files := []string{}
	for _, b := range w.backups() {
		files = append(files, b.path)
	}
	files = append(files, path)
	lines = linesOf(t, files[0])
	lines[0] = strings.Replace(lines[0], `"n":0`, `"n":9`, 1)
	writeLines(t, files[0], lines)
	rechainUnsigned(t, files)
	if rep = verifyT(t, path, nil); rep.Status() != ChainOK || rep.UnsignedSeals == 0 {
		t.Fatalf("re-hashed chain without a key: status %s, unsigned seals %d, problems %+v", rep.Status(), rep.UnsignedSeals, rep.Problems)
	}
	if rep = verifyT(t, path, chainTestKey); rep.Status() != ChainBroken {
		t.Fatalf("re-hashed chain with unsigned seals, verified with the key: status %s", rep.Status())
	}
}

var (
	prevRe = regexp.MustCompile(`"prev":"[0-9a-f]*"`)
	hashRe = regexp.MustCompile(`"file_sha256":"[0-9a-f]*"`)
	sigRe  = regexp.MustCompile(`,"sig":"[^"]*"`)
)

// rechainUnsigned rewrites every link and seal hash of the files (oldest
// first) to match their contents as they are, and drops the seals' signatures:
// what someone without the key can do after editing a line. The head file is
// rewritten to the new last line, unsigned, too.
func rechainUnsigned(t *testing.T, files []string) {
	t.Helper()
	last := ""
	for _, f := range files {
		lines := linesOf(t, f)
		var body strings.Builder
		for i, l := range lines {
			if i > 0 || last != "" {
				l = prevRe.ReplaceAllLiteralString(l, `"prev":"`+last+`"`)
			}
			if strings.Contains(l, `"event":"`+SealEvent+`"`) {
				l = hashRe.ReplaceAllLiteralString(l, `"file_sha256":"`+fmt.Sprintf("%x", sha256.Sum256([]byte(body.String())))+`"`)
				l = sigRe.ReplaceAllLiteralString(l, "")
			}
			lines[i] = l
			last = lineHash([]byte(l))
			body.WriteString(l + "\n")
		}
		writeLines(t, f, lines)
	}
	live := files[len(files)-1]
	if err := os.WriteFile(live+headSuffix, []byte(`{"chain_v":1,"last":"`+last+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAuditDeletedLineDetected(t *testing.T) {
	path := writeChained(t, 31)
	lines := linesOf(t, path)
	if len(lines) < 3 {
		t.Fatalf("live log has %d lines, want at least 3", len(lines))
	}
	writeLines(t, path, append(lines[:1:1], lines[2:]...))
	rep := verifyT(t, path, chainTestKey)
	if rep.Status() != ChainBroken || len(rep.Problems) != 1 {
		t.Fatalf("status %s, problems %+v", rep.Status(), rep.Problems)
	}
	if p := rep.Problems[0]; p.File != "audit.jsonl" || p.Line != 2 {
		t.Errorf("problem at %s:%d, want audit.jsonl:2", p.File, p.Line)
	}
}

func TestAuditVerifyMissingRotatedFile(t *testing.T) {
	path := writeChained(t, 30)
	bs := (&Writer{path: path}).backups()
	if len(bs) < 3 {
		t.Fatalf("want at least three rotated files, got %d", len(bs))
	}
	gone := filepath.Base(bs[1].path)
	if err := os.Remove(bs[1].path); err != nil {
		t.Fatal(err)
	}
	rep := verifyT(t, path, chainTestKey)
	if rep.Status() != ChainBroken || len(rep.Problems) != 1 {
		t.Fatalf("status %s, problems %+v", rep.Status(), rep.Problems)
	}
	p := rep.Problems[0]
	if p.Missing != gone || p.File != filepath.Base(bs[2].path) || p.Line != 1 {
		t.Errorf("problem %+v, want %s missing, the chain breaking at %s:1", p, gone, filepath.Base(bs[2].path))
	}
	if !strings.Contains(p.Message, gone) {
		t.Errorf("message %q does not name the missing file", p.Message)
	}

	// The oldest file removed (retention): the chain starts later, which is
	// reported but is not a break.
	path = writeChained(t, 30)
	bs = (&Writer{path: path}).backups()
	if err := os.Remove(bs[0].path); err != nil {
		t.Fatal(err)
	}
	rep = verifyT(t, path, chainTestKey)
	if rep.Status() != ChainOK || rep.StartsAfter != filepath.Base(bs[0].path) {
		t.Errorf("oldest removed: status %s, starts after %q, problems %+v", rep.Status(), rep.StartsAfter, rep.Problems)
	}
}

func TestUnchainedOldLogReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	old := []string{`{"tool":"search","n":1}`, `{"tool":"search","n":2}`}
	writeLines(t, path, old)
	rep := verifyT(t, path, chainTestKey)
	if rep.Status() != ChainUnchained || len(rep.Problems) != 0 || rep.Unchained != 2 {
		t.Fatalf("an old log: status %s, unchained %d, problems %+v", rep.Status(), rep.Unchained, rep.Problems)
	}

	// The chain starts on the first new line; the old lines stay unchained,
	// not tampered.
	w, err := Open(path, Options{Chain: true, ChainKey: chainTestKey})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := w.Write([]byte(`{"tool":"symbol"}` + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	rep = verifyT(t, path, chainTestKey)
	if rep.Status() != ChainOK || rep.Unchained != 2 || rep.Chained != 3 {
		t.Fatalf("an upgraded log: status %s, unchained %d, chained %d, problems %+v",
			rep.Status(), rep.Unchained, rep.Chained, rep.Problems)
	}

	// A line without a link after the chain began was inserted.
	lines := linesOf(t, path)
	lines = append(lines[:3:3], append([]string{`{"tool":"forged"}`}, lines[3:]...)...)
	writeLines(t, path, lines)
	if rep = verifyT(t, path, chainTestKey); rep.Status() != ChainBroken {
		t.Errorf("an inserted unchained line: status %s", rep.Status())
	}
}

// CLI end-to-end CFG-4: a removed tail of the live log and an unchained line
// written after chained ones both verified as intact.
func TestAuditTruncatedTailDetected(t *testing.T) {
	path := writeChained(t, 31)
	if rep := verifyT(t, path, chainTestKey); rep.Status() != ChainOK || !rep.HeadChecked {
		t.Fatalf("untouched log: status %s, head checked %v, problems %+v", rep.Status(), rep.HeadChecked, rep.Problems)
	}
	lines := linesOf(t, path)
	if len(lines) < 2 {
		t.Fatalf("live log has %d lines, want at least 2", len(lines))
	}
	writeLines(t, path, lines[:len(lines)-1])
	rep := verifyT(t, path, chainTestKey)
	if rep.Status() != ChainBroken {
		t.Fatalf("a removed last line: status %s, want broken", rep.Status())
	}
	if !strings.Contains(fmt.Sprint(rep.Problems), "does not end at the line the writer last wrote") {
		t.Errorf("problems %+v do not name the removed tail", rep.Problems)
	}
}

// Re-measurement regression of CFG-4: with audit.jsonl.head removed, a log
// whose last lines were removed verified as ok, since a missing head file
// was read as a log written before it existed. The chain and the head file
// came together and the writer records the head after every write, so a
// chained log without one is a problem.
func TestAuditTruncatedTailWithoutHeadFileDetected(t *testing.T) {
	path := writeChained(t, 31)
	lines := linesOf(t, path)
	writeLines(t, path, lines[:len(lines)-1])
	if err := os.Remove(path + headSuffix); err != nil {
		t.Fatal(err)
	}
	for _, key := range [][]byte{chainTestKey, nil} {
		rep := verifyT(t, path, key)
		if rep.Status() != ChainBroken || rep.HeadChecked {
			t.Fatalf("truncated log without its head file: status %s, head checked %v, problems %+v", rep.Status(), rep.HeadChecked, rep.Problems)
		}
		if !strings.Contains(fmt.Sprint(rep.Problems), "audit.jsonl.head is missing") {
			t.Errorf("problems %+v do not name the missing head file", rep.Problems)
		}
	}
}

func TestAuditUnchainedLineAfterChainDetected(t *testing.T) {
	path := writeChained(t, 31)
	lines := linesOf(t, path)
	forged := `{"time":"2026-12-01T09:00:00Z","tool":"search","n":999}`
	// Inserted in the middle, and appended at the end with the head moved
	// along (the head only records the last line, so forge it too).
	mid := append(append(append([]string{}, lines[:1]...), forged), lines[1:]...)
	writeLines(t, path, mid)
	rep := verifyT(t, path, chainTestKey)
	if rep.Status() != ChainBroken || !strings.Contains(fmt.Sprint(rep.Problems), "carries no chain link") {
		t.Fatalf("inserted unchained line: status %s, problems %+v", rep.Status(), rep.Problems)
	}
	writeLines(t, path, append(append([]string{}, lines...), forged))
	w := &Writer{path: path}
	if err := w.writeHead(lineHashString(forged)); err != nil {
		t.Fatal(err)
	}
	rep = verifyT(t, path, nil)
	if rep.Status() != ChainBroken || !strings.Contains(fmt.Sprint(rep.Problems), "carries no chain link") {
		t.Fatalf("appended unchained line: status %s, problems %+v", rep.Status(), rep.Problems)
	}
}

func lineHashString(s string) string { return lineHash([]byte(s)) }
