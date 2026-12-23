package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// TestDoctorDetectsCorruptPagesInsideIndex: pages overwritten in the middle
// of the file leave the header and schema readable, which is all the index
// check used to read. Plain doctor fails on them as status does.
func TestDoctorDetectsCorruptPagesInsideIndex(t *testing.T) {
	parallelTest(t)
	root, dbPath := builtProject(t)
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	f, err := os.OpenFile(dbPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := f.Stat(); fi.Size() < 20480 {
		t.Fatalf("index is %d bytes; the damage needs 20480", fi.Size())
	}
	if _, err := f.WriteAt(bytes.Repeat([]byte{0xff}, 20480-12288), 12288); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	out, err := run(t, root, "doctor")
	if err == nil {
		t.Errorf("doctor exited 0 on a corrupt index:\n%s", out)
	}
	if strings.Contains(out, "[ok  ]  index") || !strings.Contains(out, "corrupt") {
		t.Errorf("doctor does not report the index as corrupt:\n%s", out)
	}
}
