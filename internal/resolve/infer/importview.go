package infer

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # The imports a call can see
//
// An import written in a function binds its names in that function
// (registry.Import.Scopes). Every rule here reads a file's imports as one set,
// so the set is made for the place the reference is written at: the imports
// that hold in the whole file and the ones whose scope the reference is in. Of
// two that bind one name, the inner one is what the name means there and the
// outer one is left out, so no rule has to choose.
//
// An import is also evidence of a second kind: that the file deals with that
// module, which is what a call on a value of unknown type is bound by
// (`msg.attach(part)` in a class whose __init__ imports email.message). That
// holds for the whole file wherever the import is written, so a Python call
// on a value sees the modules of the other imports too, bound to no name. One
// that would bind the very name the call is made on is left out: that name is
// something else here.
//
// A call on an attribute (`self.out.write()`) is recorded with the type the
// attribute was given, and that name was read where it was assigned, often in
// another method. An import that binds the type's name there is kept, unless
// one in scope binds it.
//
// Most files have no such import, and for them there is one view and no work.

// fileView is a file as one reference sees it.
type fileView struct {
	fr      registry.FileRefs // Imports are the ones in scope
	imports importSet
	facts   *fileFacts
}

// fileViews makes and keeps the views of one file.
type fileViews struct {
	whole  fileView
	rows   []registry.Import
	scoped []registry.Import // the rows that hold in part of the file
	build  func([]registry.Import) importSet
	spec   LanguageSpec
	byKey  map[string]*fileView
}

// newFileViews prepares the views of a file whose imports are rows. build
// makes the import set of a list of rows; whole is the set of all of them.
func newFileViews(spec LanguageSpec, fr registry.FileRefs, rows []registry.Import, whole importSet,
	facts *fileFacts, build func([]registry.Import) importSet) *fileViews {
	v := &fileViews{whole: fileView{fr: fr, imports: whole, facts: facts}, rows: rows, build: build, spec: spec}
	for _, imp := range rows {
		if len(imp.Scopes) > 0 {
			v.scoped = append(v.scoped, imp)
		}
	}
	return v
}

// at returns the file as a reference sees it.
func (v *fileViews) at(ref registry.Reference) *fileView {
	if len(v.scoped) == 0 {
		return &v.whole
	}
	here := model.Position{Line: ref.Line, Col: ref.Col}
	on, _, _ := strings.Cut(ref.Receiver, ".")
	if v.spec.Name != "python" {
		on = ""
	}
	typ := ""
	if ref.ReceiverKind == model.ReceiverType {
		typ, _, _ = strings.Cut(ref.Receiver, ".")
	}
	key := make([]byte, len(v.scoped))
	for i, imp := range v.scoped {
		key[i] = '0'
		if _, ok := scopeAround(imp, here); ok {
			key[i] = '1'
		}
	}
	if on != "" {
		// The view depends on the receiver only when an import names it.
		key = append(key, '.')
		for _, imp := range v.scoped {
			if pythonNames(imp, on) {
				key = append(key, on...)
				break
			}
		}
	}
	if typ != "" {
		key = append(key, ':')
		for _, imp := range v.scoped {
			if boundName(v.spec, imp) == typ {
				key = append(key, typ...)
				break
			}
		}
	}
	if view, ok := v.byKey[string(key)]; ok {
		return view
	}
	view := v.viewAt(here, on, typ)
	if v.byKey == nil {
		v.byKey = map[string]*fileView{}
	}
	v.byKey[string(key)] = view
	return view
}

// pythonNames reports whether a Python import binds name, or would if it were
// written without its alias.
func pythonNames(imp registry.Import, name string) bool {
	head, _, _ := strings.Cut(imp.Path, ".")
	return imp.Alias == name || head == name
}

