package pipeline

import (
	"context"
	"crypto/sha256"
	"sync"
	"testing"

	"github.com/sutrakam/graphlume/internal/parse"
)

// oldParseCacheKey is parseCacheKey as written before the content sum was
// passed in: the definition the key must not drift from. A changed key turns
// every cached parse on every machine into a miss.
func oldParseCacheKey(language, path string, src []byte) [32]byte {
	content := sha256.Sum256(src)
	h := sha256.New()
	h.Write([]byte("graphlume parse stage v1\x00"))
	h.Write([]byte(language))
	h.Write([]byte{0})
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write(content[:])
	var key [32]byte
	copy(key[:], h.Sum(nil))
	return key
}

func TestParseCacheKeyBytesUnchanged(t *testing.T) {
	for _, src := range [][]byte{nil, []byte("package p\n"), []byte(utf16le("package p\nfunc W() {}\n"))} {
		want := oldParseCacheKey("go", "a/b.go", src)
		if got := parseCacheKey("go", "a/b.go", src); got != want {
			t.Errorf("parseCacheKey(%q) changed", src)
		}
		if got := parseCacheKeyOf("go", "a/b.go", sha256.Sum256(src)); got != want {
			t.Errorf("parseCacheKeyOf(%q) differs from parseCacheKey", src)
		}
	}
}

// TestContentSumIsReusedOnlyForTheSameBytes: the sum the read took is used
// for exactly the slice it was taken of; any other bytes (a transcoded
// UTF-16 text, a copy, a prefix) are hashed on their own.
func TestContentSumIsReusedOnlyForTheSameBytes(t *testing.T) {
	src := []byte("package p\n")
	fake := [32]byte{1, 2, 3} // not the real sum, so reuse is visible
	ctx := withContentSum(context.Background(), src, fake)
	if got := contentSumFor(ctx, src); got != fake {
		t.Error("the known sum was not reused for its own slice")
	}
	cp := append([]byte(nil), src...)
	if got := contentSumFor(ctx, cp); got != sha256.Sum256(cp) {
		t.Error("a sum was reused for a copy")
	}
	if got := contentSumFor(ctx, src[:3]); got != sha256.Sum256(src[:3]) {
		t.Error("a sum was reused for a prefix")
	}
	if got := contentSumFor(context.Background(), src); got != sha256.Sum256(src) {
		t.Error("no sum in the context, and the bytes were not hashed")
	}
	if got := contentSumFor(withContentSum(context.Background(), nil, fake), nil); got != sha256.Sum256(nil) {
		t.Error("an empty file reused a sum")
	}
}

// keyRecorder records every key the pipeline looks up.
type keyRecorder struct {
	ParseCache
	mu   sync.Mutex
	keys map[[32]byte]bool
}

func (k *keyRecorder) Get(key [32]byte) (*parse.Result, bool) {
	k.mu.Lock()
	k.keys[key] = true
	k.mu.Unlock()
	return k.ParseCache.Get(key)
}

func (k *keyRecorder) has(key [32]byte) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.keys[key]
}

// TestParseCacheKeysMatchTheOldDefinition: the full and the incremental path
// look a file up under the key the old definition gives for the text the
// parser is handed: the bytes on disk for UTF-8, the transcoded text for
// UTF-16.
func TestParseCacheKeysMatchTheOldDefinition(t *testing.T) {
	rec := &keyRecorder{ParseCache: openTestParseCache(t), keys: map[[32]byte]bool{}}
	plain := "package p\n\ntype Plain struct{}\n"
	wide := "package p\n\nfunc Wide() {}\n"
	h := newHarnessWithOptions(t, map[string]string{"plain.go": plain, "wide.go": utf16le(wide)}, nil,
		Options{Parsers: parse.NewRegistry(), ParseCache: rec})
	lang := parse.NewRegistry().ForFile("plain.go").Language()
	for path, text := range map[string]string{"plain.go": plain, "wide.go": wide} {
		if !rec.has(oldParseCacheKey(lang, path, []byte(text))) {
			t.Errorf("full index: %s was not looked up under its old key", path)
		}
	}

	edited := "package p\n\ntype Edited struct{}\n"
	wider := "package p\n\nfunc Wider() {}\n"
	h.write("plain.go", edited)
	h.write("wide2.go", utf16le(wider))
	h.cachedSync(parse.NewRegistry(), rec)
	for path, text := range map[string]string{"plain.go": edited, "wide2.go": wider} {
		if !rec.has(oldParseCacheKey(lang, path, []byte(text))) {
			t.Errorf("incremental: %s was not looked up under its old key", path)
		}
	}
}
