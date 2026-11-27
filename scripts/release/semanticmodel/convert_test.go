package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

var tinyMeta = Meta{
	ModelID: "tiny-test-int8", UpstreamRepo: "graphlume/testdata-tiny",
	UpstreamCommit: strings.Repeat("0", 40), License: "MIT", MaxLength: 512,
}

// TestConvertReproducesTheCommittedTinyAsset rebuilds the test asset the
// semantic package's parity tests use from its upstream files, and requires
// the same bytes: the converter is deterministic and the committed asset is
// what it produces.
func TestConvertReproducesTheCommittedTinyAsset(t *testing.T) {
	got, err := Convert(filepath.Join("testdata", "tiny-model"), tinyMeta)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Convert(filepath.Join("testdata", "tiny-model"), tinyMeta)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, again) {
		t.Fatal("two conversions of the same input differ")
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "semantic", "testdata", "tiny.glsm"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("conversion does not reproduce internal/semantic/testdata/tiny.glsm")
	}
}

func TestRunWritesAssetAndReportsDigest(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tiny.glsm")
	var stdout bytes.Buffer
	err := run([]string{"-in", filepath.Join("testdata", "tiny-model"), "-out", out, "-model", "",
		"-model-id", tinyMeta.ModelID, "-upstream-repo", tinyMeta.UpstreamRepo,
		"-upstream-commit", tinyMeta.UpstreamCommit, "-license", "MIT"}, &stdout)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := sumHex(b); !strings.HasPrefix(stdout.String(), want) {
		t.Errorf("stdout %q does not start with the asset digest %s", stdout.String(), want)
	}
	if _, err := semantic.Decode(b, semantic.Expect{ModelID: tinyMeta.ModelID}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-out", out}, &stdout); err == nil {
		t.Error("run without -in succeeded")
	}
	if err := run([]string{"-in", "x", "-out", out, "-model", "nope"}, &stdout); err == nil {
		t.Error("run with an unpinned -model succeeded")
	}
}

// TestRunBuildsAnUnpinnedEvalModel: blink-8M is eval-only and has no pin,
// so the binary cannot download or load it, but the eval compares against
// it. The converter must still build such a model from flags alone, without
// a registry entry. The tiny fixture stands in for the upstream files.
func TestRunBuildsAnUnpinnedEvalModel(t *testing.T) {
	const id, repo, commit = "blink-8m-int8", "minishlab/blink-8M", "593ed556e9a417e80b3b251a28ba8f412bed026e"
	if _, ok := semantic.LookupPin(id); ok {
		t.Fatalf("%s is pinned; this test is about a model the binary does not host", id)
	}
	out := filepath.Join(t.TempDir(), id+".glsm")
	var stdout bytes.Buffer
	if err := run([]string{"-in", filepath.Join("testdata", "tiny-model"), "-out", out, "-model", "",
		"-model-id", id, "-upstream-repo", repo, "-upstream-commit", commit, "-license", "MIT"}, &stdout); err != nil {
		t.Fatal(err)
	}
	a, err := semantic.ReadFile(out, semantic.Expect{ModelID: id})
	if err != nil {
		t.Fatal(err)
	}
	if h := a.Header; h.UpstreamRepo != repo || h.UpstreamCommit != commit {
		t.Errorf("header provenance %s@%s, want %s@%s", h.UpstreamRepo, h.UpstreamCommit, repo, commit)
	}
}

// safetensorsFile builds a safetensors container holding one tensor.
func safetensorsFile(t *testing.T, name, dtype string, shape []int, data []byte, extra map[string]any) []byte {
	t.Helper()
	h := map[string]any{name: map[string]any{"dtype": dtype, "shape": shape, "data_offsets": []int{0, len(data)}}}
	for k, v := range extra {
		h[k] = v
	}
	hb, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(hb)))
	out.Write(n[:])
	out.Write(hb)
	out.Write(data)
	return out.Bytes()
}

