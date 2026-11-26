package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// Meta is what the upstream files do not say about themselves: which model
// this is and where it came from.
type Meta struct {
	ModelID        string
	UpstreamRepo   string
	UpstreamCommit string
	License        string
	MaxLength      int
}

// Convert reads an upstream model2vec directory (model.safetensors,
// tokenizer.json, config.json) and returns the glsm/1 asset bytes. The output
// depends only on the input bytes and meta.
func Convert(dir string, meta Meta) ([]byte, error) {
	st, err := os.ReadFile(filepath.Join(dir, "model.safetensors")) // #nosec G304 -- a release tool reading the directory its operator named
	if err != nil {
		return nil, err
	}
	tj, err := os.ReadFile(filepath.Join(dir, "tokenizer.json")) // #nosec G304 -- as above
	if err != nil {
		return nil, err
	}
	cfg, err := os.ReadFile(filepath.Join(dir, "config.json")) // #nosec G304 -- as above
	if err != nil {
		return nil, err
	}
	return ConvertBytes(st, tj, cfg, meta)
}

// ConvertBytes is Convert on in-memory files.
func ConvertBytes(safetensors, tokenizerJSON, configJSON []byte, meta Meta) ([]byte, error) {
	tensors, err := parseSafetensors(safetensors)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"weights", "mapping"} {
		if _, ok := tensors[name]; ok {
			return nil, fmt.Errorf("tensor %q present: vocabulary-quantised models are not supported", name)
		}
	}
	emb, ok := tensors["embeddings"]
	if !ok {
		return nil, errors.New(`safetensors has no "embeddings" tensor`)
	}
	if len(emb.Shape) != 2 {
		return nil, fmt.Errorf("embeddings has shape %v, want 2-D", emb.Shape)
	}
	rowsN, dim := emb.Shape[0], emb.Shape[1]

	tc, vocab, err := parseTokenizer(tokenizerJSON)
	if err != nil {
		return nil, err
	}
	if len(vocab) != rowsN {
		return nil, fmt.Errorf("vocabulary has %d tokens, embeddings has %d rows", len(vocab), rowsN)
	}
	var mc struct {
		Normalize *bool `json:"normalize"`
	}
	if err := json.Unmarshal(configJSON, &mc); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	if meta.MaxLength == 0 {
		meta.MaxLength = 512
	}

	values, err := emb.float64s()
	if err != nil {
		return nil, err
	}
	rows := make([]int8, rowsN*dim)
	scales := make([]float32, rowsN)
	for r := 0; r < rowsN; r++ {
		row := values[r*dim : (r+1)*dim]
		var maxAbs float64
		for _, x := range row {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return nil, fmt.Errorf("row %d has a non-finite value", r)
			}
			maxAbs = math.Max(maxAbs, math.Abs(x))
		}
		if maxAbs == 0 {
			continue
		}
		scales[r] = float32(maxAbs / 127)
		for j, x := range row {
			rows[r*dim+j] = int8(math.Round(x * 127 / maxAbs)) // #nosec G115 -- |x| <= maxAbs, so the value is in -127..127
		}
	}

	h := semantic.Header{
		ModelID:           meta.ModelID,
		UpstreamRepo:      meta.UpstreamRepo,
		UpstreamCommit:    meta.UpstreamCommit,
		License:           meta.License,
		SourceDType:       emb.DType,
		Dim:               dim,
		Normalize:         mc.Normalize != nil && *mc.Normalize,
		MaxLength:         meta.MaxLength,
		MedianTokenLength: medianTokenLength(vocab),
		Tokenizer:         tc,
	}
	return semantic.Encode(&semantic.Asset{Header: h, Vocab: vocab, Rows: rows, Scales: scales})
}

// medianTokenLength is model2vec's int(np.median([len(t) for t in tokens])),
// len counting code points.
func medianTokenLength(vocab []string) int {
	lens := make([]int, len(vocab))
	for i, t := range vocab {
		lens[i] = utf8.RuneCountInString(t)
	}
	sort.Ints(lens)
	n := len(lens)
	if n%2 == 1 {
		return lens[n/2]
	}
	return (lens[n/2-1] + lens[n/2]) / 2
}

