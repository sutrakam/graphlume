package capability

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// # Generic interface dispatch is narrowed at query time
//
// Dispatch is not a resolve step: an implementation is reached from the
// callers of the interface member it implements, through IMPLEMENTS edges,
// when a question is asked. A call made on a `Repo<User>` cannot run the
// implementation declared `implements Repo<Order>` in Java, and listing it as
// reached is a false row. The parser keeps both argument lists on their
// references (migration 0045), and a caller is dropped from the expansion when
// every call it makes to the member is POSITIVELY incompatible with the
// implemented arguments, for that language:
//
//   - Java: generics are invariant, so two concrete arguments that differ
//     rule it out. A wildcard or a type variable is not concrete.
//   - C#: an interface may be declared variant (`out T`), which this index
//     does not read, so two reference types never rule it out; but variance
//     never applies to a value type, so a value type against any other
//     concrete argument does.
//   - TypeScript: typing is structural, so only two distinct primitive types
//     rule it out.
//
// An argument that is unknown, absent, or not plainly concrete never prunes:
// the expansion over-reports rather than hides a caller.

// TypeArgsIncompatible reports whether a call site written with the generic
// arguments site can never dispatch to an implementation of the same
// interface written with impl, in language. Both are canonical lists
// (parse.Reference.TypeArgs); "" is unknown and never incompatible.
func TypeArgsIncompatible(language, site, impl string) bool {
	if site == "" || impl == "" {
		return false
	}
	a, b := splitTypeArgs(site), splitTypeArgs(impl)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if argIncompatible(language, simpleTypeName(a[i]), simpleTypeName(b[i])) {
			return true
		}
	}
	return false
}

func argIncompatible(language, a, b string) bool {
	if language == "c_sharp" {
		a, b = csharpCanonical(a), csharpCanonical(b)
	}
	if a == b || !concreteType(a) || !concreteType(b) {
		return false
	}
	switch language {
	case "java":
		return true
	case "c_sharp":
		return csharpValueType(a) || csharpValueType(b)
	case "typescript", "tsx":
		return tsPrimitives[a] && tsPrimitives[b]
	}
	return false
}

// splitTypeArgs splits a canonical list at its top-level commas.
func splitTypeArgs(list string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(list); i++ {
		switch list[i] {
		case '<', '[', '(':
			depth++
		case '>', ']', ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, list[start:i])
				start = i + 1
			}
		}
	}
	return append(out, list[start:])
}

