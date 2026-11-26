package semantic

import (
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestQuantisationBoundsAndSymmetry(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for trial := 0; trial < 500; trial++ {
		dim := 8 * (1 + rng.Intn(8))
		acc := make([]int64, dim)
		for i := range acc {
			acc[i] = rng.Int63n(1<<40) - 1<<39
		}
		if trial%7 == 0 {
			acc[rng.Intn(dim)] = 0
		}
		v := quantize(acc, true)
		neg := make([]int64, dim)
		for i, a := range acc {
			neg[i] = -a
		}
		w := quantize(neg, true)
		hitMax := false
		var sumSq int64
		for i, q := range v.Q {
			if q == -128 {
				t.Fatalf("component %d is -128; the quantiser is symmetric in -127..127", i)
			}
			if q == 127 || q == -127 {
				hitMax = true
			}
			if w.Q[i] != -q {
				t.Fatalf("quantize(-x)[%d] = %d, want %d", i, w.Q[i], -q)
			}
			if bit := v.Bits[i/8]>>(i%8)&1 == 1; bit != (q > 0) {
				t.Fatalf("sign bit %d is %v for component %d", i, bit, q)
			}
			// Each component is within half a step of the exact ratio.
			maxAbs := 0.0
			for _, a := range acc {
				maxAbs = math.Max(maxAbs, math.Abs(float64(a)))
			}
			if exact := 127 * float64(acc[i]) / maxAbs; math.Abs(exact-float64(q)) > 0.5+1e-9 {
				t.Fatalf("component %d: %d for exact %.4f", i, q, exact)
			}
			sumSq += int64(q) * int64(q)
		}
		if !hitMax {
			t.Fatal("the largest component did not map to +-127")
		}
		if v.Scale != w.Scale || v.Scale != float32(1/math.Sqrt(float64(sumSq))) {
			t.Fatalf("scale %v (negated %v) is not 1/|q|", v.Scale, w.Scale)
		}
	}

	// Ties round half away from zero, in both directions.
	v := quantize([]int64{254, 1, -1, 3, -3, 0, 0, 0}, false)
	if want := []int8{127, 1, -1, 2, -2, 0, 0, 0}; !slices.Equal(v.Q, want) {
		t.Errorf("rounding: got %v, want %v", v.Q, want)
	}
	if z := quantize(make([]int64, 8), true); z.Scale != 0 || slices.ContainsFunc(z.Q, func(q int8) bool { return q != 0 }) || z.Bits[0] != 0 {
		t.Errorf("the zero accumulator gave %+v", z)
	}
}

func TestEmbedMatchesFloatMean(t *testing.T) {
	for _, normalize := range []bool{true, false} {
		m, a := smallModel(t, normalize)
		for _, ids := range [][]int32{{2}, {2, 3, 4}, {6, 7, 6, 7, 5}, {0, 0}} {
			want := make([]float64, m.Dim())
			for _, id := range ids {
				for j := range want {
					want[j] += float64(a.Scales[id]) * float64(a.Rows[int(id)*m.Dim()+j]) / float64(len(ids))
				}
			}
			if normalize {
				var n float64
				for _, x := range want {
					n += x * x
				}
				for j := range want {
					want[j] /= math.Sqrt(n)
				}
			}
			v := m.EmbedIDs(ids)
			if v.Tokens != len(ids) {
				t.Errorf("Tokens = %d, want %d", v.Tokens, len(ids))
			}
			got := dequantize(v)
			var maxAbs float64
			for _, x := range want {
				maxAbs = math.Max(maxAbs, math.Abs(x))
			}
			for j := range want {
				// Output quantisation is half a step of maxAbs/127.
				if math.Abs(got[j]-want[j]) > maxAbs/254*1.01+1e-12 {
					t.Errorf("normalize=%v ids %v dim %d: got %.6f want %.6f", normalize, ids, j, got[j], want[j])
				}
			}
		}
	}
}

func TestEmbedEdgeCases(t *testing.T) {
	m := loadTiny(t)
	var e Embedder = m
	if e.ModelID() != "tiny-test-int8" || e.Dim() != 16 {
		t.Fatalf("model %s dim %d", e.ModelID(), e.Dim())
	}
	for _, s := range []string{"", "   ", "\x00\x01", "\u200b", "\xff\xfe"} {
		if v := m.Embed(s); v.Tokens != 0 || v.Scale != 0 {
			t.Errorf("%q: expected the zero vector, got %+v", s, v)
		}
	}
	// Ids outside the vocabulary are ignored, never a panic.
	if v := m.EmbedIDs([]int32{-1, 1 << 30}); v.Tokens != 0 {
		t.Errorf("out-of-range ids were pooled: %+v", v)
	}
	// A 100 KB text is cut to MaxLength*MedianTokenLength characters first.
	big := strings.Repeat("get user name ", 100_000/14)
	if ids := m.TokenIDs(big); len(ids) > m.Header().MaxLength {
		t.Errorf("%d ids exceed max_length %d", len(ids), m.Header().MaxLength)
	}
	// Invalid UTF-8 is cleaned like U+FFFD and does not join neighbours.
	if got, want := m.TokenIDs("get\xffuser"), m.TokenIDs("getuser"); !slices.Equal(got, want) {
		t.Errorf("invalid byte: %v, want %v", got, want)
	}
}

// TestNormalizerCases pins individual BertNormalizer behaviours, each
// confirmed against the reference tokenizer.
func TestNormalizerCases(t *testing.T) {
	m := loadTiny(t)
	for in, want := range map[string]string{
		"Ångström":    "angstrom",
		"İstanbul":    "istanbul",
		"naïve CAFÉ":  "naive cafe",
		"a\u200bb":    "ab",
		"x\x00y\x7fz": "xyz",
		"tab\tnl\n":   "tab nl ",
		" nbsp":       " nbsp",
		"中文":          " 中  文 ",
		"Ｆｕｌｌ":        "ｆｕｌｌ",
		"ΣΊΣΥΦΟΣ":     "σισυφοσ",
		"é":          "e",
		"͸":           "͸", // unassigned: kept, as the reference keeps it
		"private":    "private",
	} {
		if got := m.tok.normalize(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPreTokenizerSplitsPunctuationAndWhitespace(t *testing.T) {
	var got []string
	preTokenize("foo::bar(x)+=1 $y «z» é€ ok", func(w string) bool { got = append(got, w); return true })
	want := []string{"foo", ":", ":", "bar", "(", "x", ")", "+", "=", "1", "$", "y", "«", "z", "»", "é€", "ok"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestWordPieceLongestMatchAndUnknown(t *testing.T) {
	m, _ := smallModel(t, true)
	cases := map[string][]int32{
		"getusername": {1}, // "get" then "##user" is not in the vocabulary: the whole word is unknown
		"username":    {3, 4},
		"name":        {5},
		"ab":          {6, 7},
		"abb":         {6, 7, 7},
		"get user":    {2, 3},
		"zzz":         {1},
		"[PAD]":       {0},
		"x[PAD]":      {1, 0},
	}
	for in, want := range cases {
		if got := m.Tokenizer().Encode(in); !slices.Equal(got, want) {
			t.Errorf("Encode(%q) = %v, want %v", in, got, want)
		}
	}
	long := strings.Repeat("a", 101)
	if got := m.Tokenizer().Encode(long); !slices.Equal(got, []int32{1}) {
		t.Errorf("a word over max_input_chars_per_word: %v", got)
	}
	// model2vec drops the unknown token before pooling.
	if got := m.TokenIDs("zzz get"); !slices.Equal(got, []int32{2}) {
		t.Errorf("TokenIDs kept the unknown token: %v", got)
	}
}

// TestNormalizerHonoursItsSwitches covers the configurations the shipped
// models do not use, each confirmed against the reference BertNormalizer.
func TestNormalizerHonoursItsSwitches(t *testing.T) {
	lowerOnly := &Tokenizer{cfg: TokenizerConfig{Normalizer: NormalizerConfig{CleanText: true, HandleChineseChars: true, Lowercase: true}}}
	for in, want := range map[string]string{"İ": "i̇", "Ångström": "ångström", "ΣΑΣ": "σασ", "ǅ": "ǆ"} {
		if got := lowerOnly.normalize(in); got != want {
			t.Errorf("lowercase only: normalize(%q) = %q, want %q", in, got, want)
		}
	}
	none := &Tokenizer{}
	if in := "a\x00b\u200b中\tc"; none.normalize(in) != in {
		t.Errorf("every switch off changed %q to %q", in, none.normalize(in))
	}
	if in := "AbC\x00"; none.normalize(in) != in {
		t.Errorf("every switch off changed ASCII %q to %q", in, none.normalize(in))
	}
}
