package semantic

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Tokenizer reproduces a Hugging Face tokenizers pipeline of BertNormalizer,
// BertPreTokenizer and WordPiece, with added tokens, as encode(text,
// add_special_tokens=False) runs it: added tokens that are not normalised are
// split out of the raw text first, the rest is normalised, normalised added
// tokens are split out of that, and what remains is pre-tokenised and
// WordPiece-encoded. Truncation, when configured, keeps the first ids.
//
// It is safe for concurrent use.
type Tokenizer struct {
	cfg TokenizerConfig
	// words maps a whole-word token to its id; cont maps a continuation
	// token with its prefix removed ("##ing" is stored as "ing"), so a
	// lookup never has to build a string.
	words  map[string]int32
	cont   map[string]int32
	unk    int32
	raw    []addedPattern
	normed []addedPattern
}

type addedPattern struct {
	pattern    string
	id         int32
	singleWord bool
}

func newTokenizer(vocab []string, index map[string]int32, cfg TokenizerConfig) *Tokenizer {
	t := &Tokenizer{
		cfg:   cfg,
		words: make(map[string]int32, len(vocab)),
		cont:  make(map[string]int32, len(vocab)/2),
		unk:   index[cfg.UnkToken],
	}
	prefix := cfg.ContinuingSubwordPrefix
	for i, tok := range vocab {
		id := int32(i) // #nosec G115 -- bounded by maxVocab
		t.words[tok] = id
		if rest, ok := strings.CutPrefix(tok, prefix); ok && rest != "" {
			t.cont[rest] = id
		}
	}
	for _, at := range cfg.AddedTokens {
		p := addedPattern{pattern: at.Content, id: int32(at.ID), singleWord: at.SingleWord} // #nosec G115 -- bounded by maxVocab
		if at.Normalized {
			// tokenizers normalises a normalised added token's content
			// before matching it against normalised text.
			p.pattern = t.normalize(at.Content)
			if p.pattern == "" {
				continue
			}
			t.normed = append(t.normed, p)
		} else {
			t.raw = append(t.raw, p)
		}
	}
	return t
}

// Encode returns the token ids tokenizers' encode(text,
// add_special_tokens=False) returns, truncation included.
func (t *Tokenizer) Encode(text string) []int32 {
	limit := t.cfg.TruncationMaxLength
	ids := make([]int32, 0, 16)
	full := func() bool { return limit > 0 && len(ids) >= limit }
	splitAdded(text, t.raw, func(seg string, id int32) bool {
		if id >= 0 {
			ids = append(ids, id)
			return !full()
		}
		splitAdded(t.normalize(seg), t.normed, func(seg string, id int32) bool {
			if id >= 0 {
				ids = append(ids, id)
				return !full()
			}
			preTokenize(seg, func(word string) bool {
				ids = t.wordPiece(word, ids)
				return !full()
			})
			return !full()
		})
		return !full()
	})
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	return ids
}

