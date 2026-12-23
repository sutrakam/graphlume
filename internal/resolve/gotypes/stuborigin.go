package gotypes

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"sync"
)

// A dependency that is not on the machine is a stub, and everything typed by it
// is an invalid type: the checker cannot say what `counter.Inc()` resolves to.
// It has still seen that counter was declared as the dependency's type, so the
// call leaves the repository, whatever Inc is. An invalid type keeps no trace of
// where it came from; this file recovers it from the declarations.
//
// origin is what is known of an expression (or type) the checker could not
// type. The values are ordered: what is built from several parts is as good as
// the worst of them.
type origin uint8

const (
	// originUnknown: may be the repository's own.
	originUnknown origin = iota
	// originGeneric: a type of a stubbed package instantiated with a repository
	// type. A method called on it is the dependency's; what comes out of it
	// (cache.Get(k), a ranged element) may be the repository's.
	originGeneric
	// originStub: a type of a stubbed package. Whatever is selected from it,
	// called on it or indexed out of it is outside the repository as well.
	originStub
	// originNone: nothing unknown in it; the checker typed it.
	originNone
)

// originStore keeps the origin of the declarations of checked packages, by the
// position go/types gives their objects, for the packages that import them. It
// holds only what is not originNone, so a run without stubs stores next to
// nothing.
type originStore struct {
	mu   sync.RWMutex
	at   map[token.Pos]origin
	in   map[token.Pos]*container // what is declared as a container (stubheld.go)
	pkgs map[*types.Package]bool  // packages with an entry
}

func (s *originStore) container(p token.Pos) *container {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.in[p]
}

func (s *originStore) get(p token.Pos) origin {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if o, ok := s.at[p]; ok {
		return o
	}
	return originNone
}

func (s *originStore) anyOf(pkgs []*types.Package) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range pkgs {
		if s.pkgs[p] {
			return true
		}
	}
	return false
}

func (s *originStore) put(pkg *types.Package, at map[token.Pos]origin, in map[token.Pos]*container) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at == nil {
		s.at, s.in, s.pkgs = map[token.Pos]origin{}, map[token.Pos]*container{}, map[*types.Package]bool{}
	}
	s.pkgs[pkg] = true
	for p, o := range at {
		s.at[p] = o
	}
	for p, c := range in {
		s.in[p] = c
	}
}

// outsideRepo reports whether an import path is outside every module of the
// repository. A path inside one can be stubbed too (a run that was stopped),
// and then the stub stands for repository code.
func (l *loader) outsideRepo(p string) bool {
	for _, m := range l.mods {
		if mp := m.file.Path; mp != "" && (p == mp || strings.HasPrefix(p, mp+"/")) {
			return false
		}
	}
	return true
}

// originDecl is how one name was declared: by a type, or by a value.
type originDecl struct {
	typ   ast.Expr
	val   ast.Expr
	index int  // which result of val, when tuple
	tuple bool // val is one call that yields several names
	elem  bool // the name is the key or the element of a range over val
}

// origins answers for one package.
type origins struct {
	l      *loader
	pkg    *types.Package
	info   *types.Info
	decls  map[token.Pos]originDecl
	clause map[types.Object]originDecl // a type switch's variable, per clause
	memo   map[token.Pos]origin
	hops   int // how deep stubheld.go is following a value
}

// newOrigins reads a checked package's declarations, or returns nil when
// nothing in it can be unknown. What importers can reach is stored for them.
func (l *loader) newOrigins(pkg *types.Package, files []*ast.File, info *types.Info, broken bool) *origins {
	if pkg == nil || !broken && !l.origins.anyOf(pkg.Imports()) {
		return nil
	}
	o := &origins{
		l: l, pkg: pkg, info: info, decls: map[token.Pos]originDecl{},
		clause: map[types.Object]originDecl{}, memo: map[token.Pos]origin{},
	}
	var outer []token.Pos
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok {
				o.read(fd.Type, &outer)
				if fd.Recv != nil {
					o.read(fd.Recv, nil)
				}
				if fd.Body != nil {
					o.read(fd.Body, nil)
				}
				continue
			}
			o.read(d, &outer)
		}
	}
	at, in := map[token.Pos]origin{}, map[token.Pos]*container{}
	for _, p := range outer {
		v := o.pos(p)
		if v == originNone {
			continue
		}
		at[p] = v
		if d := o.decls[p]; v == originGeneric && d.typ != nil {
			if c := o.containerType(d.typ); c != nil {
				in[p] = c
			}
		}
	}
	if len(at) > 0 {
		l.origins.put(pkg, at, in)
	}
	return o
}