// viewAt makes the view of a position; on is the name a Python call is made
// on there, "" for any other reference, and typ the type its receiver was
// given, "" when none is stated.
func (v *fileViews) viewAt(here model.Position, on, typ string) *fileView {
	// nearest is, for each name a row in scope binds, where the innermost
	// scope that binds it begins. The zero position is the whole file.
	nearest := map[string]model.Position{}
	visible := make([]registry.Import, 0, len(v.rows))
	begins := make([]model.Position, 0, len(v.rows))
	var elsewhere []registry.Import // modules imported out of scope
	var ofType []registry.Import    // what binds typ out of scope
	for _, imp := range v.rows {
		begin, ok := scopeAround(imp, here)
		if !ok {
			if typ != "" && boundName(v.spec, imp) == typ {
				ofType = append(ofType, imp)
			}
			if on != "" && !strings.HasPrefix(imp.Alias, memberAliasPrefix) && !pythonNames(imp, on) {
				imp.Alias = ""
				elsewhere = append(elsewhere, imp)
			}
			continue
		}
		visible, begins = append(visible, imp), append(begins, begin)
		if name := boundName(v.spec, imp); name != "" {
			if have, seen := nearest[name]; !seen || before(have, begin) {
				nearest[name] = begin
			}
		}
	}
	kept := make([]registry.Import, 0, len(visible))
	inner := map[string]bool{}
	for i, imp := range visible {
		name := boundName(v.spec, imp)
		if name != "" && nearest[name] != begins[i] {
			continue
		}
		if name != "" && begins[i] != (model.Position{}) {
			inner[name] = true
		}
		kept = append(kept, imp)
	}
	kept = append(kept, elsewhere...)
	if _, bound := nearest[typ]; !bound {
		kept = append(kept, ofType...)
	}
	fr := v.whole.fr
	fr.Imports = kept
	imports := v.build(kept)
	imports.inner = inner
	return &fileView{fr: fr, imports: imports, facts: newFileFacts(fr)}
}

// scopeAround reports whether an import holds at a position, and where the
// innermost of its scopes around it begins: the zero position for one that
// holds in the whole file.
func scopeAround(imp registry.Import, at model.Position) (begin model.Position, ok bool) {
	if len(imp.Scopes) == 0 {
		return model.Position{}, true
	}
	for _, s := range imp.Scopes {
		if !before(at, s.Start) && before(at, s.End) && (!ok || before(begin, s.Start)) {
			begin, ok = s.Start, true
		}
	}
	return begin, ok
}

func before(a, b model.Position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Col < b.Col
}

// boundName is the local name an import row binds, or "" for a row that binds
// none it states: a wildcard, or the path a member row repeats.
func boundName(spec LanguageSpec, imp registry.Import) string {
	if member, ok := strings.CutPrefix(imp.Alias, memberAliasPrefix); ok {
		local, _, _ := strings.Cut(member, renameSeparator)
		return local
	}
	switch spec.Name {
	case "elixir":
		name, _ := strings.CutPrefix(imp.Alias, parse.ElixirAliasPrefix)
		if name == imp.Alias {
			return ""
		}
		return name
	case "ocaml":
		name, _ := strings.CutPrefix(imp.Alias, parse.ModuleAliasPrefix)
		if name == imp.Alias {
			return ""
		}
		return name
	case "fortran":
		// A row lists what a `use` brings in, and names of one module are not
		// another's: no row stands for a name that a nearer one could replace.
		return ""
	case "rust":
		if imp.Alias != "" {
			return imp.Alias
		}
		last := imp.Path[strings.LastIndex(imp.Path, "::")+1:]
		if last = strings.TrimPrefix(last, ":"); last == "*" {
			return ""
		}
		return last
	}
	return imp.Alias
}

// withoutFileLevel drops the definitions at the top of the calling file: an
// import in an enclosing function binds the name nearer than they do.
func withoutFileLevel(fileID int64, cands []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	kept := cands[:0:0]
	for _, c := range cands {
		if c.FileID == fileID && isModuleLevel(c) {
			continue
		}
		kept = append(kept, c)
	}
	return kept
}