// splitAdded walks text, calling emit with each added-token match (its id)
// and each stretch between matches (id -1), in order, until emit returns
// false. Matching is leftmost-longest and non-overlapping, as tokenizers'
// Aho-Corasick search is; a single_word token whose match touches a word
// character on either side is dropped without the search restarting inside
// it, which is what filtering tokenizers' match iterator does.
func splitAdded(text string, pats []addedPattern, emit func(string, int32) bool) bool {
	if len(pats) == 0 {
		return emit(text, -1)
	}
	start := 0 // first byte not yet emitted
	for i := 0; i < len(text); {
		best := -1
		for k, p := range pats {
			if strings.HasPrefix(text[i:], p.pattern) && (best < 0 || len(p.pattern) > len(pats[best].pattern)) {
				best = k
			}
		}
		if best < 0 {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		p := pats[best]
		end := i + len(p.pattern)
		if p.singleWord && (endsWithWordChar(text[:i]) || startsWithWordChar(text[end:])) {
			i = end
			continue
		}
		if i > start && !emit(text[start:i], -1) {
			return false
		}
		if !emit(p.pattern, p.id) {
			return false
		}
		start, i = end, end
	}
	if start < len(text) {
		return emit(text[start:], -1)
	}
	return true
}

func isWordChar(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

func endsWithWordChar(s string) bool {
	r, size := utf8.DecodeLastRuneInString(s)
	return size > 0 && isWordChar(r)
}

func startsWithWordChar(s string) bool {
	r, size := utf8.DecodeRuneInString(s)
	return size > 0 && isWordChar(r)
}

// normalize applies BertNormalizer in tokenizers' order: clean text, pad
// CJK ideographs, strip accents (NFD, then drop nonspacing marks), lowercase.
func (t *Tokenizer) normalize(s string) string {
	n := t.cfg.Normalizer
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return normalizeASCII(s, n)
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s { // an invalid byte decodes as U+FFFD, which clean text removes
		if n.CleanText {
			if r == 0 || r == utf8.RuneError || isControl(r) {
				continue
			}
			if isWhitespace(r) {
				r = ' '
			}
		}
		if n.HandleChineseChars && isChineseChar(r) {
			b.WriteByte(' ')
			b.WriteRune(r)
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if n.StripAccents {
		out = stripAccents(out)
	}
	if n.Lowercase {
		out = lowercase(out)
	}
	return out
}

func normalizeASCII(s string, n NormalizerConfig) string {
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if n.CleanText {
			if c == '\t' || c == '\n' || c == '\r' || c == ' ' {
				c = ' '
			} else if c < 0x20 || c == 0x7f {
				continue
			}
		}
		if n.Lowercase && 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf = append(buf, c)
	}
	return string(buf)
}

func stripAccents(s string) string {
	d := norm.NFD.String(s)
	var b strings.Builder
	b.Grow(len(d))
	for _, r := range d {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// lowercase applies Rust's char::to_lowercase rune by rune. The only
// unconditional multi-rune lowercase mapping in Unicode is U+0130.
func lowercase(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == 'İ' {
			b.WriteString("i̇")
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// isControl is tokenizers' is_control: tab, newline and carriage return
// count as whitespace; otherwise a code point in Cc, Cf, Co or Cs is a
// control character. An unassigned code point is not: the reference keeps
// it, and so does this.
func isControl(r rune) bool {
	switch r {
	case '\t', '\n', '\r':
		return false
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs)
}

// isWhitespace is tokenizers' is_whitespace: Unicode White_Space, which
// includes tab, newline and carriage return.
func isWhitespace(r rune) bool {
	return unicode.Is(unicode.White_Space, r)
}

// isChineseChar is the CJK ideograph test BERT and tokenizers share.
func isChineseChar(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF,
		r >= 0x3400 && r <= 0x4DBF,
		r >= 0x20000 && r <= 0x2A6DF,
		r >= 0x2A700 && r <= 0x2B73F,
		r >= 0x2B740 && r <= 0x2B81F,
		r >= 0x2B920 && r <= 0x2CEAF,
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0x2F800 && r <= 0x2FA1F:
		return true
	}
	return false
}

// isBertPunct is BertPreTokenizer's punctuation test: any ASCII
// punctuation character (which includes symbols such as $ + < = > ^ ` | ~)
// or a Unicode P* category.
func isBertPunct(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= '!' && r <= '/') || (r >= ':' && r <= '@') || (r >= '[' && r <= '`') || (r >= '{' && r <= '~')
	}
	return unicode.IsPunct(r)
}

// preTokenize is BertPreTokenizer: split on whitespace (dropped), then
// isolate every punctuation character as its own word.
func preTokenize(s string, emit func(string) bool) bool {
	start := -1
	for i, r := range s {
		switch {
		case isWhitespace(r):
			if start >= 0 {
				if !emit(s[start:i]) {
					return false
				}
				start = -1
			}
		case isBertPunct(r):
			if start >= 0 {
				if !emit(s[start:i]) {
					return false
				}
				start = -1
			}
			if !emit(s[i : i+utf8.RuneLen(r)]) {
				return false
			}
		default:
			if start < 0 {
				start = i
			}
		}
	}
	if start >= 0 {
		return emit(s[start:])
	}
	return true
}

// wordPiece appends the WordPiece encoding of one pre-tokenised word: greedy
// longest match, continuation pieces looked up with the prefix, and the
// whole word as one unknown token when it is too long or any piece fails.
func (t *Tokenizer) wordPiece(word string, ids []int32) []int32 {
	if utf8.RuneCountInString(word) > t.cfg.MaxInputCharsPerWord {
		return append(ids, t.unk)
	}
	mark := len(ids)
	for start := 0; start < len(word); {
		table := t.words
		if start > 0 {
			table = t.cont
		}
		end := len(word)
		found := false
		for end > start {
			if id, ok := table[word[start:end]]; ok {
				ids = append(ids, id)
				found = true
				break
			}
			_, size := utf8.DecodeLastRuneInString(word[start:end])
			end -= size
		}
		if !found {
			return append(ids[:mark], t.unk)
		}
		start = end
	}
	return ids
}
