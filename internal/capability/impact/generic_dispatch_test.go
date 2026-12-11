package impact

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// genericDispatch is the GX11 fixture: one interface member, one
// implementation of it declared with implArgs, and two callers of the
// interface member written with siteArgs and with implArgs. cron reaches the
// interface only through the first caller.
//
//	OrderRepo.save --IMPLEMENTS--> Repo.save    (`implements Repo<implArgs>`)
//	userJob        --CALLS-------> Repo.save    (receiver `Repo<siteArgs>`)
//	orderJob       --CALLS-------> Repo.save    (receiver `Repo<implArgs>`)
//	cron           --CALLS-------> userJob
func genericDispatch(t *testing.T, ext, implArgs, siteArgs string) (capability.Deps, int64) {
	t.Helper()
	return genericDispatchVia(t, ext, implArgs, siteArgs, "Repo")
}

// genericDispatchVia is genericDispatch with userJob's call made on a
// receiver of type siteRecv.
func genericDispatchVia(t *testing.T, ext, implArgs, siteArgs, siteRecv string) (capability.Deps, int64) {
	t.Helper()
	return genericDispatchWith(t, ext, implArgs, siteArgs, siteRecv, nil, nil)
}

// genericDispatchWith is genericDispatchVia with extra symbols and edges.
func genericDispatchWith(t *testing.T, ext, implArgs, siteArgs, siteRecv string,
	extraSyms []captest.Sym, extraEdges []captest.Edge) (capability.Deps, int64) {
	t.Helper()
	iface, impl := "repo/Repo"+ext, "repo/OrderRepo"+ext
	user, order, cron := "app/UserJob"+ext, "app/OrderJob"+ext, "app/Cron"+ext
	refs := realisticRefs
	refs.Named = []captest.NamedRef{
		{Name: "Repo", Path: impl, Line: 3, Kind: "reference.implementation", TypeArgs: implArgs, Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: user, Line: 10, TypeArgs: siteArgs, Receiver: siteRecv, Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: order, Line: 10, TypeArgs: implArgs, Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
	}
	syms := []captest.Sym{
		captest.S(1, "save", iface).WithFQN("repo.Repo#save").WithKind("method").Export(),
		captest.S(2, "save", impl).WithFQN("repo.OrderRepo#save").WithKind("method").Export(),
		captest.S(3, "userJob", user),
		captest.S(4, "orderJob", order),
		captest.S(5, "cron", cron),
	}
	edges := []captest.Edge{
		captest.E(2, 1).WithKind(model.EdgeImplements).At(impl, 3),
		captest.E(3, 1).At(user, 10),
		captest.E(4, 1).At(order, 10),
		captest.E(5, 3).At(cron, 4),
	}
	return captest.Build(t, append(syms, extraSyms...), append(edges, extraEdges...), refs)
}

func dispatchOf(t *testing.T, deps capability.Deps, runID int64) []string {
	t.Helper()
	rep, err := Analyze(context.Background(), deps, runID, "repo.OrderRepo#save")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	got := dispatchNames(rep.Dispatch)
	slices.Sort(got)
	return got
}

// TestGenericInterfaceDispatchPruned: a caller whose receiver's generic
// arguments can never hold this implementation is not reached through it, and
// neither is what reaches the interface only through that caller.
func TestGenericInterfaceDispatchPruned(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, ext, impl, site string }{
		{"java invariant", ".java", "Order", "User"},
		{"java qualified spelling still differs", ".java", "com.shop.Order", "com.shop.User"},
		{"csharp value type", ".cs", "Order,long", "Order,int"},
		{"typescript distinct primitives", ".ts", "string", "number"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			deps, runID := genericDispatch(t, tc.ext, tc.impl, tc.site)
			if got := dispatchOf(t, deps, runID); !slices.Equal(got, []string{"orderJob"}) {
				t.Fatalf("Dispatch = %v, want [orderJob]: userJob's %s<%s> cannot hold a %s<%s>",
					got, "Repo", tc.site, "Repo", tc.impl)
			}
		})
	}
}

