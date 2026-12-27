package gotypes

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// extractor turns one checked package into facts for its report files.
type extractor struct {
	l    *loader
	s    *sink // where the facts go; never the loader's own builder
	info *types.Info
	pkg  *types.Package

	callee    map[*ast.Ident]bool              // identifier is the callee of a call expression
	callAt    map[*ast.Ident]token.Pos         // where the call expression an identifier is the callee of starts
	construct map[*ast.Ident]bool              // identifier names the type of a composite literal
	selOf     map[*ast.Ident]*ast.SelectorExpr // the selector an identifier is the Sel of
	origins   *origins                         // where what the checker could not type came from; nil when nothing did
	skip      map[*ast.Ident]bool              // receiver type identifiers: declarations, not uses
	assigned  map[*ast.Ident]bool              // the Sel of a selector a statement assigns to
}

func (x *extractor) run(files []*ast.File, report map[string]bool) {
	l := x.l
	for _, f := range files {
		abs := l.fset.File(f.Pos()).Name()
		if !report[abs] {
			continue
		}
		rel, ok := l.relOf(abs)
		if !ok || !l.reported(rel) {
			continue
		}
		ff := x.s.out.file(rel)
		x.callee = map[*ast.Ident]bool{}
		x.callAt = map[*ast.Ident]token.Pos{}
		x.construct = map[*ast.Ident]bool{}
		x.selOf = map[*ast.Ident]*ast.SelectorExpr{}
		x.skip = map[*ast.Ident]bool{}
		x.assigned = map[*ast.Ident]bool{}

		x.defs(f, rel, ff)
		if x.dotImportsStub(f) {
			continue
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				encl, ok := x.declRef(d, rel)
				x.walk(d, ok, encl, rel, ff)
			case *ast.GenDecl:
				for _, s := range d.Specs {
					x.walkSpec(d, s, rel, ff)
				}
			}
		}
	}
}

// dotImportsStub reports whether a file dot-imports a package this check
// stubbed: its unqualified names then resolve nowhere, and an identifier that
// resolved to something else instead cannot be told from the real one. It asks
// what this package was given for the path, not whether any check stubbed it,
// so the answer does not depend on which packages were checked first.
func (x *extractor) dotImportsStub(f *ast.File) bool {
	for _, im := range f.Imports {
		if im.Name == nil || im.Name.Name != "." {
			continue
		}
		p := strings.Trim(im.Path.Value, "\"`")
		for _, q := range x.pkg.Imports() {
			if q.Path() == p && x.l.isStub(q) {
				return true
			}
		}
	}
	return false
}

// defs records every package-level declaration of a file: the symbols a use
// can resolve to and the symbols a use can sit inside.
func (x *extractor) defs(f *ast.File, rel string, ff *FileFact) {
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if r, ok := x.declRef(d, rel); ok {
				ff.Defs = append(ff.Defs, r)
				x.s.n.Defs++
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					kind := model.KindClass
					if _, ok := s.Type.(*ast.InterfaceType); ok {
						kind = model.KindInterface
					}
					ff.Defs = append(ff.Defs, x.ref(s.Name, rel, "", kind))
					x.s.n.Defs++
					if it, ok := s.Type.(*ast.InterfaceType); ok && it.Methods != nil {
						for _, m := range it.Methods.List {
							for _, n := range m.Names {
								ff.Defs = append(ff.Defs, x.ref(n, rel, s.Name.Name, model.KindMethod))
								x.s.n.Defs++
							}
						}
					}
				case *ast.ValueSpec:
					kind := model.KindVariable
					if d.Tok == token.CONST {
						kind = model.KindConstant
					}
					for _, n := range s.Names {
						if n.Name == "_" {
							continue
						}
						ff.Defs = append(ff.Defs, x.ref(n, rel, "", kind))
						x.s.n.Defs++
					}
				}
			}
		}
	}
}

func (x *extractor) ref(id *ast.Ident, rel, recv string, kind model.EntityKind) ObjRef {
	p := x.l.pos(id.Pos())
	return ObjRef{File: rel, Line: p.Line, Col: p.Column - 1, Name: id.Name, Recv: recv, Kind: kind}
}

// declRef is the ObjRef of a function or method declaration.
func (x *extractor) declRef(d *ast.FuncDecl, rel string) (ObjRef, bool) {
	if d.Name == nil || d.Name.Name == "_" {
		return ObjRef{}, false
	}
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return x.ref(d.Name, rel, "", model.KindFunction), true
	}
	recv := recvBase(d.Recv.List[0].Type)
	if recv == "" {
		return ObjRef{}, false
	}
	return x.ref(d.Name, rel, recv, model.KindMethod), true
}