// read collects the declarations under n; outer, when set, receives their
// positions.
func (o *origins) read(n ast.Node, outer *[]token.Pos) {
	add := func(p token.Pos, d originDecl) {
		o.decls[p] = d
		if outer != nil {
			*outer = append(*outer, p)
		}
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			for _, id := range n.Names {
				add(id.Pos(), originDecl{typ: n.Type})
			}
			if len(n.Names) == 0 {
				// An unnamed parameter or result is at its type, an embedded
				// field at the type's own name.
				add(n.Type.Pos(), originDecl{typ: n.Type})
				if id := calleeIdent(unstar(n.Type)); id != nil {
					add(id.Pos(), originDecl{typ: n.Type})
				}
			}
		case *ast.TypeSpec:
			add(n.Name.Pos(), originDecl{typ: n.Type})
		case *ast.ValueSpec:
			for i, id := range n.Names {
				if n.Type != nil {
					add(id.Pos(), originDecl{typ: n.Type})
				} else if d, ok := assigned(n.Values, len(n.Names), i); ok {
					add(id.Pos(), d)
				}
			}
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE {
				return true
			}
			for i, e := range n.Lhs {
				if id, ok := e.(*ast.Ident); ok && o.info.Defs[id] != nil {
					if d, ok := assigned(n.Rhs, len(n.Lhs), i); ok {
						add(id.Pos(), d)
					}
				}
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{n.Key, n.Value} {
				if id, ok := e.(*ast.Ident); ok && n.Tok == token.DEFINE {
					add(id.Pos(), originDecl{val: n.X, elem: true})
				}
			}
		case *ast.TypeSwitchStmt:
			as, ok := n.Assign.(*ast.AssignStmt)
			if !ok || len(as.Rhs) != 1 {
				return true
			}
			ta, ok := ast.Unparen(as.Rhs[0]).(*ast.TypeAssertExpr)
			if !ok {
				return true
			}
			for _, s := range n.Body.List {
				cc, ok := s.(*ast.CaseClause)
				if !ok {
					continue
				}
				if obj := o.info.Implicits[cc]; obj != nil {
					d := originDecl{val: ta.X}
					if len(cc.List) == 1 && !isNil(cc.List[0]) {
						d = originDecl{typ: cc.List[0]}
					}
					o.clause[obj] = d
				}
			}
		}
		return true
	})
}

func isNil(e ast.Expr) bool {
	id, ok := ast.Unparen(e).(*ast.Ident)
	return ok && id.Name == "nil"
}

func unstar(e ast.Expr) ast.Expr {
	if s, ok := ast.Unparen(e).(*ast.StarExpr); ok {
		return s.X
	}
	return e
}

// assigned is the declaration of the i-th of n names initialised by values.
func assigned(values []ast.Expr, n, i int) (originDecl, bool) {
	switch {
	case len(values) == n:
		return originDecl{val: values[i]}, true
	case len(values) == 1:
		return originDecl{val: values[0], index: i, tuple: true}, true
	}
	return originDecl{}, false
}

// pos is the origin of the object declared at p.
func (o *origins) pos(p token.Pos) origin {
	if v, ok := o.memo[p]; ok {
		return v
	}
	d, ok := o.decls[p]
	if !ok {
		return o.l.origins.get(p)
	}
	o.memo[p] = originNone // a type that refers to itself adds nothing
	v := o.decl(d)
	o.memo[p] = v
	return v
}

