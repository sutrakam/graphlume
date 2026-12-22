package gotypes

import (
	"go/ast"
	"go/types"
)

// A generic type of a stubbed package instantiated with a repository type
// (atomic.Pointer[Metrics]) is an invalid type as a whole: the checker drops
// the Metrics, and with it every field read from what the container returns.
// The type arguments are still written in the source. This file reads them back
// far enough to say which repository field `p.Load().Failures` is, and so what
// that field was declared as.
//
// What a method of the container returns is not certain to be its type
// argument, so the answer is used only to say that a call leaves the
// repository, never to bind one, and only for fields: a method name (Get, Load)
// is often one that a type of the dependency has as well.

// container is an instance of a stubbed package's generic type.
type container struct {
	args  []types.Type // the named types its type arguments are made of
	wraps int          // how many slices, maps or channels it is the element of
}

// maxHeldHops bounds how far a value is followed. Declarations can lead back
// to themselves in code that does not compile.
const maxHeldHops = 16

func (o *origins) hop() bool {
	o.hops++
	return o.hops <= maxHeldHops
}

// heldField is the repository field sel selects from a value that came out of
// a container, and the type that has it; nil when that is not clear.
func (o *origins) heldField(sel *ast.SelectorExpr) (*types.Var, types.Type) {
	var field *types.Var
	var owner types.Type
	for _, t := range o.held(sel.X) {
		obj, index, _ := types.LookupFieldOrMethod(t, true, o.pkg, sel.Sel.Name)
		if obj == nil {
			continue
		}
		v, ok := obj.(*types.Var)
		if !ok || field != nil && field != v || o.l.promotionTainted(t, len(index)) {
			return nil, nil
		}
		field, owner = v.Origin(), t
	}
	return field, owner
}

// held is the repository types a value that came out of a container can have,
// or be made of. It is empty for the container itself and for anything else.
func (o *origins) held(e ast.Expr) []types.Type {
	defer func() { o.hops-- }()
	if !o.hop() {
		return nil
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return o.held(e.X)
	case *ast.StarExpr:
		return o.held(e.X)
	case *ast.UnaryExpr:
		return o.held(e.X)
	case *ast.SliceExpr:
		return o.held(e.X)
	case *ast.IndexExpr:
		return o.heldElem(e.X)
	case *ast.CallExpr:
		if sel, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr); ok {
			if c := o.container(sel.X); c != nil && c.wraps == 0 {
				return c.args
			}
		}
	case *ast.Ident:
		if d, ok := o.declOf(o.info.Uses[e]); ok && d.val != nil {
			if d.elem {
				return o.heldElem(d.val)
			}
			return o.held(d.val)
		}
	case *ast.SelectorExpr:
		if o.info.Uses[e.Sel] == nil {
			if f, _ := o.heldField(e); f != nil {
				return namedIn(f.Type())
			}
		}
	}
	return nil
}

// heldElem is held for an element of x.
func (o *origins) heldElem(x ast.Expr) []types.Type {
	if c := o.container(x); c != nil {
		if c.wraps > 0 {
			return nil // the element is, or holds, the container
		}
		return c.args
	}
	return o.held(x)
}

// declOf is how obj was declared, when that was in this package.
func (o *origins) declOf(obj types.Object) (originDecl, bool) {
	if obj == nil {
		return originDecl{}, false
	}
	if d, ok := o.clause[obj]; ok {
		return d, true
	}
	d, ok := o.decls[obj.Pos()]
	return d, ok
}

// container is the container e is a value of, or nil.
func (o *origins) container(e ast.Expr) *container {
	defer func() { o.hops-- }()
	if !o.hop() {
		return nil
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return o.container(e.X)
	case *ast.StarExpr:
		return o.container(e.X)
	case *ast.UnaryExpr:
		return o.container(e.X)
	case *ast.SliceExpr:
		return o.container(e.X)
	case *ast.IndexExpr:
		return o.container(e.X).elem()
	case *ast.CompositeLit:
		return o.containerType(e.Type)
	case *ast.CallExpr:
		return o.containerResult(e, 0)
	case *ast.Ident:
		return o.containerObj(o.info.Uses[e])
	case *ast.SelectorExpr:
		if obj := o.info.Uses[e.Sel]; obj != nil {
			return o.containerObj(obj)
		}
		if f, _ := o.heldField(e); f != nil {
			return o.containerObj(f)
		}
	}
	return nil
}

func (c *container) elem() *container {
	if c == nil || c.wraps == 0 {
		return nil
	}
	return &container{args: c.args, wraps: c.wraps - 1}
}

// containerObj is the container a variable holds or a type name stands for.
func (o *origins) containerObj(obj types.Object) *container {
	switch v := obj.(type) {
	case *types.Var:
		obj = v.Origin()
	case *types.TypeName:
	default:
		return nil
	}
	d, ok := o.declOf(obj)
	switch {
	case !ok:
		return o.l.origins.container(obj.Pos())
	case d.typ != nil:
		return o.containerType(d.typ)
	case d.elem:
		return o.container(d.val).elem()
	case d.tuple:
		if c, ok := ast.Unparen(d.val).(*ast.CallExpr); ok {
			return o.containerResult(c, d.index)
		}
		if d.index > 0 {
			return nil // the bool of v, ok := m[k]
		}
	}
	return o.container(d.val)
}

