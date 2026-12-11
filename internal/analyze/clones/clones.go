// Package clones finds near-duplicate function bodies. Each body is reduced to
// a stream of normalised tokens (identifiers, literals and comments erased),
// cut into 5-token shingles and summarised by a K=64 MinHash signature. LSH
// banding over the signatures yields candidate pairs, and the estimated
// Jaccard similarity decides which are reported.
package clones

import (
	"hash/fnv"
	"sort"
	"strings"
	"unicode"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/generated"
)

const (
	// K is the number of MinHash functions in a signature.
	K = 64
	// Shingle is the token n-gram length.
	Shingle = 5
	// DefaultThreshold is the similarity a pair must reach to be listed.
	DefaultThreshold = 0.8
	// MinTokens is the smallest body worth comparing; shorter ones match by chance.
	MinTokens = 12

	// MaxBucket bounds the distinct bodies compared inside one LSH bucket.
	MaxBucket = 200
	// SignatureBytes is the index growth per function: K 64-bit minima.
	SignatureBytes = K * 8

	bands = 16 // rows per band = K/bands = 4
	rows  = K / bands
)

// Func is one function body to compare.
type Func struct {
	File string
	Name string
	Line int
	Body string
	// FileHead is the start of the containing file, used to skip generated code.
	FileHead []byte
}

// Pair is two near-duplicate functions and their estimated similarity.
type Pair struct {
	A, B       Func
	Similarity float64
}

var keywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`func function def fn class return if else elif for while switch case
		break continue go defer select chan map struct interface var let const val
		import package type range try catch except finally throw raise new
		in is not and or nil null None true false True False self this async await yield with`) {
		keywords[k] = true
	}
}

// Tokens normalises src: comments dropped, identifiers become "I", numbers
// "N", strings "S"; keywords and punctuation are kept.
func Tokens(src string) []string {
	var out []string
	r := []rune(src)
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '/' && i+1 < len(r) && r[i+1] == '/', c == '#':
			for i < len(r) && r[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			i += 2
			for i+1 < len(r) && !(r[i] == '*' && r[i+1] == '/') {
				i++
			}
			i += 2
		case c == '"' || c == '\'' || c == '`':
			q := c
			i++
			for i < len(r) && r[i] != q {
				if r[i] == '\\' && q != '`' {
					i++
				}
				i++
			}
			i++
			out = append(out, "S")
		case unicode.IsDigit(c):
			for i < len(r) && (unicode.IsLetter(r[i]) || unicode.IsDigit(r[i]) || r[i] == '.' || r[i] == '_') {
				i++
			}
			out = append(out, "N")
		case unicode.IsLetter(c) || c == '_' || c == '$':
			j := i
			for j < len(r) && (unicode.IsLetter(r[j]) || unicode.IsDigit(r[j]) || r[j] == '_' || r[j] == '$') {
				j++
			}
			w := string(r[i:j])
			if keywords[w] {
				out = append(out, w)
			} else {
				out = append(out, "I")
			}
			i = j
		default:
			out = append(out, string(c))
			i++
		}
	}
	return out
}

func h64(s string, seed uint64) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s)) // a hash.Hash never returns an error
	x := h.Sum64() ^ (seed * 0x9E3779B97F4A7C15)
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	return x
}

// Signature is the MinHash of the token 5-grams, or nil when the body is too short.
func Signature(body string) []uint64 {
	t := Tokens(body)
	if len(t) < MinTokens {
		return nil
	}
	sig := make([]uint64, K)
	for i := range sig {
		sig[i] = ^uint64(0)
	}
	for i := 0; i+Shingle <= len(t); i++ {
		g := strings.Join(t[i:i+Shingle], " ")
		for k := 0; k < K; k++ {
			if v := h64(g, uint64(k+1)); v < sig[k] {
				sig[k] = v
			}
		}
	}
	return sig
}

func sigKey(sig []uint64) string {
	var sb strings.Builder
	for _, v := range sig {
		for sh := 0; sh < 64; sh += 16 {
			sb.WriteRune(rune(v>>uint(sh)&0xffff) + 1)
		}
	}
	return sb.String()
}

func similarity(a, b []uint64) float64 {
	n := 0
	for i := range a {
		if a[i] == b[i] {
			n++
		}
	}
	return float64(n) / float64(len(a))
}

// Find returns pairs of functions whose similarity is at least threshold
// (DefaultThreshold when threshold <= 0), best first. Generated files and
// bodies under MinTokens are skipped; a pair within one file and line is not
// reported against itself.
func Find(fns []Func, threshold float64) []Pair {
	if threshold <= 0 {
		threshold = DefaultThreshold
	}
	type entry struct {
		f   Func
		sig []uint64
	}
	var es []entry
	for _, f := range fns {
		if len(f.FileHead) > 0 && generated.Parse(f.FileHead).Generated() {
			continue
		}
		if sig := Signature(f.Body); sig != nil {
			es = append(es, entry{f, sig})
		}
	}
	// Group identical signatures first: copies of one body (many identical
	// getters) collapse to one representative, so bucket work depends on the
	// number of distinct bodies, not on the number of copies.
	groups := map[string][]int{}
	var order []string
	for i, e := range es {
		k := sigKey(e.sig)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], i)
	}
	var out []Pair
	add := func(i, j int, s float64) {
		a, c := es[i], es[j]
		if a.f.File == c.f.File && a.f.Line == c.f.Line {
			return
		}
		out = append(out, Pair{a.f, c.f, s})
	}
	// Identical group: every member pairs with the first one (linear, not n^2).
	reps := make([]int, 0, len(order))
	for _, k := range order {
		g := groups[k]
		reps = append(reps, g[0])
		for _, m := range g[1:] {
			add(g[0], m, 1)
		}
	}
	seen := map[[2]int]bool{}
	for b := 0; b < bands; b++ {
		buckets := map[string][]int{}
		for _, i := range reps {
			k := sigKey(es[i].sig[b*rows : (b+1)*rows])
			buckets[k] = append(buckets[k], i)
		}
		for _, ids := range buckets {
			if len(ids) > MaxBucket {
				ids = ids[:MaxBucket]
			}
			for x := 0; x < len(ids); x++ {
				for y := x + 1; y < len(ids); y++ {
					key := [2]int{ids[x], ids[y]}
					if seen[key] {
						continue
					}
					seen[key] = true
					if s := similarity(es[ids[x]].sig, es[ids[y]].sig); s >= threshold {
						add(ids[x], ids[y], s)
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Similarity != out[j].Similarity {
			return out[i].Similarity > out[j].Similarity
		}
		if out[i].A.File != out[j].A.File {
			return out[i].A.File < out[j].A.File
		}
		return out[i].A.Line < out[j].A.Line
	})
	return out
}
