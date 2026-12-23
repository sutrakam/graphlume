package search

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Weighted reciprocal rank fusion of seed candidate lists.
//
// Fusion merges RANKED LISTS that each found candidates a different way: a
// name match, bm25 full text, semantic similarity, graph proximity, the
// identifier names the calling agent guessed (agent_expansion). It
// decides an order and nothing else. Search rank is relevance, not proof, so
// a fused result never carries a confidence and fusion never changes one:
// whatever the graph reaches from a fused seed keeps its own edge confidence,
// and `exact` stays compiler-only.
//
// Everything is integer arithmetic, and ties are broken by fields that do not
// depend on input order, so the same candidates give the same bytes on every
// run and every architecture.
//
//	score(d) = (Σ_m W_m · S / (k + rank_m(d))) · β(d) / B
//
// with S = 10^9, k = 60, W_m and β in per-mille (B = 1000).

// Signal names one ranked list.
type Signal string

// The signals fusion knows.
const (
	SignalName     Signal = "name"
	SignalLexical  Signal = "lexical"
	SignalSemantic Signal = "semantic"
	SignalGraph    Signal = "graph"
	// SignalAgentExpansion ranks files by the identifier names the calling
	// agent guessed the code uses (the expand parameter). It is a lexical
	// signal from the caller's guesses, not from the query, so it weighs
	// less than the query's own words: ExpansionShare of them.
	SignalAgentExpansion Signal = "agent_expansion"
)

// Fusion constants.
const (
	// RRFK is the reciprocal-rank damping constant.
	RRFK = 60
	// RRFScale is S: the integer scale of one signal's contribution.
	RRFScale int64 = 1_000_000_000
	// PerMille is B, the unit of weights and of the structural multiplier.
	PerMille = 1000
	// MaxPerSignal is N: ranks beyond it do not count.
	MaxPerSignal = 100
	// BetaMin and BetaMax clamp the structural multiplier.
	BetaMin = 250
	BetaMax = 1250
	// ExpansionShare is the agent_expansion weight as per-mille of the
	// lexical weight. It is the plan's starting value (0.6x), not a tuned
	// one: no held-out run has measured another.
	ExpansionShare = 600
)

// Weights are per-signal weights in per-mille. A signal with no weight
// contributes nothing.
type Weights map[Signal]int

// Shape is what a query looks like, which decides the weights.
type Shape string

// Query shapes.
const (
	// ShapeIdent: a camelCase, snake_case or pkg.Func token, or a path.
	ShapeIdent Shape = "ident"
	// ShapeNL: prose with no code token.
	ShapeNL Shape = "nl"
	// ShapeMixed: anything else.
	ShapeMixed Shape = "mixed"
)

// QueryShape classifies a query. It is deterministic and looks only at the
// text: a query with any code-like token is ident; two or more plain words
// and nothing else is nl; the rest (one word, numbers, operators) is mixed.
func QueryShape(q string) Shape {
	words := 0
	other := false
	for _, f := range strings.Fields(q) {
		switch {
		case codeToken(f):
			return ShapeIdent
		case plainWord(f):
			words++
		default:
			other = true
		}
	}
	if words >= 2 && !other {
		return ShapeNL
	}
	return ShapeMixed
}

// codeToken reports whether one whitespace-separated token is spelled like
// code: camelCase, snake_case, a qualified name (pkg.Func, Type::m, a->b), a
// call (f()), or a file path.
func codeToken(f string) bool {
	t := strings.Trim(f, `"'`+"`"+`,;:!?()[]{}<>`)
	if t == "" {
		return false
	}
	if strings.Contains(f, "()") || strings.Contains(t, "::") || strings.Contains(t, "->") {
		return true
	}
	if strings.Contains(t, "/") && len(strings.Trim(t, "/")) > 0 {
		return true
	}
	runes := []rune(t)
	for i, r := range runes {
		if i == 0 {
			continue
		}
		prev := runes[i-1]
		// camelCase: a lower-case letter followed by an upper-case one.
		if unicode.IsUpper(r) && unicode.IsLower(prev) {
			return true
		}
		// snake_case: letters or digits on both sides of an underscore.
		if r == '_' && i+1 < len(runes) && isAlnum(prev) && isAlnum(runes[i+1]) {
			return true
		}
		// pkg.Func and file.ext: identifier characters on both sides of a dot
		// that is not the end of a sentence.
		if r == '.' && i+1 < len(runes) && isAlnum(prev) && isAlnum(runes[i+1]) {
			return true
		}
	}
	return false
}

