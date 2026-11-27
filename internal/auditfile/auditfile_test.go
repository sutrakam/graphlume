package auditfile

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	acqfs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

func TestLockPathReplacesTheExtension(t *testing.T) {
	dir := t.TempDir()
	for path, want := range map[string]string{
		filepath.Join(dir, "audit.jsonl"): filepath.Join(dir, "audit.lock"),
		filepath.Join(dir, "calls"):       filepath.Join(dir, "calls.lock"),
		filepath.Join(dir, "audit.lock"):  filepath.Join(dir, "audit.lock.lock"),
	} {
		if got := LockPath(path); got != want {
			t.Errorf("LockPath(%s) = %s, want %s", path, got, want)
		}
	}
}

func TestRotatesBeforeALineThatWouldPassMaxBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := Open(path, Options{MaxBytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"aaaa\n", "bbbb\n", "cccc\n"} {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	bs := w.backups()
	if len(bs) != 1 {
		t.Fatalf("backups = %v, want one", bs)
	}
	if got := read(t, bs[0].path); got != "aaaa\nbbbb\n" {
		t.Errorf("rotated file holds %q, want the first two lines", got)
	}
	if got := read(t, path); got != "cccc\n" {
		t.Errorf("current file holds %q, want the third line", got)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{path, bs[0].path} {
			if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("%s is not owner-only: %v %v", p, fi, err)
			}
		}
	}
}

func TestALineLongerThanMaxBytesGetsAFileOfItsOwn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := Open(path, Options{MaxBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"long line one\n", "long line two\n"} {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if bs := w.backups(); len(bs) != 1 || read(t, bs[0].path) != "long line one\n" {
		t.Fatalf("backups = %v", bs)
	}
	if got := read(t, path); got != "long line two\n" {
		t.Errorf("current file holds %q", got)
	}
}

func TestMaxBackupsRemovesTheOldest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	clock := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	w, err := Open(path, Options{MaxBytes: 3, MaxBackups: 2, now: func() time.Time { return clock }})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		clock = clock.Add(time.Minute)
		if _, err := fmt.Fprintf(w, "%d\n", i); err != nil {
			t.Fatal(err)
		}
	}
	bs := w.backups()
	if len(bs) != 2 {
		t.Fatalf("backups = %v, want 2", bs)
	}
	if a, b := read(t, bs[0].path), read(t, bs[1].path); a != "3\n" || b != "4\n" {
		t.Errorf("kept %q and %q, want the two newest rotated lines 3 and 4", a, b)
	}
	if got := read(t, path); got != "5\n" {
		t.Errorf("current file holds %q", got)
	}
}

func TestRetentionRemovesExpiredBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	old := filepath.Join(dir, "audit-"+now.Add(-40*24*time.Hour).Format(backupStamp)+".jsonl")
	recent := filepath.Join(dir, "audit-"+now.Add(-2*24*time.Hour).Format(backupStamp)+".jsonl")
	// Files the log did not write are never touched, whatever their age.
	unrelated := []string{
		filepath.Join(dir, "audit-notes.jsonl"),
		filepath.Join(dir, "other-"+now.Add(-40*24*time.Hour).Format(backupStamp)+".jsonl"),
		filepath.Join(dir, "audit-"+now.Add(-40*24*time.Hour).Format(backupStamp)+".txt"),
	}
	for _, p := range append([]string{old, recent}, unrelated...) {
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Open(path, Options{MaxAge: 30 * 24 * time.Hour, now: func() time.Time { return now }}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the 40-day-old backup survived a 30-day retention: %v", err)
	}
	for _, p := range append([]string{recent}, unrelated...) {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", filepath.Base(p), err)
		}
	}
}

func TestNoLimitsKeepsEveryBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := Open(path, Options{MaxBytes: 2})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := w.Write([]byte("x\n")); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(w.backups()); n != 5 {
		t.Errorf("%d backups, want all 5", n)
	}
}

func TestLockTimeoutDropsTheLineAndCounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := Open(path, Options{LockWait: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	held, err := acqfs.TryLock(LockPath(path))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	n, err := w.Write([]byte("dropped\n"))
	waited := time.Since(start)
	if !errors.Is(err, ErrLockTimeout) || n != 0 {
		t.Fatalf("Write under a held lock = %d, %v; want 0, ErrLockTimeout", n, err)
	}
	if waited < 30*time.Millisecond {
		t.Errorf("gave up after %v, before LockWait", waited)
	}
	if got := w.Dropped(); got != 1 {
		t.Errorf("Dropped = %d, want 1", got)
	}
	if err := held.Unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("kept\n")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != "kept\n" {
		t.Errorf("log holds %q, want only the line written after the lock was free", got)
	}
	if got := w.Dropped(); got != 1 {
		t.Errorf("Dropped = %d after a successful write, want still 1", got)
	}
}

func TestDefaultLockWaitIs500ms(t *testing.T) {
	w, err := Open(filepath.Join(t.TempDir(), "audit.jsonl"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if w.opts.LockWait != 500*time.Millisecond {
		t.Errorf("LockWait = %v, want 500ms", w.opts.LockWait)
	}
}

// A rename-style rotation by another tool (logrotate's default) moves the log
// aside; the next write goes to a new file at the path, not the renamed one.
func TestFollowsARenameRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("two\n")); err != nil {
		t.Fatal(err)
	}
	if rotated, current := read(t, path+".1"), read(t, path); rotated != "one\n" || current != "two\n" {
		t.Fatalf("rotated %q, current %q", rotated, current)
	}
	if fi, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("the new log is not owner-only: %v %v", fi, err)
	}
}

func TestOpenReportsAPathThatCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	notADir := filepath.Join(dir, "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(notADir, "audit.jsonl"), Options{}); err == nil {
		t.Fatal("Open under a regular file succeeded")
	}
}