type tensor struct {
	DType string `json:"dtype"`
	Shape []int  `json:"shape"`
	data  []byte
}

const maxSafetensorsHeader = 100 << 20

// parseSafetensors reads the safetensors container: a little-endian u64
// header length, a JSON header naming each tensor's dtype, shape and byte
// range, then the data. It checks every range against the file and every
// size against the dtype and shape.
func parseSafetensors(b []byte) (map[string]tensor, error) {
	if len(b) < 8 {
		return nil, errors.New("safetensors: file too short")
	}
	n := binary.LittleEndian.Uint64(b)
	if n == 0 || n > maxSafetensorsHeader || n > uint64(len(b)-8) { // #nosec G115 -- len(b) >= 8 here
		return nil, fmt.Errorf("safetensors: header length %d is invalid", n)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b[8:8+n], &raw); err != nil {
		return nil, fmt.Errorf("safetensors header: %w", err)
	}
	data := b[8+n:]
	out := make(map[string]tensor, len(raw))
	for name, msg := range raw {
		if name == "__metadata__" {
			continue
		}
		var t struct {
			DType   string   `json:"dtype"`
			Shape   []int    `json:"shape"`
			Offsets []uint64 `json:"data_offsets"`
		}
		dec := json.NewDecoder(bytes.NewReader(msg))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&t); err != nil {
			return nil, fmt.Errorf("safetensors tensor %q: %w", name, err)
		}
		if len(t.Offsets) != 2 || t.Offsets[0] > t.Offsets[1] || t.Offsets[1] > uint64(len(data)) {
			return nil, fmt.Errorf("safetensors tensor %q: data_offsets %v outside the %d data bytes", name, t.Offsets, len(data))
		}
		elem := map[string]uint64{"F16": 2, "BF16": 2, "F32": 4, "F64": 8, "I8": 1, "U8": 1, "I16": 2, "I32": 4, "I64": 8, "BOOL": 1}[t.DType]
		if elem == 0 {
			return nil, fmt.Errorf("safetensors tensor %q: unknown dtype %q", name, t.DType)
		}
		count := uint64(1)
		for _, d := range t.Shape {
			if d < 0 || (d > 0 && count > math.MaxUint32/uint64(d)) {
				return nil, fmt.Errorf("safetensors tensor %q: shape %v is invalid", name, t.Shape)
			}
			count *= uint64(d)
		}
		if count*elem != t.Offsets[1]-t.Offsets[0] {
			return nil, fmt.Errorf("safetensors tensor %q: %d bytes for shape %v of %s", name, t.Offsets[1]-t.Offsets[0], t.Shape, t.DType)
		}
		out[name] = tensor{DType: t.DType, Shape: t.Shape, data: data[t.Offsets[0]:t.Offsets[1]]}
	}
	return out, nil
}

func (t tensor) float64s() ([]float64, error) {
	switch t.DType {
	case "F32":
		out := make([]float64, len(t.data)/4)
		for i := range out {
			out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(t.data[4*i:])))
		}
		return out, nil
	case "F16":
		out := make([]float64, len(t.data)/2)
		for i := range out {
			out[i] = halfToFloat64(binary.LittleEndian.Uint16(t.data[2*i:]))
		}
		return out, nil
	}
	return nil, fmt.Errorf("embeddings dtype %s: want F16 or F32", t.DType)
}

// halfToFloat64 converts an IEEE 754 binary16 value exactly.
func halfToFloat64(h uint16) float64 {
	sign := 1.0
	if h&0x8000 != 0 {
		sign = -1
	}
	exp := int(h>>10) & 0x1f
	frac := float64(h & 0x3ff)
	switch exp {
	case 0:
		return sign * math.Ldexp(frac, -24)
	case 0x1f:
		if frac == 0 {
			return math.Inf(int(sign))
		}
		return math.NaN()
	}
	return sign * math.Ldexp(1024+frac, exp-25)
}

