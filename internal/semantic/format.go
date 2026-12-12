// Package semantic holds GraphLume's opt-in local embedding model: the glsm/1
// asset format, a BERT WordPiece tokenizer that reproduces the upstream
// tokenizer.json behaviour, and a static (Model2Vec-style) embedder whose
// output is quantised to int8 plus a sign-bit vector.
//
// Everything here is pure Go and makes no network request. The arithmetic
// that produces a vector is integer and fixed-order, so the same asset and
// the same text give byte-identical vectors on every architecture.
//
// A semantic hit is a way of FINDING a seed symbol, never a statement about
// an edge: nothing in this package produces or knows about confidence tiers.
package semantic

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"unicode/utf8"
	"unsafe"
)

// FormatName is the value of the header's "format" field for this version.
const FormatName = "glsm/1"

// magic opens every asset. The high byte and the CR LF pair catch a file
// that went through a text-mode transfer, as PNG's signature does.
var magic = [8]byte{0x89, 'G', 'L', 'S', 'M', '\r', '\n', 0x1a}

// Hard limits the decoder enforces before it allocates anything. They are far
// above any model this package is meant for and far below what a hostile
// header could otherwise make it reserve.
const (
	maxHeaderBytes   = 1 << 20
	maxVocab         = 1 << 20
	maxDim           = 4096
	maxVocabBytes    = 64 << 20
	maxTokenBytes    = 1024
	maxAddedTokens   = 4096
	maxWordChars     = 10000
	maxEncodeLength  = 8192
	trailerBytes     = sha256.Size
	fixedPreambleLen = len(magic) + 4 // magic + u32 header length
)

// ErrFormat is wrapped by every decoding failure, so callers can tell a bad
// asset (fall back to lexical search) from an I/O error.
var ErrFormat = errors.New("glsm: invalid asset")

func formatErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, a...))
}

// Header is the JSON document at the front of an asset. Field order is the
// encoding order, which keeps the encoder's output byte-stable.
type Header struct {
	Format         string `json:"format"`
	ModelID        string `json:"model_id"`
	UpstreamRepo   string `json:"upstream_repo"`
	UpstreamCommit string `json:"upstream_commit"`
	License        string `json:"license"`
	// SourceDType is the upstream tensor's element type ("F16" or "F32").
	SourceDType string `json:"source_dtype"`
	Dim         int    `json:"dim"`
	VocabSize   int    `json:"vocab_size"`
	// VocabBytes is the length of the vocabulary block that follows the
	// header: VocabSize entries of uvarint length plus UTF-8 bytes.
	VocabBytes int `json:"vocab_bytes"`
	// Normalize is model2vec's `normalize`: L2-normalise the mean.
	Normalize bool `json:"normalize"`
	// MaxLength is model2vec's encode max_length in tokens (512 upstream). The
	// text is first cut to MaxLength*MedianTokenLength characters.
	MaxLength int `json:"max_length"`
	// MedianTokenLength is model2vec's int(median(len(token))) over the
	// vocabulary, recorded so the loader does not have to recompute it.
	MedianTokenLength int             `json:"median_token_length"`
	Tokenizer         TokenizerConfig `json:"tokenizer"`
}

// TokenizerConfig is the subset of tokenizer.json that changes token ids.
type TokenizerConfig struct {
	Model                   string           `json:"model"`
	UnkToken                string           `json:"unk_token"`
	ContinuingSubwordPrefix string           `json:"continuing_subword_prefix"`
	MaxInputCharsPerWord    int              `json:"max_input_chars_per_word"`
	TruncationMaxLength     int              `json:"truncation_max_length"` // 0: none
	Normalizer              NormalizerConfig `json:"normalizer"`
	PreTokenizer            string           `json:"pre_tokenizer"`
	AddedTokens             []AddedToken     `json:"added_tokens"`
}

// NormalizerConfig mirrors tokenizers' BertNormalizer with strip_accents
// already resolved (upstream null means "same as lowercase").
type NormalizerConfig struct {
	Type               string `json:"type"`
	CleanText          bool   `json:"clean_text"`
	HandleChineseChars bool   `json:"handle_chinese_chars"`
	StripAccents       bool   `json:"strip_accents"`
	Lowercase          bool   `json:"lowercase"`
}