func (o *origins) decl(d originDecl) origin {
	switch {
	case d.typ != nil:
		return o.typ(d.typ)
	case d.elem:
		return inside(o.expr(d.val))
	case d.tuple:
		if c, ok := ast.Unparen(d.val).(*ast.CallExpr); ok {
			return o.call(c, d.index)
		}
		if d.index > 0 {
			return originNone // the bool of v, ok := m[k]
		}
	}
	return o.expr(d.val)
}

// inside is the origin of what is taken out of a value of origin v.
func inside(v origin) origin {
	if v == originGeneric {
		return originUnknown
	}
	return v
}

func (o *origins) object(obj types.Object) origin {
	if d, ok := o.clause[obj]; ok {
		return o.decl(d)
	}
	switch obj := obj.(type) {
	case *types.Var:
		return o.pos(obj.Origin().Pos())
	case *types.TypeName:
		if _, ok := obj.Type().(*types.TypeParam); ok {
			return originUnknown // whatever it is instantiated with
		}
		return o.pos(obj.Pos())
	}
	return originNone
}

// stubName reports whether sel is a name of a stubbed package outside the
// repository.
func (o *origins) stubName(sel *ast.SelectorExpr) bool {
	p := o.pkgOf(sel)
	return p != nil && o.l.isStub(p) && o.l.outsideRepo(p.Path())
}

// pkgOf is the package sel is qualified by, or nil.
func (o *origins) pkgOf(sel *ast.SelectorExpr) *types.Package {
	if id, ok := sel.X.(*ast.Ident); ok {
		if pn, ok := o.info.Uses[id].(*types.PkgName); ok {
			return pn.Imported()
		}
	}
	return nil
}

// typ is the origin of a type expression: the worst of the names in it. For a
// struct or an interface it is that of what it embeds, which is where a member
// the checker did not find on it must come from.
func (o *origins) typ(e ast.Expr) origin {
	v := originNone
	switch e := e.(type) {
	case nil:
	case *ast.Ident:
		obj := o.info.Uses[e]
		if obj == nil {
			return originUnknown
		}
		return o.object(obj)
	case *ast.SelectorExpr:
		if o.stubName(e) {
			return originStub
		}
		obj := o.info.Uses[e.Sel]
		if obj == nil {
			return originUnknown
		}
		return o.object(obj)
	case *ast.ParenExpr:
		return o.typ(e.X)
	case *ast.StarExpr:
		return o.typ(e.X)
	case *ast.Ellipsis:
		return o.typ(e.Elt)
	case *ast.ArrayType:
		return o.typ(e.Elt)
	case *ast.ChanType:
		return o.typ(e.Value)
	case *ast.MapType:
		return min(o.typ(e.Key), o.typ(e.Value))
	case *ast.IndexExpr:
		return o.instance(e.X, e.Index)
	case *ast.IndexListExpr:
		return o.instance(e.X, e.Indices...)
	case *ast.FuncType:
		return min(o.fields(e.Params, false), o.fields(e.Results, false))
	case *ast.StructType:
		return o.fields(e.Fields, true)
	case *ast.InterfaceType:
		return o.fields(e.Methods, true)
	case *ast.BinaryExpr, *ast.UnaryExpr:
		return originUnknown // a union or ~T: only a constraint has one
	default:
		return originUnknown
	}
	return v
}

func (o *origins) fields(l *ast.FieldList, embedded bool) origin {
	v := originNone
	if l != nil {
		for _, f := range l.List {
			if !embedded || len(f.Names) == 0 {
				v = min(v, o.typ(f.Type))
			}
		}
	}
	return v
}

// instance is the origin of the generic type g instantiated with args.
func (o *origins) instance(g ast.Expr, args ...ast.Expr) origin {
	v := o.typ(g)
	for _, a := range args {
		switch {
		case v == originStub && !o.foreignType(a):
			v = originGeneric
		case v == originNone:
			// The checker knows g and not what it was given. A member it could
			// not resolve is a member of the argument.
			v = o.typ(a)
		}
	}
	return v
}