// TestGenericDispatchUnknownArgsKept: an argument list the index did not read,
// on either side, or one that is not plainly concrete, never prunes.
func TestGenericDispatchUnknownArgsKept(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, ext, impl, site string }{
		{"site unknown", ".java", "Order", ""},
		{"implementation unknown", ".java", "", "User"},
		{"type variable", ".java", "Order", "T"},
		{"wildcard", ".java", "Order", "? extends Entity"},
		{"arity differs", ".java", "Order", "User,Long"},
		{"typescript structural", ".ts", "Order", "User"},
		{"language without rules", ".go", "Order", "User"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			deps, runID := genericDispatch(t, tc.ext, tc.impl, tc.site)
			if got := dispatchOf(t, deps, runID); !slices.Equal(got, []string{"cron", "orderJob", "userJob"}) {
				t.Fatalf("Dispatch = %v, want [cron orderJob userJob]", got)
			}
		})
	}
}

// TestCSharpVarianceNotPruned: a C# interface may be declared variant, which
// the index does not read, so two reference types never rule an
// implementation out (an IReader<object> may hold an IReader<string>).
func TestCSharpVarianceNotPruned(t *testing.T) {
	t.Parallel()
	for _, site := range []string{"object", "Entity"} {
		deps, runID := genericDispatch(t, ".cs", "string", site)
		if got := dispatchOf(t, deps, runID); !slices.Equal(got, []string{"cron", "orderJob", "userJob"}) {
			t.Fatalf("site %s: Dispatch = %v, want [cron orderJob userJob]", site, got)
		}
	}
}

// TestGenericDispatchThroughSubtypeKept: a call bound to the interface member
// through a subtype (`Keyed<User> k; k.save()`) carries the subtype's
// arguments, which say nothing about the interface's, so it never prunes.
func TestGenericDispatchThroughSubtypeKept(t *testing.T) {
	t.Parallel()
	for _, recv := range []string{"Keyed", "", "com.shop.Keyed"} {
		deps, runID := genericDispatchVia(t, ".java", "Order", "User", recv)
		if got := dispatchOf(t, deps, runID); !slices.Equal(got, []string{"cron", "orderJob", "userJob"}) {
			t.Fatalf("receiver %q: Dispatch = %v, want [cron orderJob userJob]", recv, got)
		}
	}
	// The interface written qualified is still the interface.
	deps, runID := genericDispatchVia(t, ".java", "Order", "User", "repo.Repo")
	if got := dispatchOf(t, deps, runID); !slices.Equal(got, []string{"orderJob"}) {
		t.Fatalf("receiver repo.Repo: Dispatch = %v, want [orderJob]", got)
	}
}

// TestGenericDispatchKeepsSiblingImplementations: narrowing one caller out
// changes nothing else. A sibling implementation of the interface member, and
// what reaches only it, stay in the dispatch section exactly as the unnarrowed
// walk from the interface member listed them.
func TestGenericDispatchKeepsSiblingImplementations(t *testing.T) {
	t.Parallel()
	sibling := func(impl, site string) []string {
		deps, runID := genericDispatchWith(t, ".java", impl, site, "Repo",
			[]captest.Sym{
				captest.S(6, "save", "repo/UserRepo.java").WithFQN("repo.UserRepo#save").WithKind("method").Export(),
				captest.S(7, "seed", "app/Seed.java"),
			},
			[]captest.Edge{
				captest.E(6, 1).WithKind(model.EdgeImplements).At("repo/UserRepo.java", 3),
				captest.E(7, 6).At("app/Seed.java", 5),
			})
		return dispatchOf(t, deps, runID)
	}
	unnarrowed := sibling("Order", "")
	if !slices.Contains(unnarrowed, "seed") {
		t.Fatalf("unnarrowed Dispatch = %v: fixture does not reach seed through the sibling", unnarrowed)
	}
	want := slices.DeleteFunc(slices.Clone(unnarrowed), func(n string) bool { return n == "userJob" || n == "cron" })
	if got := sibling("Order", "User"); !slices.Equal(got, want) {
		t.Fatalf("narrowed Dispatch = %v, want %v (the unnarrowed %v without userJob and cron)", got, want, unnarrowed)
	}
}

// cutCallersGraph reports the incoming neighbour list of one symbol as cut
// at the graph's ceiling, as a hub past it would be.
type cutCallersGraph struct {
	capability.Graph
	cut int64
}