func TestConcurrentWritesInOneProcessKeepWholeLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := Open(path, Options{MaxBytes: 512})
	if err != nil {
		t.Fatal(err)
	}
	const goroutines, each = 8, 50
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				_, _ = fmt.Fprintf(w, "{\"writer\":%d,\"seq\":%d}\n", g, i)
			}
		}()
	}
	wg.Wait()
	got := collect(t, path)
	if want := goroutines*each - int(w.Dropped()); got.total != want {
		t.Errorf("%d lines in the log and its backups, want %d", got.total, want)
	}
}

// The helper process's environment: the writer's number and how many lines to
// write. It writes helperLog in its working directory.
const (
	helperLog       = "audit.jsonl"
	helperWriterEnv = "GRAPHLUME_AUDITFILE_HELPER_WRITER"
	helperLinesEnv  = "GRAPHLUME_AUDITFILE_HELPER_LINES"
	helperResult    = "AUDITFILE-RESULT"
	// helperMaxBytes is small enough that six writers rotate the log many
	// times while they write.
	helperMaxBytes = 4096
)

// TestAuditRotationMultiProcess6Writers is ROADMAP §3.1's test: six processes
// write to one log in parallel while it rotates. Every line in the log and its
// backups parses, none is duplicated or split, and each writer's lines found
// plus its dropped count are exactly the lines it wrote.
func TestAuditRotationMultiProcess6Writers(t *testing.T) {
	const writers, lines = 6, 250
	dir := t.TempDir()
	path := filepath.Join(dir, helperLog)
	results := make([][2]int, writers) // written, dropped
	errs := make([]error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestAuditRotationHelperProcess$", "-test.count=1")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(),
				helperWriterEnv+"="+strconv.Itoa(i),
				helperLinesEnv+"="+strconv.Itoa(lines))
			out, err := cmd.CombinedOutput()
			if err != nil {
				errs[i] = fmt.Errorf("writer %d: %w\n%s", i, err, out)
				return
			}
			results[i], errs[i] = parseHelperResult(out)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	got := collect(t, path)
	if got.files < 3 {
		t.Fatalf("the log was rotated into %d files; the test needs rotation while writers run", got.files)
	}
	total := 0
	for i, r := range results {
		written, dropped := r[0], r[1]
		t.Logf("writer %d: %d written, %d dropped", i, written, dropped)
		if written+dropped != lines {
			t.Errorf("writer %d: written %d + dropped %d != %d", i, written, dropped, lines)
		}
		if written == 0 {
			t.Errorf("writer %d wrote nothing", i)
		}
		if got.perWriter[i] != written {
			t.Errorf("writer %d: %d lines found, %d written", i, got.perWriter[i], written)
		}
		total += written
	}
	if got.total != total {
		t.Errorf("%d lines found, %d written", got.total, total)
	}
	for _, name := range got.oversized {
		t.Errorf("%s is over %d bytes", name, helperMaxBytes)
	}
}

// TestAuditRotationHelperProcess is one writer of
// TestAuditRotationMultiProcess6Writers. It does nothing when run directly.
func TestAuditRotationHelperProcess(t *testing.T) {
	id, ok := os.LookupEnv(helperWriterEnv)
	if !ok {
		return
	}
	writer, err := strconv.Atoi(id)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := strconv.Atoi(os.Getenv(helperLinesEnv))
	if err != nil {
		t.Fatal(err)
	}
	w, err := Open(helperLog, Options{MaxBytes: helperMaxBytes})
	if err != nil {
		t.Fatal(err)
	}
	pad := strings.Repeat("p", 60)
	written := 0
	for seq := 0; seq < lines; seq++ {
		line := fmt.Sprintf("{\"writer\":%d,\"seq\":%d,\"pad\":%q}\n", writer, seq, pad)
		_, err := w.Write([]byte(line))
		switch {
		case err == nil:
			written++
		case !errors.Is(err, ErrLockTimeout):
			t.Fatalf("line %d: %v", seq, err)
		}
	}
	fmt.Printf("%s %d %d\n", helperResult, written, w.Dropped())
}

func parseHelperResult(out []byte) ([2]int, error) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		var written, dropped int
		if _, err := fmt.Sscanf(sc.Text(), helperResult+" %d %d", &written, &dropped); err == nil {
			return [2]int{written, dropped}, nil
		}
	}
	return [2]int{}, fmt.Errorf("no result line in:\n%s", out)
}

// collected is every line of a log and its backups.
type collected struct {
	files     int
	total     int
	perWriter map[int]int
	oversized []string
}

// collect reads the log and every backup, failing on a line that does not
// parse or a (writer, seq) pair seen twice.
func collect(t *testing.T, path string) collected {
	t.Helper()
	w := &Writer{path: path}
	paths := []string{path}
	for _, b := range w.backups() {
		paths = append(paths, b.path)
	}
	c := collected{files: len(paths), perWriter: map[int]int{}}
	seen := map[[2]int]bool{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(data)) > helperMaxBytes {
			c.oversized = append(c.oversized, filepath.Base(p))
		}
		for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			if line == "" {
				continue
			}
			var ev struct {
				Writer *int `json:"writer"`
				Seq    *int `json:"seq"`
			}
			if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Writer == nil || ev.Seq == nil {
				t.Fatalf("%s line %d does not parse: %q (%v)", filepath.Base(p), i+1, line, err)
			}
			key := [2]int{*ev.Writer, *ev.Seq}
			if seen[key] {
				t.Fatalf("writer %d line %d appears twice", key[0], key[1])
			}
			seen[key] = true
			c.perWriter[*ev.Writer]++
			c.total++
		}
	}
	return c
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
