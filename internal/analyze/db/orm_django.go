package db

import (
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Django ORM. A model's table is Meta.db_table when stated, otherwise
// `<app_label>_<lowercased class name>`; the app label is taken from the
// directory holding the file, which is Django's own default for an app
// without an explicit label. That convention is never certain.

var (
	djangoModelClass = relazy.New(`^class\s+(\w+)\s*\(([^)]*)\)\s*:`)
	djangoDBTable    = relazy.New(`^db_table\s*=\s*["']([^"']+)["']`)
	djangoAbstract   = relazy.New(`^abstract\s*=\s*True`)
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
		return nil
	}
	label := filepath.Base(filepath.Dir(filepath.ToSlash(path)))
	if label == "." || label == "/" || label == "" {
		label = ""
	}
	lines := strings.Split(src, "\n")
	var ents []ormEntity
	for i, l := range lines {
		m := djangoModelClass.FindStringSubmatch(l)
		if m == nil || !djangoModelBases(m[2]) {
			continue
		}
		table, certain, abstract := "", false, false
		for _, b := range ormBody(lines, i, pyAnyClass) {
			t := strings.TrimSpace(b)
			if d := djangoDBTable.FindStringSubmatch(t); d != nil {
				table, certain = d[1], true
			}
			if djangoAbstract.MatchString(t) {
				abstract = true
			}
		}
		if abstract {
			continue
		}
		if table == "" && label != "" {
			table = label + "_" + strings.ToLower(m[1])
		}
		ents = append(ents, ormEntity{receiver: m[1], line: i + 1, table: table, certain: certain, verb: "django.model"})
	}
	out := ormDeclarations("django", ents)
	for i := range ents {
		ents[i].receiver += ".objects"
	}
	return append(out, ormSites("django", lines, ents, djangoMethods)...)
}

// djangoModelBases reports whether a class's base list names a model: a base
// whose last name ends in "Model" (`models.Model`, `TimestampedModel`),
// qualified by nothing or by a models module. `serializers.ModelSerializer`,
// `forms.ModelForm` and `admin.ModelAdmin` hold the word and are not models.
func djangoModelBases(bases string) bool {
	for _, b := range strings.Split(bases, ",") {
		b = strings.TrimSpace(b)
		if b == "" || strings.Contains(b, "=") {
			continue
		}
		qual, name := "", b
		if k := strings.LastIndexByte(b, '.'); k >= 0 {
			qual, name = b[:k], b[k+1:]
		}
		if !strings.HasSuffix(name, "Model") {
			continue
		}
		if qual == "" || qual == "models" || strings.HasSuffix(qual, ".models") {
			return true
		}
	}
	return false
}