// expr is the origin of an expression's value.
func (o *origins) expr(e ast.Expr) origin {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return o.expr(e.X)
	case *ast.StarExpr:
		return o.expr(e.X)
	case *ast.UnaryExpr:
		return o.expr(e.X)
	case *ast.SliceExpr:
		return o.expr(e.X)
	case *ast.IndexExpr:
		return inside(o.expr(e.X))
	case *ast.TypeAssertExpr:
		if e.Type == nil {
			return o.expr(e.X)
		}
		return o.typ(e.Type)
	case *ast.CompositeLit:
		if e.Type == nil {
			return originUnknown
		}
		return o.typ(e.Type)
	case *ast.FuncLit:
		return o.typ(e.Type)
	case *ast.CallExpr:
		return o.call(e, 0)
	case *ast.Ident:
		if obj := o.info.Uses[e]; obj != nil {
			return o.object(obj)
		}
	case *ast.SelectorExpr:
		if o.stubName(e) {
			return originStub
		}
		if obj := o.info.Uses[e.Sel]; obj != nil {
			if s := o.info.Selections[e]; s != nil && o.l.promotionTainted(s.Recv(), len(s.Index())) {
				return originUnknown // not surely the member the compiler picks
			}
			return o.object(obj)
		}
		if o.pkgOf(e) == nil {
			v := inside(o.expr(e.X))
			if v == originUnknown {
				// A field whose type has a repository type in it can yield one.
				if f, _ := o.heldField(e); f != nil && !o.repoIn(f.Type(), 0) {
					return o.object(f)
				}
			}
			return v
		}
	}
	return originUnknown
}

// call is the origin of the i-th result of a call or of a conversion.
func (o *origins) call(c *ast.CallExpr, i int) origin {
	fun := ast.Unparen(c.Fun)
	var targs []ast.Expr
	switch f := fun.(type) {
	case *ast.IndexExpr:
		fun, targs = ast.Unparen(f.X), []ast.Expr{f.Index}
	case *ast.IndexListExpr:
		fun, targs = ast.Unparen(f.X), f.Indices
	}
	id := calleeIdent(fun)
	if id == nil {
		switch f := fun.(type) {
		case *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.StarExpr, *ast.InterfaceType, *ast.StructType:
			return o.typ(f)
		}
		return inside(o.expr(fun))
	}
	switch obj := o.info.Uses[id].(type) {
	case nil:
	case *types.TypeName:
		return o.typ(c.Fun)
	case *types.Builtin:
		if len(c.Args) == 0 {
			return originUnknown
		}
		switch obj.Name() {
		case "new", "make":
			return o.typ(c.Args[0])
		case "append", "min", "max":
			return o.expr(c.Args[0])
		}
		return originUnknown
	case *types.Func:
		if len(targs) > 0 {
			return originUnknown
		}
		sig, ok := obj.Origin().Type().(*types.Signature)
		if !ok || i >= sig.Results().Len() {
			return originUnknown
		}
		return o.pos(sig.Results().At(i).Pos())
	default:
		return inside(o.expr(fun))
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok || !o.stubName(sel) {
		if len(targs) > 0 {
			return originUnknown
		}
		return inside(o.expr(fun))
	}
	// A function of a stubbed package, which may be generic: it returns a
	// repository type only if it was given one.
	for _, t := range targs {
		if !o.foreignType(t) {
			return originUnknown
		}
	}
	for _, a := range c.Args {
		if !o.foreignExpr(a) {
			return originUnknown
		}
	}
	return originStub
}

// foreignType reports whether a type expression certainly names no repository
// type and no type parameter.
func (o *origins) foreignType(e ast.Expr) bool {
	ok := e != nil
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			ok = ok && o.foreignType(n.Type)
			return false // not the parameter's name
		case *ast.SelectorExpr:
			if !o.stubName(n) {
				obj := o.info.Uses[n.Sel]
				ok = ok && obj != nil && o.foreign(obj.Type(), 0)
			}
			return false
		case *ast.Ident:
			if obj := o.info.Uses[n]; obj == nil || !o.foreign(obj.Type(), 0) {
				ok = false
			}
		}
		return ok
	})
	return ok
}