func recvBase(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

// walkSpec walks a package-level var, const or type, attributing each initialiser
// to the variable it initialises.
func (x *extractor) walkSpec(d *ast.GenDecl, s ast.Spec, rel string, ff *FileFact) {
	switch s := s.(type) {
	case *ast.TypeSpec:
		x.walk(s, true, x.ref(s.Name, rel, "", model.KindClass), rel, ff)
	case *ast.ValueSpec:
		kind := model.KindVariable
		if d.Tok == token.CONST {
			kind = model.KindConstant
		}
		first, firstOK := ObjRef{}, false
		for _, n := range s.Names {
			if n.Name != "_" {
				first, firstOK = x.ref(n, rel, "", kind), true
				break
			}
		}
		if s.Type != nil {
			x.walk(s.Type, firstOK, first, rel, ff)
		}
		for i, v := range s.Values {
			encl, ok := first, firstOK
			if len(s.Values) == len(s.Names) && s.Names[i].Name != "_" {
				encl, ok = x.ref(s.Names[i], rel, "", kind), true
			}
			x.walk(v, ok, encl, rel, ff)
		}
	}
}

// walk visits a subtree, marking callees and composite-literal types first
// (pre-order, so the marks exist before the identifiers are reached) and
// recording every use of a repository-declared object.
func (x *extractor) walk(root ast.Node, haveEncl bool, encl ObjRef, rel string, ff *FileFact) {
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if id := calleeIdent(n.Fun); id != nil {
				x.callee[id] = true
				x.callAt[id] = n.Pos()
			}
		case *ast.CompositeLit:
			if id := calleeIdent(n.Type); id != nil {
				x.construct[id] = true
			}
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				x.assign(lhs)
			}
		case *ast.IncDecStmt:
			x.assign(n.X)
		case *ast.RangeStmt:
			x.assign(n.Key)
			x.assign(n.Value)
		case *ast.SelectorExpr:
			x.selOf[n.Sel] = n
		case *ast.FuncDecl:
			if n.Recv != nil {
				ast.Inspect(n.Recv, func(m ast.Node) bool {
					if id, ok := m.(*ast.Ident); ok {
						x.skip[id] = true
					}
					return true
				})
			}
		case *ast.Ident:
			x.use(n, haveEncl, encl, rel, ff)
		}
		return true
	})
}

// assign marks the field a statement stores into. Only the selector itself is
// stored to: in `c.Opts[i] = v` the field is read to reach what is.
func (x *extractor) assign(e ast.Expr) {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	if sel, ok := e.(*ast.SelectorExpr); ok {
		x.assigned[sel.Sel] = true
	}
}

// calleeIdent finds the identifier a call (or a composite literal's type)
// names: through parentheses and a generic instantiation, to the plain name or
// the Sel of a qualified or method selector.
func calleeIdent(e ast.Expr) *ast.Ident {
	for e != nil {
		switch t := e.(type) {
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return t
		case *ast.SelectorExpr:
			return t.Sel
		default:
			return nil
		}
	}
	return nil
}

// use records one identifier if it resolves to a repository-declared object,
// and, when the identifier is the callee of a call, what the compiler knows
// about that call whether or not it is a node of the graph.
func (x *extractor) use(id *ast.Ident, haveEncl bool, encl ObjRef, rel string, ff *FileFact) {
	if x.skip[id] {
		return
	}
	l := x.l
	p := l.pos(id.Pos())
	isCallee := x.callee[id]
	site := Callee{Line: p.Line, Col: p.Column - 1, Name: id.Name}
	if at, ok := x.callAt[id]; ok {
		cp := l.pos(at)
		site.CallLine, site.CallCol = cp.Line, cp.Column-1
	}
	record := func() {
		if isCallee {
			ff.Callees = append(ff.Callees, site)
		}
	}
	obj := x.info.Uses[id]
	if obj == nil {
		if isCallee && x.origins.leavesRepo(x.selOf[id]) {
			// What it calls is unknown; that it is not the repository's is not.
			site.Known, site.External = true, true
			x.s.n.External++
		}
		record() // else not Known: the checker could not say what this call is
		return
	}
	site.Known = true
	target, repo, emit := l.objRef(obj)
	if !emit {
		// A call through a field is recorded as before: which function the field
		// holds is not known, so the field is used and is not what is called.
		record()
		if haveEncl {
			x.useField(id, obj, Use{File: rel, Line: p.Line, Col: p.Column - 1, Encl: encl}, ff)
		}
		return
	}
	if !repo {
		x.s.n.External++
		site.External = true
		record()
		return
	}
	if sel := x.selOf[id]; sel != nil {
		if s := x.info.Selections[sel]; s != nil {
			tainted := l.promotionTainted(s.Recv(), len(s.Index()))
			if _, isFunc := obj.(*types.Func); isFunc && !tainted {
				tainted = l.ifaceMemberTainted(s.Recv(), id.Name)
			}
			if tainted {
				x.s.n.WithheldTaint++
				site.Known = false
				record()
				return
			}
		}
	}
	site.Dst = target.FQN()
	record()
	if target.Kind == model.KindMethod && target.Recv == "" {
		x.s.local = append(x.s.local, target) // added, once, when the sinks are merged
	}
	if !haveEncl {
		x.s.n.NoEnclosing++
		return
	}
	u := Use{
		File: rel, Line: p.Line, Col: p.Column - 1,
		Obj: target, Encl: encl,
	}
	switch target.Kind {
	case model.KindFunction, model.KindMethod:
		u.Call = isCallee
	case model.KindClass:
		// A call whose callee is a type is a conversion: it names the type
		// and builds nothing, so it is a reference, as it is when no
		// compiler runs (CallTraits.CallConverts). Only a composite literal
		// constructs.
		u.Construct = x.construct[id]
	}
	ff.Uses = append(ff.Uses, u)
	x.s.n.Uses++
	switch u.Rel() {
	case model.EdgeCalls:
		x.s.n.Calls++
	case model.EdgeInstantiates:
		x.s.n.Constructs++
	}
}