// AddedToken mirrors one tokenizer.json added_tokens entry.
type AddedToken struct {
	ID         int    `json:"id"`
	Content    string `json:"content"`
	SingleWord bool   `json:"single_word"`
	LStrip     bool   `json:"lstrip"`
	RStrip     bool   `json:"rstrip"`
	Normalized bool   `json:"normalized"`
	Special    bool   `json:"special"`
}

// Asset is a decoded glsm/1 file: the header, the vocabulary in id order, and
// the per-row symmetric int8 quantisation of the embedding matrix.
type Asset struct {
	Header Header
	Vocab  []string
	// Rows holds VocabSize*Dim values, row-major; row i is token id i.
	Rows []int8
	// Scales holds one dequantisation factor per row: value ≈ Scales[i]*Rows[i*Dim+j].
	Scales []float32
}

// Expect states what a caller pinned. A zero field is not checked.
type Expect struct {
	ModelID string
	Dim     int
}

// ReadFile decodes the asset at path. See Decode.
func ReadFile(path string, want Expect) (*Asset, error) {
	data, err := os.ReadFile(path) // #nosec G304 G703 -- the model path is chosen by the user, never by a repository
	if err != nil {
		return nil, err
	}
	return Decode(data, want)
}

// Encode serialises an asset. The output depends only on the asset's
// contents, so encoding the same model twice gives identical bytes.
func Encode(a *Asset) ([]byte, error) {
	h := a.Header
	h.Format = FormatName
	h.VocabSize = len(a.Vocab)
	var vocab bytes.Buffer
	var lenBuf [binary.MaxVarintLen64]byte
	for _, tok := range a.Vocab {
		n := binary.PutUvarint(lenBuf[:], uint64(len(tok)))
		vocab.Write(lenBuf[:n])
		vocab.WriteString(tok)
	}
	h.VocabBytes = vocab.Len()
	if err := validateHeader(&h); err != nil {
		return nil, err
	}
	if len(a.Rows) != h.VocabSize*h.Dim || len(a.Scales) != h.VocabSize {
		return nil, formatErr("matrix is %d values and %d scales for %d x %d", len(a.Rows), len(a.Scales), h.VocabSize, h.Dim)
	}
	if err := validateScales(a.Scales); err != nil {
		return nil, err
	}
	if _, err := validateVocab(a.Vocab, &h); err != nil {
		return nil, err
	}
	hdr, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	if len(hdr) > maxHeaderBytes {
		return nil, formatErr("header is %d bytes, limit %d", len(hdr), maxHeaderBytes)
	}
	var out bytes.Buffer
	out.Grow(fixedPreambleLen + len(hdr) + vocab.Len() + len(a.Rows) + 4*len(a.Scales) + trailerBytes)
	out.Write(magic[:])
	var u32 [4]byte
	binary.LittleEndian.PutUint32(u32[:], uint32(len(hdr))) // #nosec G115 -- bounded by maxHeaderBytes above
	out.Write(u32[:])
	out.Write(hdr)
	out.Write(vocab.Bytes())
	for _, v := range a.Rows {
		out.WriteByte(byte(v)) // #nosec G115 -- storing the two's-complement byte is the format
	}
	for _, s := range a.Scales {
		binary.LittleEndian.PutUint32(u32[:], math.Float32bits(s))
		out.Write(u32[:])
	}
	sum := sha256.Sum256(out.Bytes())
	out.Write(sum[:])
	return out.Bytes(), nil
}

