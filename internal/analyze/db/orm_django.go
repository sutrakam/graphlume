package db

import (
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Django ORM. A model's table is Meta.db_table when stated, otherwise
// `<app_label>_<lowercased class name>`; the app label is taken from the
// directory holding the file, which is Django's own default for an app
// without an explicit label. That convention is never certain. An abstract
// model has no table, and a proxy has its base's.

var (
	djangoModelClass = relazy.New(`^class\s+(\w+)\s*\(([^)]*)\)\s*:`)
	djangoDBTable    = relazy.New(`^db_table\s*=\s*["']([^"']+)["']`)
	djangoAbstract   = relazy.New(`^abstract\s*=\s*True`)
	djangoProxy      = relazy.New(`^proxy\s*=\s*True`)
	djangoAppLabel   = relazy.New(`^app_label\s*=\s*["'](\w+)["']`)
	pyAnyClass       = relazy.New(`^class\s+\w+`)
)

var djangoMethods = ormMethods{
	read: methodSet("all", "filter", "get", "exclude", "first", "last", "count", "exists", "values", "values_list",
		"order_by", "aggregate", "annotate", "in_bulk", "iterator", "latest", "earliest", "select_related", "prefetch_related"),
	write: methodSet("create", "bulk_create", "bulk_update", "update", "delete"),
	both:  methodSet("get_or_create", "update_or_create"),
}

func djangoStatements(path, src string) []ORMStatement {
	if !ormGated(src, "django.db", "from django") {
		return djangoImportedSites(src, nil)
	}
	lines := strings.Split(src, "\n")
	ents := djangoModels(path, src, lines)
	out := ormDeclarations("django", ents)
	local := map[string]bool{}
	for i := range ents {
		local[ents[i].receiver] = true
		ents[i].receiver += ".objects"
	}
	out = append(out, ormSites("django", lines, ents, djangoMethods)...)
	return append(out, djangoImportedSites(src, local)...)
}

// djangoClass is one top-level class of a Django file.
type djangoClass struct {
	line            int
	bases           []string
	table, appLabel string
	abstract, proxy bool
}

// djangoModels is every concrete model the file declares.
//
// A class is a model when a base is: models.Model itself, another class of
// this file that is one, or a class imported from a file this one cannot see.
// The last is staged with the class's own table and the bases it depends on
// (model.InheritRef), and is a table only if the binding pass finds that one of
// them is a model: `class Settings(BaseModel)` on pydantic's has none.
func djangoModels(path, src string, lines []string) []ormEntity {
	classes := map[string]*djangoClass{}
	var order []string
	for i, l := range lines {
		m := djangoModelClass.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		c := &djangoClass{line: i + 1}
		for _, b := range strings.Split(m[2], ",") {
			if b = strings.TrimSpace(b); b != "" && !strings.Contains(b, "=") {
				c.bases = append(c.bases, b)
			}
		}
		// To the next top-level class, however far: `abstract = True` comes
		// after all of a long model's fields as often as before them.
		for _, b := range lines[i+1:] {
			if pyAnyClass.MatchString(b) {
				break
			}
			t := strings.TrimSpace(b)
			if d := djangoDBTable.FindStringSubmatch(t); d != nil {
				c.table = d[1]
			}
			if d := djangoAppLabel.FindStringSubmatch(t); d != nil {
				c.appLabel = d[1]
			}
			c.abstract = c.abstract || djangoAbstract.MatchString(t)
			c.proxy = c.proxy || djangoProxy.MatchString(t)
		}
		if _, dup := classes[m[1]]; !dup {
			order = append(order, m[1])
		}
		classes[m[1]] = c
	}
	if len(order) == 0 {
		return nil
	}

	imports := pyImports(lexIndented(src))
	modelsFile := djangoModelsModule(strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(path), ".py"), "/", "."))
	// kind settles a class within the file: a model, or one that is a model if
	// one of the bases returned is.
	var kind func(name string, seen map[string]bool) (bool, []model.InheritBase)
	kind = func(name string, seen map[string]bool) (bool, []model.InheritBase) {
		if seen[name] {
			return false, nil
		}
		seen[name] = true
		var open []model.InheritBase
		for _, b := range classes[name].bases {
			if classes[b] != nil {
				isModel, more := kind(b, seen)
				if isModel {
					return true, nil
				}
				open = append(open, more...)
				continue
			}
			ref, isModel := djangoBase(b, imports)
			if isModel {
				return true, nil
			}
			if strings.HasPrefix(ref.Module, "django.") && !djangoModelsModule(ref.Module) {
				continue // forms.ModelForm, admin.ModelAdmin
			}
			if ref.Class != "" && (modelsFile || djangoModelsModule(ref.Module) || strings.HasSuffix(ref.Class, "Model")) {
				open = append(open, ref)
			}
		}
		return false, open
	}

	label := djangoAppLabelOf(path)
	entity := func(name string) (ormEntity, bool) {
		c := classes[name]
		e := ormEntity{receiver: name, line: c.line, table: c.table, certain: c.table != "", verb: "django.model"}
		isModel, open := kind(name, map[string]bool{})
		if c.abstract || !isModel && len(open) == 0 {
			return e, false
		}
		if e.certain {
			return e, true
		}
		if c.appLabel != "" {
			e.table = c.appLabel + "_" + strings.ToLower(name)
		} else if label != "" {
			e.table = label + "_" + strings.ToLower(name)
		}
		if !isModel && e.table != "" {
			rule := model.InheritOwn
			if c.proxy {
				rule = model.InheritProxy
			}
			e.table = model.InheritRef{Class: name, Table: e.table, Rule: rule, Bases: open}.String()
		}
		return e, true
	}
	var ents []ormEntity
	for _, name := range order {
		e, ok := entity(name)
		if !ok {
			continue
		}
		if classes[name].proxy {
			// A proxy has no table: it is its concrete base under another
			// name. One of this file is followed to that base.
			base, seen := name, map[string]bool{}
			for base != "" && classes[base].proxy && !seen[base] {
				seen[base] = true
				next := ""
				for _, b := range classes[base].bases {
					if classes[b] != nil && !classes[b].abstract {
						next = b
						break
					}
				}
				base = next
			}
			if base != "" && base != name {
				of, ok := entity(base)
				if !ok {
					continue
				}
				e.table, e.certain, e.shared = of.table, of.certain, true
			} else if _, staged := model.ParseInheritRef(e.table); !staged {
				continue
			}
		}
		ents = append(ents, e)
	}
	return ents
}