// plainWord is a word of prose: letters, perhaps with an apostrophe or a
// hyphen inside and punctuation after.
func plainWord(f string) bool {
	t := strings.TrimRight(f, `.,;:!?"')`)
	t = strings.TrimLeft(t, `"'(`)
	if t == "" {
		return false
	}
	for _, r := range t {
		if !unicode.IsLetter(r) && r != '\'' && r != '-' {
			return false
		}
	}
	return true
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// WeightsFor returns the fusion weights for a query shape. With semantic
// search off the shape is mixed and the semantic weight is zero.
//
// They are the external spec's values, and they are what the recall eval
// (internal/semantic/eval) measured on the held-out half of the query sets:
// for the search tool's hybrid mode they pass the §8 ship criterion on every
// corpus (recall@5, lexical -> hybrid: GraphLume 37.5 -> 52.5,
// payment-platform 23.4 -> 87.5, the private corpus 28.8 -> 39.0). For the
// context pack no variant tried passed, so the pack's use of them is behind
// semantic.experimental_context. A change here needs a new held-out run,
// committed with its numbers.
//
// The agent_expansion weight is ExpansionShare of the lexical weight in every
// case: the caller's guessed names count for less than the query's own words.
func WeightsFor(shape Shape, semanticOn bool) Weights {
	var w Weights
	switch {
	case !semanticOn:
		w = Weights{SignalName: 1000, SignalLexical: 1000, SignalSemantic: 0, SignalGraph: 800}
	case shape == ShapeIdent:
		w = Weights{SignalName: 1000, SignalLexical: 1500, SignalSemantic: 500, SignalGraph: 1000}
	case shape == ShapeNL:
		w = Weights{SignalName: 1000, SignalLexical: 700, SignalSemantic: 1400, SignalGraph: 900}
	default:
		w = Weights{SignalName: 1000, SignalLexical: 1000, SignalSemantic: 1000, SignalGraph: 800}
	}
	w[SignalAgentExpansion] = w[SignalLexical] * ExpansionShare / PerMille
	return w
}

// Candidate is one seed candidate with its rank in each list that found it.
type Candidate struct {
	ID int64
	// Ranks are 1-based. An absent signal, a rank below 1 or one beyond
	// MaxPerSignal contributes nothing.
	Ranks map[Signal]int
	// Beta is the structural multiplier in per-mille; 0 means neutral
	// (1000). See StructuralMultiplier.
	Beta int
	// Tie-break fields.
	ExactName bool
	Exported  bool
	Path      string
	Line      int
}

// Fused is one fused result. It has no confidence field, by design.
type Fused struct {
	ID    int64 `json:"id"`
	Score int64 `json:"score"`
	// DiscoveryMode is the signals that found the candidate, sorted.
	DiscoveryMode []Signal `json:"discovery_mode"`
	// SignalRanks is each counted signal's rank; JSON encodes map keys in
	// sorted order.
	SignalRanks          map[Signal]int `json:"signal_ranks"`
	StructuralMultiplier int            `json:"structural_multiplier"`
}

// Fuse ranks cands by weighted RRF, best first. The input is not modified.
func Fuse(cands []Candidate, w Weights) []Fused {
	in := append([]Candidate(nil), cands...)
	sort.Slice(in, func(i, j int) bool { return in[i].ID < in[j].ID })

	type scored struct {
		c *Candidate
		f Fused
	}
	out := make([]scored, 0, len(in))
	for i := range in {
		c := &in[i]
		beta := c.Beta
		if beta == 0 {
			beta = PerMille
		}
		beta = clamp(beta, BetaMin, BetaMax)
		f := Fused{ID: c.ID, StructuralMultiplier: beta}
		var sum int64
		for _, s := range signalOrder {
			r, ok := c.Ranks[s]
			if !ok || r < 1 || r > MaxPerSignal {
				continue
			}
			if f.SignalRanks == nil {
				f.SignalRanks = make(map[Signal]int, len(c.Ranks))
				f.DiscoveryMode = make([]Signal, 0, len(c.Ranks))
			}
			f.SignalRanks[s] = r
			f.DiscoveryMode = append(f.DiscoveryMode, s)
			if wt := w[s]; wt > 0 {
				sum += int64(wt) * RRFScale / int64(RRFK+r)
			}
		}
		if len(f.DiscoveryMode) == 0 {
			continue
		}
		f.Score = sum * int64(beta) / PerMille
		out = append(out, scored{c: c, f: f})
	}
	// Sorted by index, stably, over the id-sorted input: the comparison is a
	// total order (ids are unique), so the result cannot depend on how the
	// caller ordered its candidates.
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		a, b := &out[i], &out[j]
		switch {
		case a.f.Score != b.f.Score:
			return cmp.Compare(b.f.Score, a.f.Score)
		case a.c.ExactName != b.c.ExactName:
			return boolFirst(a.c.ExactName)
		case a.c.Exported != b.c.Exported:
			return boolFirst(a.c.Exported)
		case a.c.Path != b.c.Path:
			return strings.Compare(a.c.Path, b.c.Path)
		case a.c.Line != b.c.Line:
			return cmp.Compare(a.c.Line, b.c.Line)
		}
		return cmp.Compare(a.c.ID, b.c.ID)
	})
	res := make([]Fused, len(out))
	for k, i := range order {
		res[k] = out[i].f
	}
	return res
}