// Decode validates and decodes a glsm/1 asset. It refuses, with an error
// wrapping ErrFormat, a bad magic, a header that is not exactly the expected
// JSON, declared sizes beyond the hard limits or inconsistent with the data,
// a truncated or over-long file, a failed checksum, a malformed vocabulary,
// and a model that does not match want. Nothing is allocated in proportion
// to a declared size until the file's length has confirmed it.
func Decode(data []byte, want Expect) (*Asset, error) {
	if len(data) < fixedPreambleLen+trailerBytes {
		return nil, formatErr("file is %d bytes, too short to be an asset", len(data))
	}
	if !bytes.Equal(data[:len(magic)], magic[:]) {
		return nil, formatErr("bad magic")
	}
	hlen := int64(binary.LittleEndian.Uint32(data[len(magic):fixedPreambleLen]))
	if hlen == 0 || hlen > maxHeaderBytes {
		return nil, formatErr("header length %d outside 1..%d", hlen, maxHeaderBytes)
	}
	if int64(len(data)) < int64(fixedPreambleLen)+hlen+trailerBytes {
		return nil, formatErr("truncated header")
	}
	var h Header
	dec := json.NewDecoder(bytes.NewReader(data[fixedPreambleLen : int64(fixedPreambleLen)+hlen]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&h); err != nil {
		return nil, formatErr("header: %v", err)
	}
	if dec.More() {
		return nil, formatErr("header has trailing data")
	}
	if err := validateHeader(&h); err != nil {
		return nil, err
	}
	if want.ModelID != "" && h.ModelID != want.ModelID {
		return nil, formatErr("model_id is %q, want %q", h.ModelID, want.ModelID)
	}
	if want.Dim != 0 && h.Dim != want.Dim {
		return nil, formatErr("dim is %d, want %d", h.Dim, want.Dim)
	}

	// Every size below is bounded by validateHeader, so this sum cannot
	// overflow int64.
	v, d := int64(h.VocabSize), int64(h.Dim)
	want64 := int64(fixedPreambleLen) + hlen + int64(h.VocabBytes) + v*d + 4*v + trailerBytes
	if int64(len(data)) != want64 {
		if int64(len(data)) < want64 {
			return nil, formatErr("truncated: %d bytes, header declares %d", len(data), want64)
		}
		return nil, formatErr("trailing data: %d bytes, header declares %d", len(data), want64)
	}
	body := data[:len(data)-trailerBytes]
	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:], data[len(body):]) {
		return nil, formatErr("checksum mismatch")
	}

	off := int64(fixedPreambleLen) + hlen
	vocab, err := decodeVocab(data[off:off+int64(h.VocabBytes)], h.VocabSize)
	if err != nil {
		return nil, err
	}
	if _, err := validateVocab(vocab, &h); err != nil {
		return nil, err
	}
	off += int64(h.VocabBytes)
	// The matrix is viewed in place, not copied: an int8 and a byte share
	// layout and alignment, and Rows is only ever read. data must stay
	// unchanged for the life of the Asset.
	rows := unsafe.Slice((*int8)(unsafe.Pointer(&data[off])), v*d) // #nosec G103 -- read-only view of the checked block
	off += v * d
	scales := make([]float32, v)
	for i := range scales {
		scales[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off+4*int64(i):]))
	}
	if err := validateScales(scales); err != nil {
		return nil, err
	}
	return &Asset{Header: h, Vocab: vocab, Rows: rows, Scales: scales}, nil
}

