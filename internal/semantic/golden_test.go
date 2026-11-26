package semantic

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// The golden files were produced by the reference implementation
// (model2vec 0.7.0, tokenizers 0.22.2), one sentence per encode call. A
// vector of null is a case where the reference returns NaN: model2vec adds
// 1e-32 to the norm in the embedding's own dtype, which underflows to zero in
// float16, so a text whose only tokens have all-zero rows divides 0 by 0.
// The Go embedder returns the zero vector there.
type goldenFile struct {
	Model2Vec         string       `json:"model2vec"`
	Tokenizers        string       `json:"tokenizers"`
	MedianTokenLength int          `json:"median_token_length"`
	Cases             []goldenCase `json:"cases"`
}

type goldenCase struct {
	Text      string    `json:"text"`
	EncodeIDs []int32   `json:"encode_ids"`
	IDs       []int32   `json:"ids"`
	Vector    []float64 `json:"vector"`
}

func loadGolden(t testing.TB, path string) goldenFile {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var g goldenFile
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) == 0 {
		t.Fatalf("%s has no cases", path)
	}
	return g
}

func loadTiny(t testing.TB) *Model {
	t.Helper()
	m, err := Load(filepath.Join("testdata", "tiny.glsm"), Expect{ModelID: "tiny-test-int8", Dim: 16})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func dequantize(v Vector) []float64 {
	out := make([]float64, len(v.Q))
	for i, q := range v.Q {
		out[i] = float64(q) * float64(v.Scale)
	}
	return out
}

func cosine(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// parity is what checkGolden measured.
type parity struct {
	worstCos   float64
	worstText  string
	maxAbsDiff float64
}

// checkGolden asserts exact token ids for every case and a cosine of at
// least minCos between the Go vector and the reference vector.
func checkGolden(t *testing.T, m *Model, g goldenFile, minCos float64) parity {
	t.Helper()
	if g.MedianTokenLength != m.Header().MedianTokenLength {
		t.Errorf("median_token_length: asset %d, reference %d", m.Header().MedianTokenLength, g.MedianTokenLength)
	}
	p := parity{worstCos: 2}
	for i, c := range g.Cases {
		if got := m.Tokenizer().Encode(c.Text); !slices.Equal(got, c.EncodeIDs) {
			t.Errorf("case %d %q: Encode ids\n got %v\nwant %v", i, c.Text, got, c.EncodeIDs)
			continue
		}
		if got := m.TokenIDs(c.Text); !slices.Equal(got, c.IDs) {
			t.Errorf("case %d %q: pooled ids\n got %v\nwant %v", i, c.Text, got, c.IDs)
			continue
		}
		v := m.Embed(c.Text)
		got := dequantize(v)
		ref := c.Vector
		zeroRef := ref == nil
		if !zeroRef {
			zeroRef = true
			for _, x := range ref {
				if x != 0 {
					zeroRef = false
				}
			}
		}
		if zeroRef {
			for _, q := range v.Q {
				if q != 0 {
					t.Errorf("case %d %q: reference is the zero vector, Go is not: %v", i, c.Text, v.Q)
					break
				}
			}
			continue
		}
		if len(ref) != m.Dim() {
			t.Fatalf("case %d: reference has %d dims, model %d", i, len(ref), m.Dim())
		}
		cs := cosine(got, ref)
		if cs < p.worstCos {
			p.worstCos, p.worstText = cs, c.Text
		}
		for j := range ref {
			p.maxAbsDiff = math.Max(p.maxAbsDiff, math.Abs(got[j]-ref[j]))
		}
		if cs < minCos {
			t.Errorf("case %d %q: cosine(go, reference) = %.6f, want >= %.4f", i, c.Text, cs, minCos)
		}
	}
	return p
}

// TestWordPieceMatchesReference checks the tokenizer and the embedder
// against the reference implementation on ~300 varied strings, using the
// tiny synthetic model in testdata (which exercises truncation, a small
// max_input_chars_per_word, normalised and raw added tokens, single_word
// tokens and a zero row).
func TestWordPieceMatchesReference(t *testing.T) {
	m := loadTiny(t)
	g := loadGolden(t, filepath.Join("testdata", "tiny-golden.json"))
	p := checkGolden(t, m, g, 0.999)
	// Each component's error is bounded by the row quantisation (half a
	// step of 1/127 of the row's largest value, averaged over the pooled
	// rows) plus half a step of the output quantisation, both relative to a
	// unit vector, plus the reference's own float16 rounding.
	const tol = 0.02
	if p.maxAbsDiff > tol {
		t.Errorf("largest component difference %.5f exceeds %.3f", p.maxAbsDiff, tol)
	}
	t.Logf("%d cases; worst cosine %.6f (%q); largest component difference %.5f", len(g.Cases), p.worstCos, p.worstText, p.maxAbsDiff)
}

// TestRealModelMatchesReference is the parity check on a real asset. It runs
// only when GRAPHLUME_SEMANTIC_MODEL names a glsm/1 asset and
// GRAPHLUME_SEMANTIC_GOLDENS names a directory holding <model_id>.json
// golden files: neither the multi-megabyte asset nor its goldens are
// committed.
func TestRealModelMatchesReference(t *testing.T) {
	asset, dir := os.Getenv("GRAPHLUME_SEMANTIC_MODEL"), os.Getenv("GRAPHLUME_SEMANTIC_GOLDENS")
	if asset == "" || dir == "" {
		t.Skip("set GRAPHLUME_SEMANTIC_MODEL and GRAPHLUME_SEMANTIC_GOLDENS to run")
	}
	m, err := Load(asset, Expect{})
	if err != nil {
		t.Fatal(err)
	}
	name := m.ModelID()
	goldenName := map[string]string{"potion-code-16m-v2-int8": "potion-code-16m-v2.json", "potion-base-8m-int8": "potion-base-8m.json"}[name]
	if goldenName == "" {
		goldenName = name + ".json"
	}
	g := loadGolden(t, filepath.Join(dir, goldenName))
	p := checkGolden(t, m, g, 0.999)
	t.Logf("%s: %d cases; worst cosine %.6f (%q); largest component difference %.5f", name, len(g.Cases), p.worstCos, p.worstText, p.maxAbsDiff)
}

// tinyDigest hashes every byte of every vector the tiny model gives for the
// golden texts: Q, the Scale bits, the sign bits and the token count.
func tinyDigest(m *Model, texts []string) string {
	h := sha256.New()
	var u [4]byte
	for _, s := range texts {
		v := m.Embed(s)
		for _, q := range v.Q {
			h.Write([]byte{byte(q)})
		}
		binary.LittleEndian.PutUint32(u[:], math.Float32bits(v.Scale))
		h.Write(u[:])
		h.Write(v.Bits)
		binary.LittleEndian.PutUint32(u[:], uint32(v.Tokens)) // #nosec G115 -- test
		h.Write(u[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// tinyVectorsSHA256 pins the tiny model's vector bytes. It was computed on
// darwin/amd64 and reproduced on darwin/arm64; the same value on every
// GOARCH CI runs is the cross-architecture determinism check. If the
// embedder's arithmetic changes on purpose, update it.
const tinyVectorsSHA256 = "ce7a6c6fd5ce7632d6b0cffa5bbac58899c7179a6501b1b8a018836a33681b45"

// TestEmbeddingBytesIdenticalAcrossRuns embeds the golden texts in order,
// again in a shuffled order on a fresh model, and concurrently, and requires
// identical bytes every time and the pinned digest.
func TestEmbeddingBytesIdenticalAcrossRuns(t *testing.T) {
	g := loadGolden(t, filepath.Join("testdata", "tiny-golden.json"))
	texts := make([]string, len(g.Cases))
	for i, c := range g.Cases {
		texts[i] = c.Text
	}
	first := tinyDigest(loadTiny(t), texts)

	m := loadTiny(t)
	shuffled := slices.Clone(texts)
	rand.New(rand.NewSource(1)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	byText := map[string]Vector{}
	for _, s := range shuffled {
		byText[s] = m.Embed(s)
	}
	var wg sync.WaitGroup
	conc := make([]Vector, len(texts))
	for i, s := range texts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conc[i] = m.Embed(s)
		}()
	}
	wg.Wait()
	for i, s := range texts {
		a, b := byText[s], conc[i]
		if !slices.Equal(a.Q, b.Q) || a.Scale != b.Scale || !slices.Equal(a.Bits, b.Bits) {
			t.Fatalf("text %q: vectors differ between a shuffled and a concurrent run", s)
		}
	}
	if again := tinyDigest(m, texts); again != first {
		t.Fatalf("digest differs between runs: %s vs %s", first, again)
	}
	if first != tinyVectorsSHA256 {
		t.Errorf("tiny vector digest is %s, pinned %s", first, tinyVectorsSHA256)
	}
}
