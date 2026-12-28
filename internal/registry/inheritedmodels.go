package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Models whose bases are declared in another file (model.InheritRef).
//
// `class Order(AuditModel)` is a table only if AuditModel is a model, and
// whose table it uses depends on whether that model is abstract. The file
// cannot say; the class's own declaration can, and its signature, which every
// class symbol has, names its bases in turn.

// inheritedTables gives the table of each staged InheritRef, by the file and
// the reference. One that is no model's is not in it.
type inheritedTables map[[2]string]string

func (t inheritedTables) of(path, ref string) string {
	return t[[2]string{path, strings.ToLower(ref)}]
}

// inheritDecl is one staged declaration that depends on a base.
type inheritDecl struct {
	path, family, name, ref string
	parsed                  model.InheritRef
}

// classDecl is a class symbol: where it is and the bases its signature names.
type classDecl struct {
	path  string
	bases []model.InheritBase
}

type inheritResolver struct {
	models  ormModelIndex
	pending map[string][]inheritDecl // by lower-cased class name
	classes map[string][]classDecl   // by lower-cased class name
	// pydantic is the files that import it, whose BaseModel is no table.
	pydantic map[string]bool
}

// inherited is what a base turns out to be.
type inherited struct {
	isModel bool
	// table is the base's own table when it is a concrete model, "" when it
	// is abstract.
	table string
}

