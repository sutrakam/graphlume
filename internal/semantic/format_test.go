package semantic

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func tinyBytes(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "tiny.glsm"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// smallAsset is a hand-built model: dim 8, a vocabulary of whole words and
// continuation pieces, and rows chosen so expected vectors are easy to state.
func smallAsset() *Asset {
	vocab := []string{"[PAD]", "[UNK]", "get", "user", "##name", "name", "a", "##b"}
	dim := 8
	rows := make([]int8, len(vocab)*dim)
	scales := make([]float32, len(vocab))
	for i := range vocab {
		for j := 0; j < dim; j++ {
			rows[i*dim+j] = int8((i*7+j*13)%255 - 127) // #nosec G115 -- test data in range
		}
		scales[i] = float32(i+1) / 64
	}
	return &Asset{
		Header: Header{
			ModelID: "small-test", UpstreamRepo: "graphlume/test", UpstreamCommit: strings.Repeat("0", 40),
			License: "MIT", SourceDType: "F32", Dim: dim, Normalize: true, MaxLength: 512, MedianTokenLength: 4,
			Tokenizer: TokenizerConfig{
				Model: "WordPiece", UnkToken: "[UNK]", ContinuingSubwordPrefix: "##", MaxInputCharsPerWord: 100,
				PreTokenizer: "BertPreTokenizer",
				Normalizer:   NormalizerConfig{Type: "BertNormalizer", CleanText: true, HandleChineseChars: true, StripAccents: true, Lowercase: true},
				AddedTokens:  []AddedToken{{ID: 0, Content: "[PAD]", Special: true}, {ID: 1, Content: "[UNK]", Special: true}},
			},
		},
		Vocab: vocab, Rows: rows, Scales: scales,
	}
}

// smallModel is smallAsset, encoded, decoded and built.
func smallModel(t testing.TB, normalize bool) (*Model, *Asset) {
	t.Helper()
	a := smallAsset()
	a.Header.Normalize = normalize
	d, err := Decode(mustEncode(t, a), Expect{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewModel(d)
	if err != nil {
		t.Fatal(err)
	}
	return m, d
}

func mustEncode(t testing.TB, a *Asset) []byte {
	t.Helper()
	b, err := Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// resealed rebuilds an asset's bytes with a replacement header and a fresh
// checksum, so a test can reach the validation behind the checksum.
func resealed(t testing.TB, data []byte, edit func(h map[string]any)) []byte {
	t.Helper()
	hlen := int(binary.LittleEndian.Uint32(data[8:12]))
	var h map[string]any
	if err := json.Unmarshal(data[12:12+hlen], &h); err != nil {
		t.Fatal(err)
	}
	edit(h)
	nh, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	return reseal(data[:8], nh, data[12+hlen:len(data)-32])
}

func reseal(magicBytes, header, rest []byte) []byte {
	var out bytes.Buffer
	out.Write(magicBytes)
	var u [4]byte
	binary.LittleEndian.PutUint32(u[:], uint32(len(header))) // #nosec G115 -- test
	out.Write(u[:])
	out.Write(header)
	out.Write(rest)
	sum := sha256.Sum256(out.Bytes())
	out.Write(sum[:])
	return out.Bytes()
}

func TestGLSMRoundTripAndHeaderValidation(t *testing.T) {
	data := tinyBytes(t)
	a, err := Decode(data, Expect{ModelID: "tiny-test-int8", Dim: 16})
	if err != nil {
		t.Fatal(err)
	}
	again, err := Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, data) {
		t.Fatal("decode then encode did not reproduce the asset byte for byte")
	}
	b, err := Decode(again, Expect{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("round trip changed the decoded asset")
	}

	mutate := func(f func([]byte) []byte) []byte { return f(bytes.Clone(data)) }
	hlen := int(binary.LittleEndian.Uint32(data[8:12]))
	cases := []struct {
		name string
		data []byte
		want Expect
		msg  string
	}{
		{"empty", nil, Expect{}, "too short"},
		{"bad magic", mutate(func(b []byte) []byte { b[1] = 'X'; return b }), Expect{}, "bad magic"},
		{"wrong model id", data, Expect{ModelID: "other"}, "model_id"},
		{"wrong dim", data, Expect{Dim: 256}, "dim is 16, want 256"},
		{"truncated header", data[:12+hlen/2], Expect{}, "truncated header"},
		{"truncated matrix", reseal(data[:8], data[12:12+hlen], data[12+hlen:len(data)-32-40]), Expect{}, "truncated"},
		{"truncated trailer", data[:len(data)-1], Expect{}, "truncated"},
		{"trailing byte", append(bytes.Clone(data), 0), Expect{}, "trailing data"},
		{"checksum", mutate(func(b []byte) []byte { b[len(b)-40] ^= 1; return b }), Expect{}, "checksum mismatch"},
		{"zero header length", mutate(func(b []byte) []byte { binary.LittleEndian.PutUint32(b[8:], 0); return b }), Expect{}, "header length"},
		{"huge header length", mutate(func(b []byte) []byte { binary.LittleEndian.PutUint32(b[8:], math.MaxUint32); return b }), Expect{}, "header length"},
		{"huge vocab_size", resealed(t, data, func(h map[string]any) { h["vocab_size"] = 1 << 30 }), Expect{}, "vocab_size"},
		{"huge dim", resealed(t, data, func(h map[string]any) { h["dim"] = 1 << 20 }), Expect{}, "dim"},
		{"dim not a multiple of 8", resealed(t, data, func(h map[string]any) { h["dim"] = 12 }), Expect{}, "dim 12"},
		// A dim within limits but wrong for the data is a size mismatch.
		{"dim inconsistent with data", resealed(t, data, func(h map[string]any) { h["dim"] = 24 }), Expect{}, "truncated"},
		{"vocab_bytes huge", resealed(t, data, func(h map[string]any) { h["vocab_bytes"] = 1 << 40 }), Expect{}, "vocab_bytes"},
		{"vocab_size consistent but unbacked", resealed(t, data, func(h map[string]any) { h["vocab_size"] = 1 << 20; h["vocab_bytes"] = 2 << 20 }), Expect{}, "truncated"},
		{"unknown header field", resealed(t, data, func(h map[string]any) { h["surprise"] = true }), Expect{}, "unknown field"},
		{"wrong format", resealed(t, data, func(h map[string]any) { h["format"] = "glsm/2" }), Expect{}, "format"},
		{"unsupported tokenizer", resealed(t, data, func(h map[string]any) { h["tokenizer"].(map[string]any)["model"] = "BPE" }), Expect{}, "WordPiece"},
		{"unk not in vocab", resealed(t, data, func(h map[string]any) { h["tokenizer"].(map[string]any)["unk_token"] = "<nope>" }), Expect{}, "unk_token"},
		{"added token disagrees", resealed(t, data, func(h map[string]any) {
			h["tokenizer"].(map[string]any)["added_tokens"].([]any)[0].(map[string]any)["content"] = "[ZZZ]"
		}), Expect{}, "added token"},
		{"added token id out of range", resealed(t, data, func(h map[string]any) {
			h["tokenizer"].(map[string]any)["added_tokens"].([]any)[0].(map[string]any)["id"] = 1 << 19
		}), Expect{}, "added token"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Decode(c.data, c.want)
			if err == nil {
				t.Fatal("decoded")
			}
			if !errors.Is(err, ErrFormat) {
				t.Errorf("error %v does not wrap ErrFormat", err)
			}
			if !strings.Contains(err.Error(), c.msg) {
				t.Errorf("error %q does not mention %q", err, c.msg)
			}
		})
	}
}

func TestDecodeRefusesBadVocabularyAndScales(t *testing.T) {
	good := smallAsset()
	if _, err := Decode(mustEncode(t, good), Expect{}); err != nil {
		t.Fatal(err)
	}

	dup := smallAsset()
	dup.Vocab[3] = "get"
	if _, err := Encode(dup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate token: %v", err)
	}
	for _, s := range []float32{-1, float32(math.NaN()), float32(math.Inf(1))} {
		bad := smallAsset()
		bad.Scales[2] = s
		if _, err := Encode(bad); err == nil || !strings.Contains(err.Error(), "scale") {
			t.Errorf("scale %v: %v", s, err)
		}
	}

	// The same faults reached through Decode, behind a valid checksum.
	data := mustEncode(t, good)
	hlen := int(binary.LittleEndian.Uint32(data[8:12]))
	off := 12 + hlen
	var h Header
	if err := json.Unmarshal(data[12:off], &h); err != nil {
		t.Fatal(err)
	}
	vocabEnd := off + h.VocabBytes
	scaleOff := vocabEnd + h.VocabSize*h.Dim
	cases := map[string]func(b []byte){
		"zero-length token":   func(b []byte) { b[off] = 0 },
		"token runs past end": func(b []byte) { b[off] = 0x7f },
		"invalid utf-8 token": func(b []byte) { b[off+1] = 0xff },
		"negative scale":      func(b []byte) { binary.LittleEndian.PutUint32(b[scaleOff:], math.Float32bits(-1)) },
		"nan scale":           func(b []byte) { binary.LittleEndian.PutUint32(b[scaleOff+4:], math.Float32bits(float32(math.NaN()))) },
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			b := bytes.Clone(data[:len(data)-32])
			f(b)
			sum := sha256.Sum256(b)
			b = append(b, sum[:]...)
			if _, err := Decode(b, Expect{}); !errors.Is(err, ErrFormat) {
				t.Errorf("decoded or wrong error: %v", err)
			}
		})
	}
}

// FuzzDecode feeds arbitrary bytes to the decoder. It must never panic, and
// anything it accepts must build a model, embed text, and re-encode to an
// asset that decodes to the same thing.
func FuzzDecode(f *testing.F) {
	f.Add(tinyBytes(f))
	f.Add(mustEncode(f, smallAsset()))
	f.Add([]byte{})
	f.Add(magic[:])
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := Decode(data, Expect{})
		if err != nil {
			if !errors.Is(err, ErrFormat) {
				t.Fatalf("error does not wrap ErrFormat: %v", err)
			}
			return
		}
		m, err := NewModel(a)
		if err != nil {
			t.Fatalf("decoded asset does not build a model: %v", err)
		}
		for _, s := range []string{"", "getUserName", "a b ab", "日本 [PAD] [UNK]", strings.Repeat("x", 300)} {
			v := m.Embed(s)
			if len(v.Q) != m.Dim() || len(v.Bits) != m.Dim()/8 {
				t.Fatalf("vector shape %d/%d for dim %d", len(v.Q), len(v.Bits), m.Dim())
			}
		}
		re, err := Encode(a)
		if err != nil {
			t.Fatalf("decoded asset does not re-encode: %v", err)
		}
		b, err := Decode(re, Expect{})
		if err != nil || !reflect.DeepEqual(a, b) {
			t.Fatalf("re-encoded asset differs: %v", err)
		}
	})
}

// TestModelViewNotCopied: Decode views the matrix inside the bytes it is
// given instead of copying it, so a model embedded in the binary costs no
// second copy of its largest block.
func TestModelViewNotCopied(t *testing.T) {
	data := tinyBytes(t)
	a, err := Decode(data, Expect{})
	if err != nil {
		t.Fatal(err)
	}
	v, d := a.Header.VocabSize, a.Header.Dim
	off := len(data) - trailerBytes - 4*v - v*d
	data[off] ^= 0x55
	if byte(a.Rows[0]) != data[off] {
		t.Fatal("Rows is a copy of the matrix, not a view of the asset bytes")
	}
}
