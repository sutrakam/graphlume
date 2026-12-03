package auditfile

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func countLines(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	des, _ := os.ReadDir(dir)
	for _, de := range des {
		if !strings.HasPrefix(de.Name(), "audit") || !strings.Contains(de.Name(), ".jsonl") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, de.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			n++
		}
		_ = f.Close()
	}
	return n
}

// TestEveryLineIsWrittenOrCounted: 8 writers (separate Writers, as separate
// processes would be) write 1,000 lines each into a log that rotates at
// 64 KiB. Every line is either in a log file or counted in the dropped file.
// The test logs how many were dropped: that number decides Task 30.
func TestEveryLineIsWrittenOrCounted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	var wg sync.WaitGroup
	writers := make([]*Writer, 8)
	for i := range writers {
		w, err := Open(path, Options{MaxBytes: 64 << 10, MaxBackups: 1000, LockWait: 5 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		writers[i] = w
	}
	for i, w := range writers {
		wg.Add(1)
		go func(i int, w *Writer) {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				_, _ = w.Write([]byte(fmt.Sprintf(`{"w":%d,"n":%d,"pad":"%s"}`+"\n", i, j, strings.Repeat("x", 40))))
			}
		}(i, w)
	}
	wg.Wait()
	for _, w := range writers {
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	dropped, err := ReadDropped(path)
	if err != nil {
		t.Fatal(err)
	}
	written := countLines(t, dir)
	t.Logf("written %d, dropped %d of 8000", written, dropped)
	if written+int(dropped) != 8000 {
		t.Errorf("written %d + dropped %d = %d, want 8000", written, dropped, written+int(dropped))
	}
}