func float16Bits(f float32) uint16 {
	// Exact for the values the tests use: small integers over powers of two.
	b := math.Float32bits(f)
	sign := uint16(b>>16) & 0x8000
	if f == 0 {
		return sign
	}
	exp := int(b>>23&0xff) - 127 + 15
	return sign | uint16(exp)<<10 | uint16(b>>13&0x3ff) // #nosec G115 -- test values are normal fp16 numbers
}

const tinyTokenizerJSON = `{"version":"1.0","truncation":null,"padding":null,
"added_tokens":[{"id":0,"content":"[UNK]","single_word":false,"lstrip":false,"rstrip":false,"normalized":false,"special":true}],
"normalizer":{"type":"BertNormalizer","clean_text":true,"handle_chinese_chars":true,"strip_accents":null,"lowercase":true},
"pre_tokenizer":{"type":"BertPreTokenizer"},"post_processor":null,"decoder":null,
"model":{"type":"WordPiece","unk_token":"[UNK]","continuing_subword_prefix":"##","max_input_chars_per_word":100,
"vocab":{"[UNK]":0,"get":1,"##name":2}}}`

func TestSafetensorsF16AndF32GiveTheSameAsset(t *testing.T) {
	vals := []float32{0, 0, 0, 0, 0, 0, 0, 0, 1, -0.5, 0.25, 2, -2, 0.125, 0, 1.5, -1, 1, -1, 1, 0.75, -0.75, 0.0625, 3}
	f32 := make([]byte, 4*len(vals))
	f16 := make([]byte, 2*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(f32[4*i:], math.Float32bits(v))
		binary.LittleEndian.PutUint16(f16[2*i:], float16Bits(v))
	}
	cfg := []byte(`{"normalize": true}`)
	a32, err := ConvertBytes(safetensorsFile(t, "embeddings", "F32", []int{3, 8}, f32, nil), []byte(tinyTokenizerJSON), cfg, tinyMeta)
	if err != nil {
		t.Fatal(err)
	}
	a16, err := ConvertBytes(safetensorsFile(t, "embeddings", "F16", []int{3, 8}, f16, map[string]any{"__metadata__": map[string]string{"format": "pt"}}), []byte(tinyTokenizerJSON), cfg, tinyMeta)
	if err != nil {
		t.Fatal(err)
	}
	d32, err := semantic.Decode(a32, semantic.Expect{})
	if err != nil {
		t.Fatal(err)
	}
	d16, err := semantic.Decode(a16, semantic.Expect{})
	if err != nil {
		t.Fatal(err)
	}
	if d32.Header.SourceDType != "F32" || d16.Header.SourceDType != "F16" {
		t.Errorf("source dtypes %s/%s", d32.Header.SourceDType, d16.Header.SourceDType)
	}
	if !bytes.Equal(int8Bytes(d32.Rows), int8Bytes(d16.Rows)) || !equalF32(d32.Scales, d16.Scales) {
		t.Fatal("the same values in F16 and F32 quantised differently")
	}
	// Row 1 is [1 -0.5 0.25 2 -2 0.125 0 1.5]: max |x| = 2.
	if want := []int8{64, -32, 16, 127, -127, 8, 0, 95}; !bytes.Equal(int8Bytes(d32.Rows[8:16]), int8Bytes(want)) {
		t.Errorf("row 1 quantised to %v, want %v", d32.Rows[8:16], want)
	}
	if d32.Scales[0] != 0 || d32.Scales[1] != float32(2.0/127) {
		t.Errorf("scales %v", d32.Scales)
	}
	if !d32.Header.Normalize || d32.Header.MedianTokenLength != 5 || !d32.Header.Tokenizer.Normalizer.StripAccents {
		t.Errorf("header %+v", d32.Header)
	}
}

