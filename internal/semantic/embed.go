package semantic

import (
	"math"
	"unicode/utf8"
)

// Embedder turns text into a quantised vector. The static model is the only
// implementation today; a transformer backend would satisfy the same
// interface, so the store, the shortlist and the fusion never learn which
// one produced a vector.
type Embedder interface {
	// ModelID names the model; vectors from different models never mix.
	ModelID() string
	// Dim is the vector length.
	Dim() int
	// Embed returns the vector for text. It never fails: text with no
	// known token gives the zero vector (Vector.Tokens == 0).
	Embed(text string) Vector
}

// Vector is one quantised embedding.
//
// The float vector it stands for is Scale*Q[i]. For a normalising model
// Scale is 1/‖Q‖, so the dequantised vector has unit length and the cosine
// of two vectors is DotInt8(a.Q, b.Q)*a.Scale*b.Scale. Bits holds the sign
// of each component (bit i, least significant first, is set when Q[i] > 0)
// for the Hamming shortlist.
type Vector struct {
	Q      []int8
	Scale  float32
	Bits   []byte
	Tokens int
}

// Model is a loaded static embedding model.
type Model struct {
	header Header
	dim    int
	rows   []int8
	// fixed holds each row's scale as an integer, Scales[i] * 2^shift
	// rounded, so pooling is integer arithmetic in a fixed order and gives
	// the same bits on every architecture.
	fixed []int64
	shift int
	tok   *Tokenizer
}

var _ Embedder = (*Model)(nil)

// NewModel builds a model from a decoded asset (see Decode).
func NewModel(a *Asset) (*Model, error) {
	if err := validateHeader(&a.Header); err != nil {
		return nil, err
	}
	index, err := validateVocab(a.Vocab, &a.Header)
	if err != nil {
		return nil, err
	}
	if err := validateScales(a.Scales); err != nil {
		return nil, err
	}
	if len(a.Rows) != a.Header.VocabSize*a.Header.Dim || len(a.Scales) != a.Header.VocabSize {
		return nil, formatErr("matrix does not match the header")
	}
	m := &Model{
		header: a.Header,
		dim:    a.Header.Dim,
		rows:   a.Rows,
		fixed:  make([]int64, len(a.Scales)),
		tok:    newTokenizer(a.Vocab, index, a.Header.Tokenizer),
	}
	var maxScale float32
	for _, s := range a.Scales {
		maxScale = max(maxScale, s)
	}
	if maxScale > 0 {
		// The largest fixed-point scale lands in [2^30, 2^31), so a pooled
		// sum of MaxLength rows of |q| <= 127 stays below 2^51.
		_, exp := math.Frexp(float64(maxScale))
		m.shift = 31 - exp
		for i, s := range a.Scales {
			m.fixed[i] = int64(math.Round(math.Ldexp(float64(s), m.shift)))
		}
	}
	return m, nil
}

// Load reads, validates and builds the model at path.
func Load(path string, want Expect) (*Model, error) {
	a, err := ReadFile(path, want)
	if err != nil {
		return nil, err
	}
	return NewModel(a)
}

// ModelID implements Embedder.
func (m *Model) ModelID() string { return m.header.ModelID }

// Dim implements Embedder.
func (m *Model) Dim() int { return m.dim }

// Header returns the asset header the model was built from.
func (m *Model) Header() Header { return m.header }

// Tokenizer returns the model's tokenizer.
func (m *Model) Tokenizer() *Tokenizer { return m.tok }

// TokenIDs returns the ids model2vec's StaticModel.tokenize(text,
// max_length=MaxLength) pools: the text cut to MaxLength*MedianTokenLength
// characters, tokenised (with the tokenizer's own truncation), unknown
// tokens removed, then cut to MaxLength ids.
//
// model2vec encodes a list of sentences as one batch, and a tokenizer.json
// that configures padding pads the shorter ones with real token ids that are
// then averaged in, so upstream vectors can depend on the batch. This is the
// one-sentence behaviour, which does not.
func (m *Model) TokenIDs(text string) []int32 {
	if limit := m.header.MaxLength * m.header.MedianTokenLength; utf8.RuneCountInString(text) > limit {
		n := 0
		for i := range text {
			if n == limit {
				text = text[:i]
				break
			}
			n++
		}
	}
	ids := m.tok.Encode(text)
	kept := ids[:0]
	for _, id := range ids {
		if id != m.tok.unk {
			kept = append(kept, id)
		}
	}
	if len(kept) > m.header.MaxLength {
		kept = kept[:m.header.MaxLength]
	}
	return kept
}

// Embed implements Embedder: the mean of the token rows (model2vec's
// semantics), L2-normalised when the model says so, quantised to int8.
func (m *Model) Embed(text string) Vector {
	return m.EmbedIDs(m.TokenIDs(text))
}

// EmbedIDs pools already-tokenised ids. Ids outside the vocabulary are
// ignored.
func (m *Model) EmbedIDs(ids []int32) Vector {
	acc := make([]int64, m.dim)
	n := 0
	for _, id := range ids {
		if id < 0 || int(id) >= len(m.fixed) {
			continue
		}
		n++
		s := m.fixed[id]
		row := m.rows[int(id)*m.dim : int(id+1)*m.dim]
		for j, q := range row {
			acc[j] += s * int64(q)
		}
	}
	v := quantize(acc, m.header.Normalize)
	v.Tokens = n
	if n > 0 && !m.header.Normalize && v.Scale != 0 {
		// The unnormalised mean is acc / (n * 2^shift).
		v.Scale = float32(float64(v.Scale) / (float64(n) * math.Ldexp(1, m.shift)))
	}
	return v
}

// quantize maps an integer accumulator to int8 by symmetric max-abs scaling
// with round-half-away-from-zero, entirely in integers. The returned Scale is
// 1/‖Q‖ when normalize is set and maxabs/127 (in accumulator units)
// otherwise.
func quantize(acc []int64, normalize bool) Vector {
	dim := len(acc)
	v := Vector{Q: make([]int8, dim), Bits: make([]byte, (dim+7)/8)}
	var maxAbs int64
	for _, a := range acc {
		maxAbs = max(maxAbs, abs64(a))
	}
	if maxAbs == 0 {
		return v
	}
	var sumSq int64
	for i, a := range acc {
		num := 127 * a
		var q int64
		if num >= 0 {
			q = (2*num + maxAbs) / (2 * maxAbs)
		} else {
			q = (2*num - maxAbs) / (2 * maxAbs)
		}
		v.Q[i] = int8(q) // #nosec G115 -- |q| <= 127 by construction
		sumSq += q * q
		if q > 0 {
			v.Bits[i/8] |= 1 << (i % 8)
		}
	}
	if normalize {
		v.Scale = float32(1 / math.Sqrt(float64(sumSq)))
	} else {
		v.Scale = float32(float64(maxAbs) / 127)
	}
	return v
}

func abs64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
