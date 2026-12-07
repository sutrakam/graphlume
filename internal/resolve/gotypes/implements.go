package gotypes

import (
	"go/types"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// implCandidate is a named type or interface declared in a repository file.
type implCandidate struct {
	named *types.Named
	iface *types.Interface // non-nil for an interface with methods
	ref   ObjRef

	// world is the package object the variant that collected this candidate
	// checked the package under test as: the plain package for its own files,
	// the test-augmented one for in-package tests and for an external test
	// checked against it. types.Implements compares named types by identity,
	// so a test type whose methods mention the package's own types implements
	// only the interfaces of the same world.
	world *types.Package
	// test is true for a declaration in a _test.go file.
	test bool
	// worldOnly marks a non-test declaration collected again from the
	// test-augmented package, for pairing with that world's test declarations
	// only: the plain package's copy is the one judged against everything else.
	worldOnly bool
}

// collectImplCandidates gathers the named types and non-empty interfaces a
// checked package declares in files that carry facts. The in-package test
// variant contributes what its test files declare, and its copy of the
// package's other declarations for pairing within that world (see
// implCandidate.world). world is the package object the variant checked the
// package under test as.
//
// A generic type is judged as instantiated with its own type parameters, T[P]:
// a non-generic interface cannot mention P, so T[P] implements it exactly when
// every instantiation does, and types.Implements is specified for an
// instantiated type (not for the bare generic one). A generic interface is
// skipped: which instantiation a type implements is not decided without
// choosing type arguments, and so is not a fact this pass can state.
func (l *loader) collectImplCandidates(u *unit, v variant, pkg, world *types.Package) {
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		tn, ok := scope.Lookup(name).(*types.TypeName)
		if !ok || tn.IsAlias() {
			continue
		}
		named, ok := tn.Type().(*types.Named)
		if !ok {
			continue
		}
		if tp := named.TypeParams(); tp.Len() > 0 {
			if _, isIface := named.Underlying().(*types.Interface); isIface {
				continue
			}
			args := make([]types.Type, tp.Len())
			for i := range args {
				args[i] = tp.At(i)
			}
			inst, err := types.Instantiate(nil, named, args, false)
			if err != nil {
				continue
			}
			if named, ok = inst.(*types.Named); !ok {
				continue
			}
		}
		p := l.pos(tn.Pos())
		rel, ok := l.repoFile[p.Filename]
		if !ok || !l.report[rel] {
			continue
		}
		test := strings.HasSuffix(rel, "_test.go")
		c := implCandidate{named: named, world: world, test: test, ref: ObjRef{
			File: rel, Line: p.Line, Col: p.Column - 1, Name: tn.Name(), Kind: model.KindClass,
		}}
		if v == varTest && !test {
			c.worldOnly = true
		}
		if it, ok := named.Underlying().(*types.Interface); ok {
			it.Complete()
			if !it.IsMethodSet() || it.NumMethods() == 0 {
				continue
			}
			c.iface = it
			c.ref.Kind = model.KindInterface
		}
		l.impl = append(l.impl, c)
	}
}

// implementations computes, for every named type and every non-empty
// interface the repository declares, whether T or *T implements the interface,
// and records the concrete methods that do the implementing.
//
// The pairs are filtered, never inferred: a pair is kept only when
// types.Implements says so AND no type involved is one this run does not
// really know (an invalid method signature would be "identical" to anything,
// and a promoted method could be shadowed by an unknown embedded type).
//
// Every candidate but the worldOnly copies is judged against every other, as
// the types of one package object are the same across the packages that import
// it. Then, within each test-augmented package (a world holding worldOnly
// copies), its test declarations are judged against that world's own
// declarations, which is where a fake in a _test.go file implements an
// interface whose methods mention the package's types. A pair both passes
// prove is recorded once.
func (l *loader) implementations() {
	seen := map[[2]string]bool{}
	var global []implCandidate
	worlds := map[*types.Package][]implCandidate{}
	// Only a world with both copies and a test declaration has a pair the
	// global pass may have missed.
	hasCopies, hasTest := map[*types.Package]bool{}, map[*types.Package]bool{}
	for _, c := range l.impl {
		if !c.worldOnly {
			global = append(global, c)
		}
		if c.world != nil {
			worlds[c.world] = append(worlds[c.world], c)
			if c.worldOnly {
				hasCopies[c.world] = true
			}
			if c.test {
				hasTest[c.world] = true
			}
		}
	}
	l.pairImpls(global, seen, nil)
	// In a stable order: by the first candidate's FQN, which is a file of the
	// package the world is.
	var ws [][]implCandidate
	for w, cs := range worlds {
		if hasCopies[w] && hasTest[w] {
			ws = append(ws, cs)
		}
	}
	sort.Slice(ws, func(i, j int) bool {
		return minFQN(ws[i]) < minFQN(ws[j])
	})
	for _, cs := range ws {
		l.pairImpls(cs, seen, func(t, i implCandidate) bool { return t.test || i.test })
	}
}

func minFQN(cs []implCandidate) string {
	m := ""
	for i, c := range cs {
		if f := c.ref.FQN(); i == 0 || f < m {
			m = f
		}
	}
	return m
}