// useField records u, a use of a struct field declared in the repository, with
// the field as its target. An embedded field is left out: it is declared by
// the name of its type, which is the symbol the index holds at that place.
func (x *extractor) useField(id *ast.Ident, obj types.Object, u Use, ff *FileFact) {
	v, ok := obj.(*types.Var)
	if !ok || !v.IsField() || v.Embedded() {
		return
	}
	v = v.Origin()
	p := x.l.pos(v.Pos())
	file, ok := x.l.relOf(p.Filename)
	if !ok {
		return
	}
	if sel := x.selOf[id]; sel != nil {
		if s := x.info.Selections[sel]; s != nil && x.l.promotionTainted(s.Recv(), len(s.Index())) {
			x.s.n.WithheldTaint++
			return
		}
	}
	u.Obj = ObjRef{File: file, Line: p.Line, Col: p.Column - 1, Name: v.Name(), Kind: model.KindField}
	u.Write = x.assigned[id]
	// Declared when used, once, when the sinks are merged: a field nothing
	// uses needs no definition to land on.
	x.s.local = append(x.s.local, u.Obj)
	ff.Uses = append(ff.Uses, u)
	x.s.n.Uses++
}

// addLocalDef records a declaration no walk of the package-level declarations
// reaches: a method of an interface written inline in a signature or declared
// inside a function, and a struct field. The index holds each as a symbol, so
// a use of it can land.
func (l *loader) addLocalDef(r ObjRef) {
	if !l.report[r.File] {
		return
	}
	key := r.FQN()
	if l.localDefs[key] {
		return
	}
	l.localDefs[key] = true
	ff := l.out.file(r.File)
	ff.Defs = append(ff.Defs, r)
	l.stats.Defs++
}

// objRef maps a types.Object to the declaration it stands for. emit is false
// for objects that are never a node of the graph (locals, packages, builtins,
// type parameters) and for a field, which useField records; repo is false for
// objects declared outside the repository (the standard library, a dependency).
func (l *loader) objRef(obj types.Object) (ref ObjRef, repo, emit bool) {
	pkg := obj.Pkg()
	if pkg == nil {
		return ObjRef{}, false, false
	}
	switch o := obj.(type) {
	case *types.Func:
		o = o.Origin()
		obj = o
		sig, _ := o.Type().(*types.Signature)
		if sig == nil {
			return ObjRef{}, false, false
		}
		if recv := sig.Recv(); recv != nil {
			named, isNamed := derefType(recv.Type()).(*types.Named)
			switch {
			case isNamed && named.Origin().Obj().Parent() == named.Origin().Obj().Pkg().Scope():
				ref = ObjRef{Name: o.Name(), Recv: named.Origin().Obj().Name(), Kind: model.KindMethod}
			case isInterfaceType(recv.Type()):
				// A method of an interface written inline or declared in a
				// function body: it has no receiver name the index could hold.
				ref = ObjRef{Name: o.Name(), Kind: model.KindMethod}
			default:
				return ObjRef{}, false, false
			}
		} else {
			if o.Parent() != pkg.Scope() {
				return ObjRef{}, false, false
			}
			ref = ObjRef{Name: o.Name(), Kind: model.KindFunction}
		}
	case *types.TypeName:
		if o.Parent() != pkg.Scope() {
			return ObjRef{}, false, false
		}
		ref = ObjRef{Name: o.Name(), Kind: model.KindClass}
		if _, ok := o.Type().Underlying().(*types.Interface); ok {
			ref.Kind = model.KindInterface
		}
	case *types.Var:
		o = o.Origin()
		obj = o
		if o.IsField() || o.Parent() != pkg.Scope() {
			return ObjRef{}, false, false
		}
		ref = ObjRef{Name: o.Name(), Kind: model.KindVariable}
	case *types.Const:
		if o.Parent() != pkg.Scope() {
			return ObjRef{}, false, false
		}
		ref = ObjRef{Name: o.Name(), Kind: model.KindConstant}
	default:
		return ObjRef{}, false, false
	}
	p := l.pos(obj.Pos())
	rel, ok := l.relOf(p.Filename)
	if !ok {
		return ObjRef{}, false, true
	}
	ref.File, ref.Line, ref.Col = rel, p.Line, p.Column-1
	return ref, true, true
}

func isInterfaceType(t types.Type) bool {
	_, ok := t.Underlying().(*types.Interface)
	return ok
}
