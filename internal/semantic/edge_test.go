package semantic

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Edge and negative cases for the tokenizer and the embedder (plan §9,
// concurrency and edge), and a fuzz target for the WordPiece tokenizer. The
// decoder's fuzz target is FuzzDecode in format_test.go.

// edgeQueries are inputs a user or an agent can send as a query.
func edgeQueries() map[string]string {
	return map[string]string{
		"empty":            "",
		"spaces":           "   \t\n  ",
		"stopwords":        "the a an of to and or is in on for with",
		"punctuation":      "!@#$%^&*()_+-=[]{};':\",./<>?\\|`~",
		"unicode punct":    "«»¿¡—…‽",
		"nul and controls": "\x00\x01\x02\x7f\u200b\ufeff",
		"invalid utf8":     "get\xff\xfe\xfduser\xc3",
		"lone surrogates":  "\xed\xa0\x80\xed\xbf\xbf",
		"10k-char word":    strings.Repeat("a", 10_000),
		"10k-char line":    strings.Repeat("payment ", 1250),
		"100KB query":      strings.Repeat("capture the payment for the user name ", 100_000/39+1),
		"100KB one word":   strings.Repeat("x", 100_000),
		"cjk":              strings.Repeat("日本語のテキスト", 500),
		"combining marks":  strings.Repeat("é̂̃", 2000),
		"dotted capital I": strings.Repeat("İ", 3000),
		"added tokens":     "[PAD][UNK] [PAD] x[UNK]y",
	}
}

// TestEdgeQueriesNeverPanicAndStayBounded: every edge query tokenises and
// embeds on both test models, within the max_length cap, to a well-formed
// vector, and quickly.
func TestEdgeQueriesNeverPanicAndStayBounded(t *testing.T) {
	small, _ := smallModel(t, true)
	for _, m := range []*Model{loadTiny(t), small} {
		for name, q := range edgeQueries() {
			start := time.Now()
			ids := m.TokenIDs(q)
			v := m.Embed(q)
			took := time.Since(start)
			if len(ids) > m.Header().MaxLength {
				t.Errorf("%s/%s: %d ids exceed max_length %d", m.ModelID(), name, len(ids), m.Header().MaxLength)
			}
			if len(v.Q) != m.Dim() || len(v.Bits) != m.Dim()/8 || v.Tokens != len(ids) {
				t.Errorf("%s/%s: vector %d/%d tokens %d, ids %d", m.ModelID(), name, len(v.Q), len(v.Bits), v.Tokens, len(ids))
			}
			if v.Tokens == 0 && v.Scale != 0 {
				t.Errorf("%s/%s: zero tokens but scale %v", m.ModelID(), name, v.Scale)
			}
			// A generous bound: the point is that a 100 KB input is cut
			// before it costs anything, not a benchmark.
			if took > 2*time.Second {
				t.Errorf("%s/%s took %s", m.ModelID(), name, took)
			}
		}
	}
}

// TestEdgeEmptyAndStopwordQueriesHaveNoNaN: no query gives a NaN scale, and
// one with no known token is the zero vector, with no sign bit set.
func TestEdgeEmptyAndStopwordQueriesHaveNoNaN(t *testing.T) {
	m := loadTiny(t)
	for _, q := range []string{"", " ", "\x00", "!!!"} {
		v := m.Embed(q)
		if v.Scale != v.Scale { // NaN
			t.Errorf("%q: NaN scale", q)
		}
		for _, b := range v.Bits {
			if v.Tokens == 0 && b != 0 {
				t.Errorf("%q: zero vector has sign bits %x", q, v.Bits)
				break
			}
		}
	}
}

// TestEdgeDimMismatchIsRefused: an asset whose dim differs from the pin is
// refused with ErrFormat, before any matrix is allocated.
func TestEdgeDimMismatchIsRefused(t *testing.T) {
	data := tinyBytes(t)
	for _, dim := range []int{8, 32, 256} {
		_, err := Decode(data, Expect{ModelID: "tiny-test-int8", Dim: dim})
		if !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "dim") {
			t.Errorf("dim %d: %v, want an ErrFormat naming dim", dim, err)
		}
	}
	// A header that lies about dim (resealed so the checksum passes) is a
	// size mismatch, also refused.
	bad := resealed(t, data, func(h map[string]any) { h["dim"] = 32 })
	if _, err := Decode(bad, Expect{}); !errors.Is(err, ErrFormat) {
		t.Errorf("header dim 32 over a dim-16 matrix: %v", err)
	}
	// And a model built from a mismatching asset by hand is refused too.
	a, err := Decode(data, Expect{})
	if err != nil {
		t.Fatal(err)
	}
	a.Header.Dim = 32
	if _, err := NewModel(a); !errors.Is(err, ErrFormat) {
		t.Errorf("NewModel with dim 32 over a dim-16 matrix: %v", err)
	}
}

// FuzzTokenizerEncode feeds arbitrary text to the WordPiece tokenizer of both
// test models. It must never panic; every id is in the vocabulary; the same
// text gives the same ids; truncation and max_length hold; and, with no
// truncation, words separated by a space tokenise independently.
func FuzzTokenizerEncode(f *testing.F) {
	for _, q := range edgeQueries() {
		if len(q) < 4096 {
			f.Add(q, "user")
		}
	}
	f.Add("getUserName", "a ab b")
	f.Add("Ångström straße", "İstanbul")
	f.Add("[PAD]x", "[UNK]")
	small, _ := smallModel(f, true)
	models := []*Model{loadTiny(f), small}
	f.Fuzz(func(t *testing.T, a, b string) {
		for _, m := range models {
			tok := m.Tokenizer()
			vocab := m.Header().VocabSize
			ids := tok.Encode(a)
			for _, id := range ids {
				if id < 0 || int(id) >= vocab {
					t.Fatalf("%s: id %d outside the vocabulary of %d for %q", m.ModelID(), id, vocab, a)
				}
			}
			if again := tok.Encode(a); !slices.Equal(ids, again) {
				t.Fatalf("%s: %q encodes to %v then %v", m.ModelID(), a, ids, again)
			}
			if lim := tok.cfg.TruncationMaxLength; lim > 0 && len(ids) > lim {
				t.Fatalf("%s: %d ids past truncation %d", m.ModelID(), len(ids), lim)
			}
			kept := m.TokenIDs(a)
			if len(kept) > m.Header().MaxLength || slices.Contains(kept, tok.unk) {
				t.Fatalf("%s: TokenIDs(%q) = %d ids (max %d), unknown kept: %v", m.ModelID(), a, len(kept), m.Header().MaxLength, slices.Contains(kept, tok.unk))
			}
			v := m.Embed(a)
			if len(v.Q) != m.Dim() || v.Tokens != len(kept) {
				t.Fatalf("%s: vector shape %d tokens %d for %d ids", m.ModelID(), len(v.Q), v.Tokens, len(kept))
			}
			if tok.cfg.TruncationMaxLength == 0 && utf8.ValidString(a) && utf8.ValidString(b) {
				joined := tok.Encode(a + " " + b)
				parts := append(tok.Encode(a), tok.Encode(b)...)
				if !slices.Equal(joined, parts) {
					t.Fatalf("%s: Encode(%q + \" \" + %q) = %v, but the parts give %v", m.ModelID(), a, b, joined, parts)
				}
			}
		}
	})
}
