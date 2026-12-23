package store

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// TestBlobEncoderKeepsOneHistoryBuffer: encoding files one after another on
// one goroutine left a 16 MiB history buffer behind per CPU, for as long as
// the process lived. One is what a single writer needs.
func TestBlobEncoderKeepsOneHistoryBuffer(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("one CPU: the library's default is one inner encoder already")
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	enc := newBlobEncoder()
	for i := 0; i < 4*runtime.GOMAXPROCS(0); i++ {
		// Past one block (128 KiB), where the encoder keeps history.
		_ = enc.EncodeAll([]byte(fmt.Sprintf("package p%d\n%s", i, strings.Repeat("func f() {}\n", 20_000))), nil)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(enc)

	// One inner encoder's history is 16 MiB; two would be 32.
	const limit = 24 << 20
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > limit {
		t.Errorf("the encoder holds %d MiB after encoding files in turn, want at most %d MiB (one history buffer)",
			grew>>20, limit>>20)
	}
}

// TestBlobEncoderFramesAreUnchanged: the frame of a text is what the library's
// default encoder at the same level writes, so an index written before and
// after holds the same bytes.
func TestBlobEncoderFramesAreUnchanged(t *testing.T) {
	ref, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"", "x", strings.Repeat("func f() int { return 1 }\n", 5000), strings.Repeat("abc", 1<<20)} {
		z, n, _ := EncodeFileBlob(text)
		if n != len(text) {
			t.Fatalf("raw length %d, want %d", n, len(text))
		}
		if want := ref.EncodeAll([]byte(text), nil); !bytes.Equal(z, want) {
			t.Errorf("frame of a %d-byte text differs from the default encoder's", len(text))
		}
		got, err := DecodeFileBlob(z, int64(n))
		if err != nil || got != text {
			t.Errorf("round trip of a %d-byte text: err=%v, same=%v", len(text), err, got == text)
		}
	}
}