// resolveInherited settles every pending declaration and adds each to models,
// so that a use of the class in a third file finds it.
func (r *Registry) resolveInherited(ctx context.Context, runID int64, models ormModelIndex, pending []inheritDecl) (inheritedTables, error) {
	out := inheritedTables{}
	if len(pending) == 0 {
		return out, nil
	}
	res := inheritResolver{models: models, pending: map[string][]inheritDecl{}, classes: map[string][]classDecl{}}
	for _, p := range pending {
		k := strings.ToLower(p.name)
		res.pending[k] = append(res.pending[k], p)
	}
	importers, err := r.packageImporters(ctx, runID, "pydantic")
	if err != nil {
		return nil, err
	}
	res.pydantic = importers["pydantic"]
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.name, f.path, COALESCE(s.signature, '')
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = 'class' AND (f.path LIKE '%.py' OR f.path LIKE '%.rb')
		 ORDER BY f.path, s.start_line`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: read model bases: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, p, sig string
		if err := rows.Scan(&name, &p, &sig); err != nil {
			return nil, err
		}
		k := ormSimpleName(name)
		res.classes[k] = append(res.classes[k], classDecl{path: p, bases: signatureBases(sig)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	type found struct {
		decl  inheritDecl
		table string
	}
	var all []found
	for _, p := range pending {
		if table := res.table(p, map[string]bool{}); table != "" {
			all = append(all, found{p, table})
		}
	}
	for _, f := range all {
		out[[2]string{f.decl.path, strings.ToLower(f.decl.ref)}] = f.table
		k := ormSimpleName(f.decl.name)
		models[k] = append(models[k], ormModelDecl{path: f.decl.path, table: f.table, family: f.decl.family, qual: strings.ToLower(f.decl.name)})
	}
	return out, nil
}

// table is the table a pending declaration uses, "" when no base is a model
// or, for one that shares its base's, when the bases do not agree on it.
func (s *inheritResolver) table(d inheritDecl, seen map[string]bool) string {
	key := d.path + "\x00" + d.name
	if seen[key] {
		return ""
	}
	seen[key] = true
	defer delete(seen, key)
	isModel, shared := false, ""
	for _, b := range d.parsed.Bases {
		got, ok := s.base(b, d.path, d.family, seen)
		if !ok || !got.isModel {
			continue
		}
		isModel = true
		if got.table != "" && shared == "" {
			shared = got.table
		}
	}
	switch {
	case !isModel:
		return ""
	case d.parsed.Rule == model.InheritProxy:
		return shared
	case d.parsed.Rule == model.InheritShared && shared != "":
		return shared
	}
	return d.parsed.Table
}

// base works out what the class b names is, for a class in the file at from.
// ok is false when nothing here says, or two declarations disagree.
func (s *inheritResolver) base(b model.InheritBase, from, family string, seen map[string]bool) (inherited, bool) {
	name := strings.ToLower(b.Class)
	if family == "activerecord" && (name == "applicationrecord" || name == "activerecord::base") {
		return inherited{isModel: true}, true
	}
	if family == "django" && name == "model" && (b.Module == "" || djangoModels(b.Module)) {
		return inherited{isModel: true}, true
	}
	cands := s.declarations(b, from, family)
	if len(cands) == 0 {
		// An installed package. Django's own user models are abstract
		// models, and so is what another package's models module calls a
		// Model; pydantic's BaseModel is in no such module.
		if family == "django" && djangoModels(b.Module) &&
			(strings.HasPrefix(b.Module, "django.") || strings.HasSuffix(name, "model")) {
			return inherited{isModel: true}, true
		}
		// A signature gives no module: the same, for a class of a models
		// file that does not use pydantic.
		if family == "django" && b.Module == "" && strings.HasSuffix(name, "model") && !s.pydantic[strings.ToLower(from)] &&
			djangoModels(strings.ReplaceAll(strings.TrimSuffix(from, ".py"), "/", ".")) {
			return inherited{isModel: true}, true
		}
		return inherited{}, false
	}
	var agreed inherited
	for i, c := range cands {
		got := s.class(name, c, family, seen)
		if i > 0 && got != agreed {
			return inherited{}, false
		}
		agreed = got
	}
	return agreed, true
}

// declarations is every class b may be: those in the file its import names,
// else the one class of that name when there is only one.
func (s *inheritResolver) declarations(b model.InheritBase, from, family string) []classDecl {
	var lang, imported []classDecl
	ext := ".py"
	if family == "activerecord" {
		ext = ".rb"
	}
	var want []string
	if b.Module != "" {
		want = moduleFiles(b.Module, from)
	}
	for _, c := range s.classes[ormSimpleName(b.Class)] {
		p := strings.ToLower(c.path)
		if !strings.HasSuffix(p, ext) {
			continue
		}
		if b.Module == "" && c.path == from {
			return []classDecl{c}
		}
		lang = append(lang, c)
		for _, w := range want {
			if p == w || strings.HasSuffix(p, "/"+w) {
				imported = append(imported, c)
				break
			}
		}
	}
	if len(imported) > 0 {
		return imported
	}
	if family == "activerecord" {
		return lang
	}
	// Re-exported by a package (`from core.models import AuditModel`, which
	// core/models/audit.py declares): the package's directory holds it.
	var under []classDecl
	for _, c := range lang {
		for _, w := range want {
			dir, ok := strings.CutSuffix(w, "/__init__.py")
			if ok && strings.Contains("/"+strings.ToLower(c.path), "/"+dir+"/") {
				under = append(under, c)
			}
		}
	}
	if b.Module == "" && len(lang) == 1 {
		return lang
	}
	return under
}

// class works out one declaration: a concrete model has a table in the index
// or is itself pending; one with a model among its bases and no table is
// abstract.
func (s *inheritResolver) class(name string, c classDecl, family string, seen map[string]bool) inherited {
	for _, m := range s.models[name] {
		if m.path == c.path && m.family == family {
			return inherited{isModel: true, table: m.table}
		}
	}
	for _, p := range s.pending[name] {
		if p.path == c.path && p.family == family {
			table := s.table(p, seen)
			return inherited{isModel: table != "", table: table}
		}
	}
	key := c.path + "\x00" + name
	if seen[key] {
		return inherited{}
	}
	seen[key] = true
	defer delete(seen, key)
	for _, b := range c.bases {
		if got, ok := s.base(b, c.path, family, seen); ok && got.isModel {
			return inherited{isModel: true}
		}
	}
	return inherited{}
}

// djangoModels reports a module that keeps models (`shop.models`,
// `django.db.models`, `.models.base`).
func djangoModels(module string) bool {
	for _, part := range strings.Split(module, ".") {
		if part == "models" {
			return true
		}
	}
	return false
}

// signatureBases reads the bases out of a class's signature: `class A(B, m.C)`
// in Python, `class A < B::C` in Ruby. A signature gives no imports, so a base
// is named by what it is written with.
func signatureBases(sig string) []model.InheritBase {
	var out []model.InheritBase
	if _, rest, ok := strings.Cut(sig, "("); ok {
		if i := strings.LastIndexByte(rest, ')'); i >= 0 {
			rest = rest[:i]
		}
		for _, b := range strings.Split(rest, ",") {
			b = strings.TrimSpace(b)
			if b == "" || strings.ContainsAny(b, "=([") {
				continue
			}
			mod := ""
			if i := strings.LastIndexByte(b, '.'); i >= 0 {
				mod, b = b[:i], b[i+1:]
			}
			out = append(out, model.InheritBase{Module: mod, Class: b})
		}
		return out
	}
	if _, base, ok := strings.Cut(sig, "<"); ok {
		if f := strings.Fields(base); len(f) > 0 {
			b := strings.TrimPrefix(f[0], "::")
			if !strings.EqualFold(b, "ActiveRecord::Base") {
				b = b[strings.LastIndexByte(b, ':')+1:]
			}
			out = append(out, model.InheritBase{Class: b})
		}
	}
	return out
}