// containerResult is the container the i-th result of a call is.
func (o *origins) containerResult(c *ast.CallExpr, i int) *container {
	fun := ast.Unparen(c.Fun)
	id := calleeIdent(fun)
	if id == nil {
		return nil
	}
	switch obj := o.info.Uses[id].(type) {
	case *types.TypeName:
		return o.containerType(fun)
	case *types.Builtin:
		if n := obj.Name(); (n == "new" || n == "make") && len(c.Args) > 0 {
			return o.containerType(c.Args[0])
		}
	case *types.Func:
		if sig, ok := obj.Origin().Type().(*types.Signature); ok && i < sig.Results().Len() {
			return o.containerObj(sig.Results().At(i))
		}
	}
	return nil
}

// containerType is the container a type expression names.
func (o *origins) containerType(e ast.Expr) *container {
	defer func() { o.hops-- }()
	if !o.hop() {
		return nil
	}
	elem := func(e ast.Expr) *container {
		c := o.containerType(e)
		if c == nil {
			return nil
		}
		return &container{args: c.args, wraps: c.wraps + 1}
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return o.containerType(e.X)
	case *ast.StarExpr:
		return o.containerType(e.X)
	case *ast.Ident:
		return o.containerObj(o.info.Uses[e])
	case *ast.SelectorExpr:
		return o.containerObj(o.info.Uses[e.Sel])
	case *ast.ArrayType:
		return elem(e.Elt)
	case *ast.Ellipsis:
		return elem(e.Elt)
	case *ast.ChanType:
		return elem(e.Value)
	case *ast.MapType:
		return elem(e.Value)
	case *ast.IndexExpr:
		return o.instanceArgs(e.X, e.Index)
	case *ast.IndexListExpr:
		return o.instanceArgs(e.X, e.Indices...)
	}
	return nil
}

func (o *origins) instanceArgs(g ast.Expr, args ...ast.Expr) *container {
	if o.typ(g) != originStub {
		return nil
	}
	c := &container{}
	for _, a := range args {
		ts, ok := o.argTypes(a)
		if !ok {
			return nil
		}
		c.args = append(c.args, ts...)
	}
	return c
}

// argTypes is the named types a type argument is made of; not ok when it can
// be made of something this does not read, a type parameter for one.
func (o *origins) argTypes(e ast.Expr) ([]types.Type, bool) {
	var obj types.Object
	switch e := e.(type) {
	case *ast.ParenExpr:
		return o.argTypes(e.X)
	case *ast.StarExpr:
		return o.argTypes(e.X)
	case *ast.ArrayType:
		return o.argTypes(e.Elt)
	case *ast.ChanType:
		return o.argTypes(e.Value)
	case *ast.MapType:
		k, ok1 := o.argTypes(e.Key)
		v, ok2 := o.argTypes(e.Value)
		return append(k, v...), ok1 && ok2
	case *ast.Ident:
		obj = o.lookup(e)
	case *ast.SelectorExpr:
		id, ok := e.X.(*ast.Ident)
		if !ok {
			return nil, false
		}
		pn, ok := o.lookup(id).(*types.PkgName)
		if !ok {
			return nil, false
		}
		p := pn.Imported()
		if o.l.isStub(p) {
			// Whatever is read from it is outside the repository, as it is.
			return nil, o.l.outsideRepo(p.Path())
		}
		obj = p.Scope().Lookup(e.Sel.Name)
	}
	tn, ok := obj.(*types.TypeName)
	if !ok {
		return nil, false
	}
	switch t := types.Unalias(tn.Type()).(type) {
	case *types.Named:
		return []types.Type{t}, true
	case *types.Basic:
		return nil, t.Kind() != types.Invalid
	}
	return nil, false
}

// lookup resolves a name in a type argument. The checker gives up on an
// instance whose generic type is unknown before it looks at the arguments, so
// they have no entry in Uses.
func (o *origins) lookup(id *ast.Ident) types.Object {
	if obj := o.info.Uses[id]; obj != nil {
		return obj
	}
	s := o.pkg.Scope().Innermost(id.Pos())
	if s == nil {
		return nil
	}
	_, obj := s.LookupParent(id.Name, id.Pos())
	return obj
}

// namedIn is the named types a value of type t is, points to or has as
// elements.
func namedIn(t types.Type) []types.Type {
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		return []types.Type{t}
	case *types.Pointer:
		return namedIn(t.Elem())
	case *types.Slice:
		return namedIn(t.Elem())
	case *types.Array:
		return namedIn(t.Elem())
	case *types.Chan:
		return namedIn(t.Elem())
	case *types.Map:
		return append(namedIn(t.Key()), namedIn(t.Elem())...)
	}
	return nil
}