func validateHeader(h *Header) error {
	switch {
	case h.Format != FormatName:
		return formatErr("format is %q, want %q", h.Format, FormatName)
	case h.ModelID == "" || len(h.ModelID) > 128:
		return formatErr("model_id missing or too long")
	case h.Dim < 8 || h.Dim > maxDim || h.Dim%8 != 0:
		return formatErr("dim %d: want a multiple of 8 in 8..%d", h.Dim, maxDim)
	case h.VocabSize < 1 || h.VocabSize > maxVocab:
		return formatErr("vocab_size %d outside 1..%d", h.VocabSize, maxVocab)
	case h.VocabBytes < h.VocabSize*2 || h.VocabBytes > maxVocabBytes:
		return formatErr("vocab_bytes %d outside %d..%d", h.VocabBytes, h.VocabSize*2, maxVocabBytes)
	case h.SourceDType != "F16" && h.SourceDType != "F32":
		return formatErr("source_dtype %q: want F16 or F32", h.SourceDType)
	case h.MaxLength < 1 || h.MaxLength > maxEncodeLength:
		return formatErr("max_length %d outside 1..%d", h.MaxLength, maxEncodeLength)
	case h.MedianTokenLength < 1 || h.MedianTokenLength > maxTokenBytes:
		return formatErr("median_token_length %d outside 1..%d", h.MedianTokenLength, maxTokenBytes)
	}
	t := &h.Tokenizer
	switch {
	case t.Model != "WordPiece":
		return formatErr("tokenizer model %q: only WordPiece is supported", t.Model)
	case t.PreTokenizer != "BertPreTokenizer":
		return formatErr("pre_tokenizer %q: only BertPreTokenizer is supported", t.PreTokenizer)
	case t.Normalizer.Type != "BertNormalizer":
		return formatErr("normalizer %q: only BertNormalizer is supported", t.Normalizer.Type)
	case t.UnkToken == "":
		return formatErr("unk_token missing")
	case t.ContinuingSubwordPrefix == "" || len(t.ContinuingSubwordPrefix) > 16:
		return formatErr("continuing_subword_prefix missing or too long")
	case t.MaxInputCharsPerWord < 1 || t.MaxInputCharsPerWord > maxWordChars:
		return formatErr("max_input_chars_per_word %d outside 1..%d", t.MaxInputCharsPerWord, maxWordChars)
	case t.TruncationMaxLength < 0 || t.TruncationMaxLength > maxEncodeLength:
		return formatErr("truncation_max_length %d outside 0..%d", t.TruncationMaxLength, maxEncodeLength)
	case len(t.AddedTokens) > maxAddedTokens:
		return formatErr("%d added tokens, limit %d", len(t.AddedTokens), maxAddedTokens)
	}
	for _, at := range t.AddedTokens {
		if at.ID < 0 || at.ID >= h.VocabSize || at.Content == "" || !utf8.ValidString(at.Content) {
			return formatErr("added token %d %q is invalid", at.ID, at.Content)
		}
	}
	return nil
}

func decodeVocab(block []byte, n int) ([]string, error) {
	vocab := make([]string, 0, n)
	for i := 0; i < n; i++ {
		l, k := binary.Uvarint(block)
		if k <= 0 || l == 0 || l > maxTokenBytes || int(l) > len(block)-k {
			return nil, formatErr("vocabulary entry %d is malformed", i)
		}
		vocab = append(vocab, string(block[k:k+int(l)]))
		block = block[k+int(l):]
	}
	if len(block) != 0 {
		return nil, formatErr("vocabulary block has %d trailing bytes", len(block))
	}
	return vocab, nil
}

// validateVocab checks the vocabulary against the header and returns the
// token -> id index the tokenizer is built from.
func validateVocab(vocab []string, h *Header) (map[string]int32, error) {
	if len(vocab) != h.VocabSize {
		return nil, formatErr("vocabulary has %d entries, header declares %d", len(vocab), h.VocabSize)
	}
	index := make(map[string]int32, len(vocab))
	for i, tok := range vocab {
		if tok == "" || len(tok) > maxTokenBytes || !utf8.ValidString(tok) {
			return nil, formatErr("vocabulary entry %d is empty, too long or not UTF-8", i)
		}
		if _, dup := index[tok]; dup {
			return nil, formatErr("vocabulary entry %d %q is a duplicate", i, tok)
		}
		index[tok] = int32(i) // #nosec G115 -- bounded by maxVocab
	}
	if _, ok := index[h.Tokenizer.UnkToken]; !ok {
		return nil, formatErr("unk_token %q is not in the vocabulary", h.Tokenizer.UnkToken)
	}
	for _, at := range h.Tokenizer.AddedTokens {
		if vocab[at.ID] != at.Content {
			return nil, formatErr("added token %d is %q in the vocabulary, %q in the header", at.ID, vocab[at.ID], at.Content)
		}
	}
	return index, nil
}

func validateScales(scales []float32) error {
	for i, s := range scales {
		if s < 0 || math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			return formatErr("row %d has scale %v; scales must be finite and non-negative", i, s)
		}
	}
	return nil
}