func (g cutCallersGraph) NeighboursDetailed(ctx context.Context, id int64, dir graph.Direction,
	kinds []model.EdgeKind, minConf model.Confidence) (graph.NeighboursResult, error) {
	ns, err := g.Graph.Neighbours(ctx, id, dir, kinds, minConf)
	res := graph.NeighboursResult{Neighbours: ns}
	if id == g.cut && dir == graph.Incoming {
		res.Truncated, res.TruncatedReason = true, "neighbours capped at limit"
	}
	return res, err
}

// TestGenericDispatchCutCallersNotNarrowed: a caller list the graph cut is
// not the whole list, so it narrows nothing, and the report says it is cut.
func TestGenericDispatchCutCallersNotNarrowed(t *testing.T) {
	t.Parallel()
	deps, runID := genericDispatch(t, ".java", "Order", "User")
	deps.Graph = cutCallersGraph{Graph: deps.Graph, cut: 1}
	rep, err := Analyze(context.Background(), deps, runID, "repo.OrderRepo#save")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	got := dispatchNames(rep.Dispatch)
	slices.Sort(got)
	if !slices.Equal(got, []string{"cron", "orderJob", "userJob"}) {
		t.Errorf("Dispatch = %v, want [cron orderJob userJob]: a cut caller list rules nothing out", got)
	}
	if !rep.Truncated || !strings.Contains(rep.TruncatedReason, "callers of save") {
		t.Errorf("Truncated = %v (%q), want true naming the cut callers of save", rep.Truncated, rep.TruncatedReason)
	}
}

func TestTypeArgsIncompatibleRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		lang, site, impl string
		want             bool
	}{
		{"java", "User", "Order", true},
		{"java", "java.util.List<User>", "List<User>", false},
		{"java", "List<User>", "List<Order>", true},
		{"java", "User", "User", false},
		{"java", "E", "Order", false},
		{"c_sharp", "object", "int", true},
		{"c_sharp", "int?", "int", false}, // `?` is not plainly concrete
		{"c_sharp", "TKey", "int", false},
		{"c_sharp", "object", "string", false},
		// A keyword and its framework spelling are one type.
		{"c_sharp", "int", "System.Int32", false},
		{"c_sharp", "bool", "Boolean", false},
		{"c_sharp", "long", "Int64", false},
		{"c_sharp", "double", "System.Double", false},
		{"c_sharp", "int", "Int64", true},
		{"typescript", "string", "number", true},
		{"typescript", "string", "Foo", false},
		{"tsx", "boolean", "bigint", true},
		{"kotlin", "User", "Order", false},
		{"java", "", "Order", false},
	}
	for _, tc := range cases {
		if got := capability.TypeArgsIncompatible(tc.lang, tc.site, tc.impl); got != tc.want {
			t.Errorf("TypeArgsIncompatible(%s, %q, %q) = %v, want %v", tc.lang, tc.site, tc.impl, got, tc.want)
		}
	}
}

// TestGenericDispatchRuledOutIsReported: a caller left out because its
// generic arguments rule the implementation out is named in the report, with
// the arguments that ruled it out, so a wrong prune can be seen and checked.
func TestGenericDispatchRuledOutIsReported(t *testing.T) {
	t.Parallel()
	deps, runID := genericDispatch(t, ".java", "Order", "User")
	rep, err := Analyze(context.Background(), deps, runID, "repo.OrderRepo#save")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	found := false
	for _, c := range rep.Completeness.Caveats {
		if strings.Contains(c, "userJob") && strings.Contains(c, "<Order>") && strings.Contains(c, "save") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no caveat names the ruled-out caller userJob and the arguments <Order>: %q", rep.Completeness.Caveats)
	}
}