// boolFirst orders true before false, for a pair already known to differ.
func boolFirst(a bool) int {
	if a {
		return -1
	}
	return 1
}

// signalOrder is every signal in sorted order: the order DiscoveryMode
// lists them in. A signal not named here is not counted.
var signalOrder = [...]Signal{SignalAgentExpansion, SignalGraph, SignalLexical, SignalName, SignalSemantic}

func clamp(v, lo, hi int) int { return max(lo, min(hi, v)) }

// Structure is what the structural multiplier looks at. Each field is a fact
// the index or the working tree states; a fusion site that cannot read one
// leaves it false, which is neutral.
//
// Nothing is ever penalised for having no callers: an empty caller list means
// unresolved, not absent, so ResolvedInbound false only withholds a boost.
// Nor is anything penalised as dead code: plan §11 allows that only where
// capability/deadcode proved it at compiler-proven confidence, and deadcode
// never grades a candidate exact (absence of evidence is not proof), so no
// such fact exists to read.
type Structure struct {
	// InWorkingDiff: the working-tree diff changes the candidate, or the
	// candidate is one resolved CALLS edge from a definition it changes, as
	// the handoff tool maps the diff onto indexed definitions. +150.
	InWorkingDiff bool
	// Exported and ResolvedInbound: an exported symbol that at least one
	// resolved edge points at. +100 only when both hold.
	Exported        bool
	ResolvedInbound bool
	// Deprecated means the declaration carries an explicit deprecation
	// marker (DeprecationMarker). -350. (Not written "Deprecated:" here, which
	// is itself the Go marker and would deprecate the field.)
	Deprecated bool
	// Vendored: vendored or generated code that is still indexed
	// (VendoredPath or GeneratedPath). -500.
	Vendored bool
}

// Structural adjustments, in per-mille of the neutral 1000.
const (
	betaWorkingDiff = 150
	betaUsedExport  = 100
	betaDeprecated  = -350
	betaVendored    = -500
)

// StructuralMultiplier is β for s: 1000, adjusted, clamped to [250, 1250].
func StructuralMultiplier(s Structure) int {
	b := PerMille
	if s.InWorkingDiff {
		b += betaWorkingDiff
	}
	if s.Exported && s.ResolvedInbound {
		b += betaUsedExport
	}
	if s.Deprecated {
		b += betaDeprecated
	}
	if s.Vendored {
		b += betaVendored
	}
	return clamp(b, BetaMin, BetaMax)
}

