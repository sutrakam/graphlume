package pipeline

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Globally registered Vue components.
//
// `app.component('AppLink', AppLink)` makes <AppLink> (and <app-link>) usable
// in every template without an import, so the parser of a component, which
// binds a tag only through the component's own imports, leaves it out.
// bindVueGlobalComponents reads each registration, finds the component the
// registering file imports under that local name, and links every Vue
// template that renders the tag to it:
//
//	component -INSTANTIATES-> registered component   high
//
// A registration whose import does not name exactly one indexed component file
// links nothing. A file that also imports the component locally gets the same
// edge from its parse, and the duplicate is not written twice.

var (
	vueRegister = regexp.MustCompile(`\.component\(\s*['"]([A-Za-z][\w-]*)['"]\s*,\s*([A-Za-z_$][\w$]*)\s*\)`)
	jsImportAs  = regexp.MustCompile(`(?m)^\s*import\s+([A-Za-z_$][\w$]*)\s+from\s+['"]([^'"]+)['"]`)
	vueScript   = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>|<style\b[^>]*>.*?</style>|<!--.*?-->`)
)

func bindVueGlobalComponents(ctx context.Context, r *registry.Registry, runID int64) (int, error) {
	regs, err := r.FilesReferencing(ctx, runID, "component", []string{"typescript", "javascript", "tsx"})
	if err != nil || len(regs) == 0 {
		return 0, err
	}
	files, err := r.RunFilePaths(ctx, runID)
	if err != nil {
		return 0, err
	}
	type global struct {
		tag, from string
		classID   int64
	}
	var globals []global
	for _, p := range regs {
		src, err := r.FileContent(ctx, runID, p)
		if err != nil || !strings.Contains(src, ".component(") {
			continue
		}
		imports := map[string]string{}
		for _, m := range jsImportAs.FindAllStringSubmatch(src, -1) {
			imports[m[1]] = m[2]
		}
		for _, m := range vueRegister.FindAllStringSubmatch(src, -1) {
			target := componentFile(files, p, imports[m[2]])
			if target == "" {
				continue
			}
			id, err := componentClass(ctx, r, files[target], target)
			if err != nil {
				return 0, err
			}
			if id != 0 {
				globals = append(globals, global{tag: m[1], from: p, classID: id})
			}
		}
	}
	if len(globals) == 0 {
		return 0, nil
	}
	var vue []string
	for p := range files {
		if strings.HasSuffix(p, ".vue") {
			vue = append(vue, p)
		}
	}
	sort.Strings(vue)
	var out []model.Edge
	for _, p := range vue {
		src, err := r.FileContent(ctx, runID, p)
		if err != nil {
			continue
		}
		markup := vueScript.ReplaceAllStringFunc(src, func(s string) string {
			return strings.Repeat("\n", strings.Count(s, "\n"))
		})
		var self int64
		for _, g := range globals {
			line := tagLine(markup, g.tag)
			if line == 0 {
				continue
			}
			if self == 0 {
				if self, err = componentClass(ctx, r, files[p], p); err != nil {
					return 0, err
				}
				if self == 0 {
					break
				}
			}
			if self == g.classID {
				continue
			}
			out = append(out, model.Edge{SrcID: self, DstID: g.classID, Kind: model.EdgeInstantiates,
				Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{FilePath: p, Range: model.Range{Start: model.Position{Line: line}},
					Source: model.SourceSourceCode, Detail: "global component <" + g.tag + "> (registered in " + g.from + ")"}})
		}
	}
	return r.AddResolvedEdges(ctx, runID, out)
}

// tagLine is the line of the first <Tag or <tag-name element, 0 when none.
func tagLine(markup, tag string) int {
	for _, spelled := range []string{tag, kebab(tag)} {
		re := regexp.MustCompile(`<` + regexp.QuoteMeta(spelled) + `[\s/>]`)
		if loc := re.FindStringIndex(markup); loc != nil {
			return strings.Count(markup[:loc[0]], "\n") + 1
		}
	}
	return 0
}

// kebab maps AppLink to app-link.
func kebab(s string) string {
	var b strings.Builder
	for i, c := range s {
		if c >= 'A' && c <= 'Z' {
			if i > 0 {
				b.WriteByte('-')
			}
			c += 'a' - 'A'
		}
		b.WriteRune(c)
	}
	return b.String()
}

// componentFile is the one indexed .vue file an import path names: relative
// to the importer, or by its trailing segments for an alias (`@/`, `src/`,
// `~/`).
func componentFile(files map[string]int64, importer, spec string) string {
	if !strings.HasSuffix(spec, ".vue") {
		return ""
	}
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		p := path.Clean(path.Join(path.Dir(importer), spec))
		if _, ok := files[p]; ok {
			return p
		}
		return ""
	}
	tail := spec
	for _, a := range []string{"@/", "~/", "@@/", "~~/"} {
		tail = strings.TrimPrefix(tail, a)
	}
	hit := ""
	for p := range files {
		if p == tail || strings.HasSuffix(p, "/"+tail) {
			if hit != "" {
				return ""
			}
			hit = p
		}
	}
	return hit
}

// componentClass is the class symbol a component file defines (its stem).
func componentClass(ctx context.Context, r *registry.Registry, fileID int64, p string) (int64, error) {
	if fileID == 0 {
		return 0, nil
	}
	syms, err := r.FileSymbols(ctx, fileID)
	if err != nil {
		return 0, err
	}
	stem := strings.TrimSuffix(path.Base(p), path.Ext(p))
	for _, s := range syms {
		if s.Kind == string(model.KindClass) && s.Name == stem && s.StartLine == 1 {
			return s.ID, nil
		}
	}
	return 0, nil
}