var qualifierPrefix = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\.`)

// simpleTypeName drops package and namespace qualifiers, so `java.util.List`
// and `List` compare equal: a qualified and an imported spelling of one type
// must never read as two types.
func simpleTypeName(arg string) string {
	return qualifierPrefix.ReplaceAllString(strings.TrimPrefix(arg, "global::"), "")
}

var (
	identToken = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)
	// typeVariable is the spelling generic parameters are conventionally given:
	// T, K, V2 in every language, TKey and TResult in C#.
	typeVariable = regexp.MustCompile(`^(?:[A-Z][0-9]?|T[A-Z][A-Za-z0-9]*)$`)
)

// concreteType is true for an argument that names types only: no wildcard,
// no inference placeholder, and no name spelled like a type variable.
func concreteType(arg string) bool {
	if arg == "" || strings.ContainsAny(arg, "?*&|") || strings.HasPrefix(arg, "_") {
		return false
	}
	for _, tok := range identToken.FindAllString(arg, -1) {
		if typeVariable.MatchString(tok) || tok == "extends" || tok == "super" || tok == "var" {
			return false
		}
	}
	return true
}

var csharpValueTypes = map[string]bool{
	"bool": true, "byte": true, "sbyte": true, "char": true, "short": true, "ushort": true,
	"int": true, "uint": true, "long": true, "ulong": true, "float": true, "double": true,
	"decimal": true, "nint": true, "nuint": true,
	"Boolean": true, "Byte": true, "SByte": true, "Char": true, "Int16": true, "UInt16": true,
	"Int32": true, "UInt32": true, "Int64": true, "UInt64": true, "Single": true, "Double": true,
	"Decimal": true, "IntPtr": true, "UIntPtr": true, "Guid": true, "DateTime": true,
	"TimeSpan": true, "DateTimeOffset": true,
}

func csharpValueType(arg string) bool { return csharpValueTypes[arg] }

// csharpAliases maps each C# keyword type to the framework type it names, so
// `int` and `Int32` (or `System.Int32`, once qualifiers are dropped) compare
// as the one type they are.
var csharpAliases = map[string]string{
	"bool": "Boolean", "byte": "Byte", "sbyte": "SByte", "char": "Char",
	"short": "Int16", "ushort": "UInt16", "int": "Int32", "uint": "UInt32",
	"long": "Int64", "ulong": "UInt64", "float": "Single", "double": "Double",
	"decimal": "Decimal", "nint": "IntPtr", "nuint": "UIntPtr",
	"object": "Object", "string": "String",
}

// csharpCanonical rewrites every keyword type in arg to its framework name.
func csharpCanonical(arg string) string {
	return identToken.ReplaceAllStringFunc(arg, func(tok string) string {
		if full, ok := csharpAliases[tok]; ok {
			return full
		}
		return tok
	})
}

var tsPrimitives = map[string]bool{
	"string": true, "number": true, "boolean": true, "bigint": true, "symbol": true,
}

// typeArgsReader is the optional half of Registry that reads the generic
// arguments behind an edge. Optional so test doubles without it still work;
// without it nothing is narrowed.
type typeArgsReader interface {
	TypeArgsAt(ctx context.Context, runID int64, path string, line int, names []string, supertype bool) (registry.TypeArgs, error)
	TypeArgsAtLines(ctx context.Context, runID int64, path string, lines []int, names []string, supertype bool) (map[int]registry.TypeArgs, error)
}

// typeNamesOf is the names a supertype reference to sym, or to the type
// declaring it, may be written as: its own name and its owner's.
func typeNamesOf(sym Symbol) []string {
	q := sym.FQN
	if i := strings.LastIndexByte(q, ':'); i >= 0 {
		q = q[i+1:]
	}
	segs := strings.FieldsFunc(q, func(r rune) bool { return r == '.' || r == '#' })
	if len(segs) >= 2 && segs[len(segs)-2] != sym.Name {
		return []string{sym.Name, segs[len(segs)-2]}
	}
	return []string{sym.Name}
}

// receiverIsOwner reports whether a call's recorded receiver type names one
// of owners, qualified or not, with or without its arguments.
func receiverIsOwner(recv string, owners []string) bool {
	if i := strings.IndexAny(recv, "<["); i >= 0 {
		recv = recv[:i]
	}
	if i := strings.LastIndexAny(recv, ".:"); i >= 0 {
		recv = recv[i+1:]
	}
	return recv != "" && slices.Contains(owners, recv)
}

// DispatchNarrowing is what the generic arguments say about the callers of an
// interface member reached from one implementation.
type DispatchNarrowing struct {
	// RuledOut are the direct callers every call of which is written with
	// arguments that rule the implementation out.
	RuledOut map[int64]bool
	// Kept are the remaining incoming caller edges, when RuledOut is not
	// empty; nil otherwise (nothing was narrowed).
	Kept []graph.Neighbour
	// Implemented are the distinct argument lists the implementation states
	// for the interface, one per IMPLEMENTS or EXTENDS edge, sorted; nil when
	// any of them is unknown.
	Implemented []string
	// Member is the interface member whose callers were narrowed.
	Member Symbol
	// Truncated is set when the graph cut the member's incoming neighbours
	// (Reason says why). A cut list is not the whole list, so nothing is
	// narrowed: the caller walks from the member as it would unnarrowed and
	// must carry the cut into its own report.
	Truncated bool
	Reason    string
}

// NarrowDispatch reads the generic arguments an implementation states for
// member (at implEdges, the evidence of every IMPLEMENTS or EXTENDS edge it
// has to member) and those of every call of member, and returns the callers
// they rule out. A type may state the same interface at several places with
// different arguments (C# `class C : IConv<int>, IConv<string>` over two
// lines), so a caller is ruled out only when the arguments of EVERY edge rule
// it out. An empty result when any edge's arguments or the call's are
// unknown, when there is no edge, when the registry cannot read arguments,
// when the member's incoming neighbours were cut, or when no caller is ruled
// out.
//
// kinds are the edge kinds a traversal rooted at member would walk. Kept
// holds every incoming edge of those kinds that is not from a ruled-out
// caller, subtype edges included: a sibling implementation of member stays a
// depth-1 neighbour, as it is in the unnarrowed walk.
func NarrowDispatch(ctx context.Context, deps Deps, runID int64, member Symbol, implEdges []model.Evidence,
	kinds []model.EdgeKind, minConf model.Confidence) (DispatchNarrowing, error) {
	var out DispatchNarrowing
	rd, ok := deps.Registry.(typeArgsReader)
	if !ok || runID == 0 || len(implEdges) == 0 || len(kinds) == 0 {
		return out, nil
	}
	// Every edge's arguments, deduplicated: one unknown edge rules nothing
	// out, since the caller may be the one it implements.
	var impls []registry.TypeArgs
	seenImpl := map[[2]string]bool{}
	for _, e := range implEdges {
		if e.FilePath == "" {
			return out, nil
		}
		impl, err := rd.TypeArgsAt(ctx, runID, e.FilePath, e.Range.Start.Line, typeNamesOf(member), true)
		if err != nil || !impl.Known {
			return out, err
		}
		if k := [2]string{impl.Language, impl.Args}; !seenImpl[k] {
			seenImpl[k] = true
			impls = append(impls, impl)
			out.Implemented = append(out.Implemented, impl.Args)
		}
	}
	sort.Strings(out.Implemented)
	out.Implemented = slices.Compact(out.Implemented)
	out.Member = member
	owners := typeNamesOf(member)[1:]
	callers, cut, why, err := NeighboursChecked(ctx, deps.Graph, member.ID, graph.Incoming, kinds, minConf)
	if err != nil {
		return out, fmt.Errorf("capability: callers of %s: %w", member.FQN, err)
	}
	if cut {
		return DispatchNarrowing{Implemented: out.Implemented, Member: member, Truncated: true, Reason: "callers of " + member.Name + ": " + why}, nil
	}
	// The arguments of every call edge, read one file at a time: a widely
	// used member has many callers in few files, and one read per edge would
	// cost a query per caller on every impact and tests question.
	lines := map[string][]int{}
	var files []string
	for _, c := range callers {
		if c.Kind != model.EdgeCalls || c.Evidence.FilePath == "" {
			continue
		}
		if _, ok := lines[c.Evidence.FilePath]; !ok {
			files = append(files, c.Evidence.FilePath)
		}
		lines[c.Evidence.FilePath] = append(lines[c.Evidence.FilePath], c.Evidence.Range.Start.Line)
	}
	sites := make(map[string]map[int]registry.TypeArgs, len(files))
	for _, f := range files {
		got, err := rd.TypeArgsAtLines(ctx, runID, f, lines[f], []string{member.Name}, false)
		if err != nil {
			return DispatchNarrowing{}, err
		}
		sites[f] = got
	}
	// A caller is ruled out only when EVERY edge it has to the member is a
	// call whose arguments are known and incompatible with EVERY argument
	// list the implementation states.
	compatible := make(map[int64]bool, len(callers))
	for _, c := range callers {
		if compatible[c.SymbolID] {
			continue
		}
		if c.Kind != model.EdgeCalls || c.Evidence.FilePath == "" {
			compatible[c.SymbolID] = true
			continue
		}
		site := sites[c.Evidence.FilePath][c.Evidence.Range.Start.Line]
		// The arguments are those of the receiver's type: they speak for
		// the interface only when the call is made on the interface itself,
		// not on a subtype the call was bound through.
		if !receiverIsOwner(site.Receiver, owners) {
			compatible[c.SymbolID] = true
			continue
		}
		if !site.Known || !incompatibleWithAll(site, impls) {
			compatible[c.SymbolID] = true
		}
	}
	for _, c := range callers {
		if !compatible[c.SymbolID] {
			if out.RuledOut == nil {
				out.RuledOut = make(map[int64]bool)
			}
			out.RuledOut[c.SymbolID] = true
		}
	}
	if len(out.RuledOut) == 0 {
		return out, nil
	}
	for _, c := range callers {
		if !out.RuledOut[c.SymbolID] {
			out.Kept = append(out.Kept, c)
		}
	}
	return out, nil
}

// incompatibleWithAll reports whether a call site's arguments rule out every
// argument list in impls (none empty), each read in its own language.
func incompatibleWithAll(site registry.TypeArgs, impls []registry.TypeArgs) bool {
	for _, impl := range impls {
		lang := site.Language
		if lang == "" {
			lang = impl.Language
		}
		if lang != impl.Language || !TypeArgsIncompatible(lang, site.Args, impl.Args) {
			return false
		}
	}
	return len(impls) > 0
}

// TargetDisplay is how a ruled-out note names the implementation asked
// about: its qualified name when the index has one.
func TargetDisplay(t Target) string {
	if _, qual, ok := strings.Cut(t.FQN, ":"); ok && qual != "" {
		return qual
	}
	if t.FQN != "" {
		return t.FQN
	}
	return t.Name
}

// maxRuledOutNames bounds the callers a ruled-out note names one by one.
const maxRuledOutNames = 10

// RuledOutNote is the line a report carries for the callers this narrowing
// left out, so a prune the arguments got wrong can be seen and checked:
// how many, of which member, by which implemented arguments, and their names
// (nameOf resolves an id; sorted, at most maxRuledOutNames, then a count).
// "" when nothing was ruled out.
func (n DispatchNarrowing) RuledOutNote(impl string, nameOf func(int64) string) string {
	if len(n.RuledOut) == 0 {
		return ""
	}
	names := make([]string, 0, len(n.RuledOut))
	for id := range n.RuledOut {
		names = append(names, nameOf(id))
	}
	sort.Strings(names)
	list := strings.Join(names, ", ")
	if len(names) > maxRuledOutNames {
		list = strings.Join(names[:maxRuledOutNames], ", ") + fmt.Sprintf(" and %d more", len(names)-maxRuledOutNames)
	}
	member := n.Member.Name
	if names := typeNamesOf(n.Member); len(names) == 2 {
		member = names[1] + "." + member
	} else if member == "" {
		member = "the interface member"
	}
	return fmt.Sprintf("%d caller(s) of %s were left out of the dispatch through %s: every call they make is written "+
		"with generic arguments that cannot hold an implementation of <%s> (%s). This is read from the arguments "+
		"as written; check these callers if an argument is a type variable the index took for a type.",
		len(names), member, impl, strings.Join(n.Implemented, "> or <"), list)
}

// NarrowedReach is what the kept callers of narrowed interface members reach,
// with depths counted from the interface member as a traversal rooted at it
// would count them: a kept caller is at depth 1. A caller's own confidence is
// its strongest edge to the member; what lies beyond is capped by the weakest
// kept edge, since the traversal does not say which caller it came through.
// traverse walks incoming edges from roots to a depth; it is not called with
// a depth below 1.
func NarrowedReach(narrowed []DispatchNarrowing, remaining int,
	traverse func([]int64, int) ([]graph.Node, error)) ([]graph.Node, error) {
	type kept struct {
		conf model.Confidence
		via  model.EdgeKind
	}
	callers := map[int64]kept{}
	var roots []int64
	weakest := model.Confidence("")
	for _, nw := range narrowed {
		for _, c := range nw.Kept {
			weakest = weakerConf(weakest, c.Confidence)
			k, seen := callers[c.SymbolID]
			if !seen {
				roots = append(roots, c.SymbolID)
			}
			if !seen || c.Confidence.Rank() > k.conf.Rank() {
				callers[c.SymbolID] = kept{conf: c.Confidence, via: c.Kind}
			}
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	out := make([]graph.Node, 0, len(roots))
	for _, id := range roots {
		out = append(out, graph.Node{SymbolID: id, Depth: 1, Via: callers[id].via, Confidence: callers[id].conf})
	}
	if remaining <= 1 || len(roots) == 0 {
		return out, nil
	}
	beyond, err := traverse(roots, remaining-1)
	if err != nil {
		return nil, err
	}
	for _, n := range beyond {
		if n.Depth == 0 {
			continue
		}
		n.Depth++
		n.Confidence = weakerConf(weakest, n.Confidence)
		out = append(out, n)
	}
	return out, nil
}

func weakerConf(a, b model.Confidence) model.Confidence {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	case a.Rank() <= b.Rank():
		return a
	default:
		return b
	}
}