// djangoAppLabelOf is the label Django gives the app holding a file: the name
// of its directory, or of the one above it for a models package
// (`shop/models/order.py`).
func djangoAppLabelOf(path string) string {
	dir := filepath.ToSlash(filepath.Dir(filepath.ToSlash(path)))
	parts := strings.Split(dir, "/")
	for i, p := range parts {
		if p == "models" && i > 0 {
			return parts[i-1]
		}
	}
	label := parts[len(parts)-1]
	if label == "." {
		return ""
	}
	return label
}

// djangoBase reads one base as it is written: Django's own Model
// (`models.Model`, `Model` imported from django.db.models), or the class it
// names and the module that class is imported from.
func djangoBase(b string, imports map[string]pyImport) (ref model.InheritBase, isModel bool) {
	qual, name := "", b
	if k := strings.LastIndexByte(b, '.'); k >= 0 {
		qual, name = b[:k], b[k+1:]
	}
	if name == "" || !isWordByte(name[0]) {
		return ref, false
	}
	module := qual
	if qual == "" {
		imp, ok := imports[name]
		if !ok {
			if name == "Model" {
				return ref, true
			}
			if !strings.HasSuffix(name, "Model") {
				// object, Exception, a class of a star import: no model
				// anyone states.
				return ref, false
			}
			return model.InheritBase{Class: name}, false
		}
		module, name = imp.module, imp.name
	} else if first, rest, _ := strings.Cut(qual, "."); imports[first].module != "" {
		// `from core import models as base` then base.AuditModel.
		imp := imports[first]
		module = strings.TrimSuffix(imp.module, ".") + "." + imp.name
		if strings.HasSuffix(imp.module, ".") {
			module = imp.module + imp.name
		}
		if rest != "" {
			module += "." + rest
		}
	}
	if name == "Model" && (module == "models" || strings.HasSuffix(module, ".models")) {
		return ref, true
	}
	return model.InheritBase{Module: module, Class: name}, false
}

// djangoImportedSites reads `Model.objects.<verb>` where Model is a class
// this file imports from a models module (`from .models import Article`):
// the views and serializers that query a model are rarely the file that
// declares it. Each use is staged as a reference to the imported class
// (EntityRef) for the whole-run pass to bind to the table the model's own
// file declares. Classes declared here (local) are read by the caller.
func djangoImportedSites(src string, local map[string]bool) []ORMStatement {
	if !strings.Contains(src, ".objects") {
		return nil
	}
	var ents []ormEntity
	for name, imp := range pyImports(lexIndented(src)) {
		if local[name] || !isTypeName(name) || !djangoModelsModule(imp.module) {
			continue
		}
		ents = append(ents, ormEntity{receiver: name + ".objects", table: EntityRef(imp.module, imp.name), certain: true})
	}
	if len(ents) == 0 {
		return nil
	}
	return ormSites("django", strings.Split(src, "\n"), ents, djangoMethods)
}

// djangoModelsModule reports whether a Python module path is a models module
// (`.models`, `app.models`, `app.models.user`), where Django keeps models.
func djangoModelsModule(module string) bool {
	for _, part := range strings.Split(strings.TrimLeft(module, "."), ".") {
		if part == "models" {
			return true
		}
	}
	return false
}