// foreignExpr reports whether a value certainly has a type with no repository
// type in it.
func (o *origins) foreignExpr(e ast.Expr) bool {
	object := func(obj types.Object) bool {
		return obj != nil && (o.foreign(obj.Type(), 0) || o.object(obj) == originStub && !o.repoIn(obj.Type(), 0))
	}
	switch e := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return o.foreignExpr(e.X)
	case *ast.StarExpr:
		return o.foreignExpr(e.X)
	case *ast.UnaryExpr:
		return o.foreignExpr(e.X)
	case *ast.SliceExpr:
		return o.foreignExpr(e.X)
	case *ast.IndexExpr:
		return o.foreignExpr(e.X) // the element of a type with no repository type in it
	case *ast.BinaryExpr:
		return o.foreignExpr(e.X) && o.foreignExpr(e.Y)
	case *ast.FuncLit:
		return o.foreignType(e.Type)
	case *ast.CompositeLit:
		return e.Type != nil && o.foreignType(e.Type)
	case *ast.Ident:
		return object(o.info.Uses[e])
	case *ast.SelectorExpr:
		if obj := o.info.Uses[e.Sel]; obj != nil {
			return object(obj)
		}
		return o.expr(e) == originStub
	case *ast.CallExpr:
		if id := calleeIdent(e.Fun); id != nil {
			switch obj := o.info.Uses[id].(type) {
			case *types.TypeName:
				return o.foreignType(e.Fun)
			case *types.Func, *types.Var:
				if sig, ok := obj.Type().Underlying().(*types.Signature); ok && o.foreign(sig.Results(), 0) {
					return true
				}
			}
		}
		return o.call(e, 0) == originStub
	}
	return false
}

// foreign reports whether t is wholly known and mentions no repository type.
func (o *origins) foreign(t types.Type, depth int) bool {
	return !o.repoIn(t, depth) && !o.l.unknownDepth(t, depth)
}

// repoIn reports whether t mentions a type of the repository or a type
// parameter. A type too deep to follow counts as one.
func (o *origins) repoIn(t types.Type, depth int) bool {
	if t == nil || depth > 12 {
		return true
	}
	in := func(t types.Type) bool { return o.repoIn(t, depth+1) }
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		return false
	case *types.Named:
		if p := t.Obj().Pkg(); p != nil && !o.l.isStub(p) {
			if _, repo := o.l.relOf(o.l.pos(t.Obj().Pos()).Filename); repo {
				return true
			}
		}
		for i := 0; i < t.TypeArgs().Len(); i++ {
			if in(t.TypeArgs().At(i)) {
				return true
			}
		}
		return false
	case *types.Pointer:
		return in(t.Elem())
	case *types.Slice:
		return in(t.Elem())
	case *types.Array:
		return in(t.Elem())
	case *types.Chan:
		return in(t.Elem())
	case *types.Map:
		return in(t.Key()) || in(t.Elem())
	case *types.Signature:
		return in(t.Params()) || in(t.Results())
	case *types.Tuple:
		for i := 0; i < t.Len(); i++ {
			if in(t.At(i).Type()) {
				return true
			}
		}
		return false
	case *types.Struct:
		for i := 0; i < t.NumFields(); i++ {
			if in(t.Field(i).Type()) {
				return true
			}
		}
		return false
	case *types.Interface:
		for i := 0; i < t.NumMethods(); i++ {
			if in(t.Method(i).Type()) {
				return true
			}
		}
		return false
	}
	return true // a type parameter, a union
}

// leavesRepo reports whether the call whose callee the checker could not
// resolve certainly calls code outside the repository.
func (o *origins) leavesRepo(callee *ast.SelectorExpr) bool {
	if o == nil || callee == nil {
		return false
	}
	if o.stubName(callee) {
		return true
	}
	if o.pkgOf(callee) != nil {
		return false
	}
	if sel, ok := ast.Unparen(callee.X).(*ast.SelectorExpr); ok && o.info.Uses[sel.Sel] == nil {
		// The dependency may have a type with a field of that name too, of the
		// repository's type: then the call is to a method of that type.
		if _, t := o.heldField(sel); t != nil {
			if m, _, _ := types.LookupFieldOrMethod(t, true, o.pkg, callee.Sel.Name); m != nil {
				return false
			}
		}
	}
	v := o.expr(callee.X)
	return v == originStub || v == originGeneric
}