// pairImpls judges every type of cands against every interface of cands,
// keeping a pair only when want (nil: all) admits it and seen has not had it.
func (l *loader) pairImpls(cands []implCandidate, seen map[[2]string]bool, want func(t, i implCandidate) bool) {
	var types_, ifaces []implCandidate
	for _, c := range cands {
		if c.iface != nil {
			ifaces = append(ifaces, c)
		} else {
			types_ = append(types_, c)
		}
	}
	key := func(c implCandidate) string { return c.ref.FQN() }
	sort.Slice(types_, func(i, j int) bool { return key(types_[i]) < key(types_[j]) })
	sort.Slice(ifaces, func(i, j int) bool { return key(ifaces[i]) < key(ifaces[j]) })

	type entry struct {
		c    implCandidate
		ptr  *types.Pointer
		mset *types.MethodSet // of *T: includes T's methods
		vset *types.MethodSet
	}
	entries := make([]entry, len(types_))
	byName := map[string][]int{}
	for i, c := range types_ {
		p := types.NewPointer(c.named)
		e := entry{c: c, ptr: p, mset: types.NewMethodSet(p), vset: types.NewMethodSet(c.named)}
		entries[i] = e
		for j := 0; j < e.mset.Len(); j++ {
			n := e.mset.At(j).Obj().Name()
			byName[n] = append(byName[n], i)
		}
	}

	for _, ic := range ifaces {
		if l.ctx.Err() != nil {
			return
		}
		it := ic.iface
		if l.ifaceTainted(it, 0) || l.isUnknown(it) {
			continue
		}
		rarest, rn := "", -1
		for i := 0; i < it.NumMethods(); i++ {
			n := it.Method(i).Name()
			if c := len(byName[n]); rn < 0 || c < rn {
				rarest, rn = n, c
			}
		}
		for _, ei := range byName[rarest] {
			e := entries[ei]
			if e.c.named == ic.named {
				continue
			}
			if want != nil && !want(e.c, ic) {
				continue
			}
			k := [2]string{key(e.c), key(ic)}
			if seen[k] {
				continue
			}
			byPtr := false
			if !types.Implements(e.c.named, it) {
				if !types.Implements(e.ptr, it) {
					continue
				}
				byPtr = true
			}
			set := e.vset
			recv := types.Type(e.c.named)
			if byPtr {
				set, recv = e.mset, e.ptr
			}
			im, ok := l.matchMethods(e.c, ic, it, set, recv)
			if !ok {
				continue
			}
			seen[k] = true
			im.PointerOnly = byPtr
			l.out.impls = append(l.out.impls, im)
			l.stats.Implementations++
			l.stats.ImplementationMethods += len(im.Methods)
		}
	}
}

// matchMethods pairs each interface method with the concrete method the type
// declares, applying the exactness guards. ok is false when the pair must be
// withheld.
func (l *loader) matchMethods(tc, ic implCandidate, it *types.Interface, set *types.MethodSet, recv types.Type) (Impl, bool) {
	im := Impl{Type: tc.ref, Iface: ic.ref}
	for i := 0; i < it.NumMethods(); i++ {
		m := it.Method(i)
		if l.isUnknown(m.Type()) {
			return Impl{}, false
		}
		sel := set.Lookup(m.Pkg(), m.Name())
		if sel == nil {
			return Impl{}, false
		}
		cf, ok := sel.Obj().(*types.Func)
		if !ok || l.isUnknown(cf.Type()) {
			return Impl{}, false
		}
		if n := len(sel.Index()); n > 1 {
			if l.promotionTainted(recv, n) {
				l.stats.WithheldTaint++
				return Impl{}, false
			}
			continue // promoted: the type implements it, the method is another type's
		}
		cref, repo, emit := l.objRef(cf.Origin())
		if !emit || !repo {
			continue
		}
		iref, repo, emit := l.interfaceMethodRef(ic, m)
		if !emit || !repo {
			continue
		}
		im.Methods = append(im.Methods, MethodImpl{Concrete: cref, Iface: iref})
	}
	sort.SliceStable(im.Methods, func(i, j int) bool {
		return im.Methods[i].Concrete.FQN() < im.Methods[j].Concrete.FQN()
	})
	return im, true
}

// interfaceMethodRef names the interface's method declaration. A method the
// interface got by embedding another interface is declared there, and that
// declaration is what the graph holds, so the reference follows it.
func (l *loader) interfaceMethodRef(ic implCandidate, m *types.Func) (ObjRef, bool, bool) {
	p := l.pos(m.Pos())
	rel, ok := l.repoFile[p.Filename]
	if !ok {
		return ObjRef{}, false, true
	}
	// The declaring interface, in whatever package it is: File and Line are
	// the declaration's, so Recv must be too, or the reference names a method
	// no symbol is. When it cannot be said, nothing is emitted rather than the
	// outer interface's name at another interface's line.
	recv := declaringInterface(ic.named, m)
	if recv == "" {
		return ObjRef{}, true, false
	}
	return ObjRef{File: rel, Line: p.Line, Col: p.Column - 1, Name: m.Name(), Recv: recv, Kind: model.KindMethod}, true, true
}

// declaringInterface finds the named interface whose declaration holds m, by
// following embedded interfaces; "" when it cannot say.
func declaringInterface(n *types.Named, m *types.Func) string {
	it, ok := n.Underlying().(*types.Interface)
	if !ok {
		return ""
	}
	for i := 0; i < it.NumExplicitMethods(); i++ {
		if it.ExplicitMethod(i).Pos() == m.Pos() {
			return n.Obj().Name()
		}
	}
	for i := 0; i < it.NumEmbeddeds(); i++ {
		if en, ok := types.Unalias(it.EmbeddedType(i)).(*types.Named); ok {
			if s := declaringInterface(en, m); s != "" {
				return s
			}
		}
	}
	return ""
}