func int8Bytes(v []int8) []byte {
	b := make([]byte, len(v))
	for i, x := range v {
		b[i] = byte(x)
	}
	return b
}

func equalF32(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
			return false
		}
	}
	return true
}

func TestHalfToFloat64(t *testing.T) {
	for bits, want := range map[uint16]float64{
		0x0000: 0, 0x3c00: 1, 0xc000: -2, 0x7bff: 65504, 0x0001: math.Ldexp(1, -24),
		0x03ff: math.Ldexp(1023, -24), 0x0400: math.Ldexp(1, -14), 0x3555: 0.333251953125,
	} {
		if got := halfToFloat64(bits); got != want {
			t.Errorf("half %#04x = %v, want %v", bits, got, want)
		}
	}
	if !math.IsInf(halfToFloat64(0x7c00), 1) || !math.IsInf(halfToFloat64(0xfc00), -1) || !math.IsNaN(halfToFloat64(0x7e00)) {
		t.Error("infinities or NaN decoded wrongly")
	}
}

func TestConvertRefuses(t *testing.T) {
	good := make([]byte, 4*3*8)
	cfg := []byte(`{}`)
	tok := []byte(tinyTokenizerJSON)
	cases := map[string]struct {
		st, tok []byte
		msg     string
	}{
		"short file":       {[]byte{1, 2}, tok, "too short"},
		"huge header":      {append(binary.LittleEndian.AppendUint64(nil, 1<<40), '{', '}'), tok, "header length"},
		"no embeddings":    {safetensorsFile(t, "other", "F32", []int{3, 8}, good, nil), tok, "no \"embeddings\""},
		"size mismatch":    {safetensorsFile(t, "embeddings", "F32", []int{3, 9}, good, nil), tok, "bytes for shape"},
		"unknown dtype":    {safetensorsFile(t, "embeddings", "F8", []int{3, 8}, good, nil), tok, "unknown dtype"},
		"unsupported type": {safetensorsFile(t, "embeddings", "BF16", []int{3, 16}, good, nil), tok, "want F16 or F32"},
		"weights tensor": {safetensorsFile(t, "embeddings", "F32", []int{3, 8}, good, map[string]any{
			"weights": map[string]any{"dtype": "F32", "shape": []int{0}, "data_offsets": []int{0, 0}}}), tok, "vocabulary-quantised"},
		"row count":     {safetensorsFile(t, "embeddings", "F32", []int{4, 6}, good, nil), tok, "3 tokens, embeddings has 4 rows"},
		"not wordpiece": {safetensorsFile(t, "embeddings", "F32", []int{3, 8}, good, nil), []byte(strings.Replace(tinyTokenizerJSON, `"type":"WordPiece"`, `"type":"BPE"`, 1)), "WordPiece"},
		"sparse ids":    {safetensorsFile(t, "embeddings", "F32", []int{3, 8}, good, nil), []byte(strings.Replace(tinyTokenizerJSON, `"##name":2`, `"##name":7`, 1)), "not dense"},
		"left truncation": {safetensorsFile(t, "embeddings", "F32", []int{3, 8}, good, nil), []byte(strings.Replace(tinyTokenizerJSON, `"truncation":null`,
			`"truncation":{"direction":"Left","max_length":8,"strategy":"LongestFirst","stride":0}`, 1)), "right truncation"},
	}
	nan := make([]byte, len(good))
	copy(nan, good)
	binary.LittleEndian.PutUint32(nan[4:], math.Float32bits(float32(math.NaN())))
	cases["non-finite"] = struct {
		st, tok []byte
		msg     string
	}{safetensorsFile(t, "embeddings", "F32", []int{3, 8}, nan, nil), tok, "non-finite"}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ConvertBytes(c.st, c.tok, cfg, tinyMeta)
			if err == nil || !strings.Contains(err.Error(), c.msg) {
				t.Errorf("error %v, want one mentioning %q", err, c.msg)
			}
		})
	}
}