// TestGenericDispatchNarrowedStaysWithinMaxNodes: the walk from the kept
// callers of a narrowed interface shares the one MaxNodes budget with the
// walk from the unnarrowed roots; together they never return more.
func TestGenericDispatchNarrowedStaysWithinMaxNodes(t *testing.T) {
	t.Parallel()
	extraSyms := []captest.Sym{
		captest.S(10, "save", "repo/Saver.java").WithFQN("repo.Saver#save").WithKind("method").Export(),
	}
	extraEdges := []captest.Edge{captest.E(2, 10).WithKind(model.EdgeImplements).At("repo/OrderRepo.java", 4)}
	for i := int64(0); i < 5; i++ {
		extraSyms = append(extraSyms,
			captest.S(11+i, "saverCaller"+string(rune('A'+i)), "app/SaverCallers.java"),
			captest.S(21+i, "orderCaller"+string(rune('A'+i)), "app/OrderCallers.java"))
		extraEdges = append(extraEdges,
			captest.E(11+i, 10).At("app/SaverCallers.java", int(10+i)),
			captest.E(21+i, 4).At("app/OrderCallers.java", int(10+i)))
	}
	deps, runID := genericDispatchWith(t, ".java", "Order", "User", "Repo", extraSyms, extraEdges)
	const maxNodes = 6
	rep, err := AnalyzeWith(context.Background(), deps, runID, "repo.OrderRepo#save", Options{MaxNodes: maxNodes})
	if err != nil {
		t.Fatalf("AnalyzeWith: %v", err)
	}
	if len(rep.Dispatch) > maxNodes {
		t.Fatalf("Dispatch has %d rows %v, want at most MaxNodes=%d", len(rep.Dispatch), dispatchNames(rep.Dispatch), maxNodes)
	}
	if !rep.Truncated {
		t.Fatalf("Truncated = false with %d reachable dispatch rows and MaxNodes=%d", 11, maxNodes)
	}
}

// TestGenericDispatchEveryImplementsEdgeCounts: a type can state the same
// interface twice, at two places, with different arguments (C#
// `class OrderRepo :\n  IRepo<User>,\n  IRepo<Order>`). A caller is ruled out
// only when the arguments of EVERY such edge rule it out, whichever edge the
// graph lists first.
func TestGenericDispatchEveryImplementsEdgeCounts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                string
		first, second, site string
		want                []string
	}{
		// userJob calls on a Repo<int>; one of the two clauses is Repo<int>.
		{"matching clause second", "long", "int", "int", []string{"cron", "orderJob", "userJob"}},
		{"matching clause first", "int", "long", "int", []string{"cron", "orderJob", "userJob"}},
		// Neither clause can hold userJob's Repo<int>.
		{"no clause matches", "long", "short", "int", []string{"orderJob"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			deps, runID := genericDispatchTwice(t, tc.first, tc.second, tc.site)
			if got := dispatchOf(t, deps, runID); !slices.Equal(got, tc.want) {
				t.Fatalf("Dispatch = %v, want %v (clauses Repo<%s> and Repo<%s>, caller on Repo<%s>)",
					got, tc.want, tc.first, tc.second, tc.site)
			}
		})
	}
}

// genericDispatchTwice is the genericDispatch fixture in C# with OrderRepo
// implementing Repo twice: Repo<first> at line 3 and Repo<second> at line 4,
// two IMPLEMENTS edges to the same member. orderJob calls on a Repo<first>.
func genericDispatchTwice(t *testing.T, first, second, site string) (capability.Deps, int64) {
	t.Helper()
	impl, user, order, cron := "repo/OrderRepo.cs", "app/UserJob.cs", "app/OrderJob.cs", "app/Cron.cs"
	refs := realisticRefs
	refs.Named = []captest.NamedRef{
		{Name: "Repo", Path: impl, Line: 3, Kind: "reference.implementation", TypeArgs: first, Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "Repo", Path: impl, Line: 4, Kind: "reference.implementation", TypeArgs: second, Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: user, Line: 10, TypeArgs: site, Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: order, Line: 10, TypeArgs: first, Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
	}
	return captest.Build(t,
		[]captest.Sym{
			captest.S(1, "save", "repo/Repo.cs").WithFQN("repo.Repo#save").WithKind("method").Export(),
			captest.S(2, "save", impl).WithFQN("repo.OrderRepo#save").WithKind("method").Export(),
			captest.S(3, "userJob", user),
			captest.S(4, "orderJob", order),
			captest.S(5, "cron", cron),
		},
		[]captest.Edge{
			captest.E(2, 1).WithKind(model.EdgeImplements).At(impl, 3),
			captest.E(2, 1).WithKind(model.EdgeImplements).At(impl, 4),
			captest.E(3, 1).At(user, 10),
			captest.E(4, 1).At(order, 10),
			captest.E(5, 3).At(cron, 4),
		},
		refs)
}