// Explicit deprecation markers (plan §11): an annotation or decorator line
// (@Deprecated, @warnings.deprecated, @deprecated), a Go "Deprecated:"
// paragraph, and a JSDoc or Javadoc @deprecated tag.
var (
	deprecatedAnnotation = regexp.MustCompile(`(?:^|\s)@(?:(?:java\.lang\.|kotlin\.)?Deprecated|(?:warnings\.|typing_extensions\.)?deprecated)\b`)
	deprecatedGoDoc      = regexp.MustCompile(`^//\s*Deprecated:`)
	deprecatedDocTag     = regexp.MustCompile(`(?:^|[\s*])@deprecated\b`)
)

// MaxHeaderLines bounds how far above a declaration, and into its leading
// annotations, DeprecationMarker reads.
const MaxHeaderLines = 40

// DeprecationMarker reports whether the declaration whose first line is
// lines[decl] carries an explicit deprecation marker. Only its header is
// read: the comment, annotation and decorator lines directly above it, with
// no blank line between, and the annotation or decorator lines it starts
// with. A word in prose, in a string or in the body is not a marker.
func DeprecationMarker(lines []string, decl int) bool {
	if decl < 0 || decl >= len(lines) {
		return false
	}
above:
	for i := decl - 1; i >= 0 && decl-i <= MaxHeaderLines; i-- {
		t := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(t, "@"):
			if deprecatedAnnotation.MatchString(t) {
				return true
			}
		case strings.HasPrefix(t, "//"):
			if deprecatedGoDoc.MatchString(t) || deprecatedDocTag.MatchString(t) {
				return true
			}
		case strings.HasPrefix(t, "/*"), strings.HasPrefix(t, "*"), strings.HasPrefix(t, "#"):
			if deprecatedDocTag.MatchString(t) {
				return true
			}
		default:
			break above
		}
	}
	for i := decl; i < len(lines) && i-decl < MaxHeaderLines; i++ {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, "@") {
			break
		}
		if deprecatedAnnotation.MatchString(t) {
			return true
		}
	}
	return false
}

// PathStructure is the Structure a candidate's path alone tells: vendored
// or generated. Every fusion site uses it, so the context pack and the
// search tool penalise the same paths.
func PathStructure(p string) Structure {
	return Structure{Vendored: VendoredPath(p) || GeneratedPath(p)}
}

// generatedMarkers are path fragments that mean "a tool wrote this".
//
// Path-only, lowercased, and deliberately conservative: a false positive costs
// an agent the source of a file it might have wanted, so the list holds only
// conventions that are near-universal in the ecosystems they come from.
//
// Discovery-time excludes (config.Defaults) already keep most of vendor/ and
// node_modules/ out of the index entirely; the entries here are the ones that
// survive indexing because they sit inside the source tree.
var generatedMarkers = []string{
	"/generated/", "/gen/", "/.gen/", "/vendor/", "/node_modules/",
	".pb.go", "_pb2.py", "_pb.go", ".pb.cc", ".pb.h",
	"_generated.", ".generated.", ".g.dart", ".g.cs", ".designer.cs",
	".min.js", ".min.css",
}

// GeneratedPath reports whether a path names machine-written source. The
// path is matched with a leading slash so a directory marker matches at the
// root as well as in the middle, and so "regenerated/" is not mistaken for
// "generated/".
func GeneratedPath(p string) bool {
	lower := "/" + strings.ToLower(p)
	for _, m := range generatedMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// ExactName reports whether name is one of query's identifier tokens,
// ignoring case: the query names the candidate outright. It is the first
// tie-break between equal scores (Candidate.ExactName).
func ExactName(query, name string) bool {
	if name == "" {
		return false
	}
	for _, tok := range strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	}) {
		if strings.EqualFold(tok, name) {
			return true
		}
	}
	return false
}

// VendoredPath reports whether a path is vendored or third-party code by
// its directories: vendor/, third_party/, node_modules/, bower_components/
// or jspm_packages/ at any depth, and external/ or extern/ at the repository
// root only. Each is matched as a whole segment. external and extern are
// ordinary first-party package names below the root (pkg/external/client.go
// is this repository's code), so only the top-level convention counts.
func VendoredPath(p string) bool {
	segs := strings.Split(strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(p, `\`, "/")), "/"), "/")
	for i, seg := range segs {
		switch seg {
		case "vendor", "third_party", "node_modules", "bower_components", "jspm_packages":
			return true
		case "external", "extern":
			if i == 0 && len(segs) > 1 {
				return true
			}
		}
	}
	return false
}