// parseTokenizer extracts what changes token ids from tokenizer.json and
// refuses anything this package does not reproduce.
func parseTokenizer(b []byte) (semantic.TokenizerConfig, []string, error) {
	var tj struct {
		AddedTokens []semantic.AddedToken `json:"added_tokens"`
		Normalizer  *struct {
			Type               string `json:"type"`
			CleanText          bool   `json:"clean_text"`
			HandleChineseChars bool   `json:"handle_chinese_chars"`
			StripAccents       *bool  `json:"strip_accents"`
			Lowercase          bool   `json:"lowercase"`
		} `json:"normalizer"`
		PreTokenizer *struct {
			Type string `json:"type"`
		} `json:"pre_tokenizer"`
		Truncation *struct {
			Direction string `json:"direction"`
			MaxLength int    `json:"max_length"`
			Stride    int    `json:"stride"`
		} `json:"truncation"`
		Model struct {
			Type                    string         `json:"type"`
			UnkToken                string         `json:"unk_token"`
			ContinuingSubwordPrefix string         `json:"continuing_subword_prefix"`
			MaxInputCharsPerWord    int            `json:"max_input_chars_per_word"`
			Vocab                   map[string]int `json:"vocab"`
		} `json:"model"`
	}
	var tc semantic.TokenizerConfig
	if err := json.Unmarshal(b, &tj); err != nil {
		return tc, nil, fmt.Errorf("tokenizer.json: %w", err)
	}
	switch {
	case tj.Model.Type != "WordPiece":
		return tc, nil, fmt.Errorf("tokenizer model %q: only WordPiece is supported", tj.Model.Type)
	case tj.Normalizer == nil || tj.Normalizer.Type != "BertNormalizer":
		return tc, nil, errors.New("tokenizer normalizer: only BertNormalizer is supported")
	case tj.PreTokenizer == nil || tj.PreTokenizer.Type != "BertPreTokenizer":
		return tc, nil, errors.New("tokenizer pre_tokenizer: only BertPreTokenizer is supported")
	}
	if tr := tj.Truncation; tr != nil {
		if tr.Direction != "Right" || tr.Stride != 0 || tr.MaxLength < 1 {
			return tc, nil, fmt.Errorf("tokenizer truncation %+v: only right truncation without stride is supported", *tr)
		}
		tc.TruncationMaxLength = tr.MaxLength
	}
	n := tj.Normalizer
	strip := n.Lowercase
	if n.StripAccents != nil {
		strip = *n.StripAccents
	}
	tc.Model = "WordPiece"
	tc.UnkToken = tj.Model.UnkToken
	tc.ContinuingSubwordPrefix = tj.Model.ContinuingSubwordPrefix
	tc.MaxInputCharsPerWord = tj.Model.MaxInputCharsPerWord
	tc.PreTokenizer = "BertPreTokenizer"
	tc.Normalizer = semantic.NormalizerConfig{
		Type: "BertNormalizer", CleanText: n.CleanText, HandleChineseChars: n.HandleChineseChars,
		StripAccents: strip, Lowercase: n.Lowercase,
	}
	tc.AddedTokens = append([]semantic.AddedToken{}, tj.AddedTokens...)
	sort.SliceStable(tc.AddedTokens, func(i, j int) bool { return tc.AddedTokens[i].ID < tc.AddedTokens[j].ID })

	// tokenizers' get_vocab() is the model vocabulary plus the added tokens;
	// model2vec's row i is the token with id i, so the ids must be dense.
	byID := map[int]string{}
	for tok, id := range tj.Model.Vocab {
		if prev, dup := byID[id]; dup {
			return tc, nil, fmt.Errorf("tokenizer vocab: id %d is both %q and %q", id, prev, tok)
		}
		byID[id] = tok
	}
	for _, at := range tc.AddedTokens {
		if prev, ok := byID[at.ID]; ok && prev != at.Content {
			return tc, nil, fmt.Errorf("added token %d %q collides with vocab token %q", at.ID, at.Content, prev)
		}
		byID[at.ID] = at.Content
	}
	vocab := make([]string, len(byID))
	for id, tok := range byID {
		if id < 0 || id >= len(vocab) {
			return tc, nil, fmt.Errorf("tokenizer vocab: ids are not dense (id %d of %d)", id, len(vocab))
		}
		vocab[id] = tok
	}
	return tc, vocab, nil
}
