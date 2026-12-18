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

// Angular templates.
//
// An Angular component's template is markup in another file (`templateUrl`)
// or a string in its decorator (`template: `...``), and it is where most of the
// component's methods are called from: `(click)="deleteArticle()"`,
// `[disabled]="isBusy()"`, `{{ format(date) }}`, `@if (canEdit())`. The parser
// of the class's file never sees an .html file, so those calls had no edge and
// `callers deleteArticle` found nothing.
//
// bindAngularTemplates reads each component's decorator from the index's own
// copy of its file and writes, after every file is indexed:
//
//	template -CALLS->        member     a call, or an event handler named alone
//	template -INSTANTIATES-> component  a tag matching a component's selector
//
// The template end is the .html file's top-level symbol, or for an inline
// template the component class. A call binds only to a member of that
// component's own class, which is what Angular evaluates a template
// expression against, so it is high. A tag binds only to the one component
// whose element selector it is; a selector two components declare binds
// neither. Both are inferred, never exact: nothing compiled the template.

type ngComponent struct {
	file, class string
	classID     int64
	selectors   []string
	templateURL string
	inline      string
	inlineLine  int
	members     map[string]int64
}

var (
	ngDecorator = regexp.MustCompile(`@Component\s*\(\s*\{`)
	ngClass     = regexp.MustCompile(`\bclass\s+([A-Za-z_$][\w$]*)`)
	ngSelector  = regexp.MustCompile(`\bselector\s*:\s*['"]([^'"]+)['"]`)
	ngURL       = regexp.MustCompile(`\btemplateUrl\s*:\s*['"]([^'"]+)['"]`)
	ngInline    = regexp.MustCompile("\\btemplate\\s*:\\s*`")
	// ngBinding is an attribute bound to an expression: (event), [prop],
	// [(model)], *ngIf, bind-x, on-x (group 1 the attribute, 2/3 the value).
	ngBinding = regexp.MustCompile(`\s(\([\w.:-]+\)|\[\(?[\w.:@-]+\)?\]|\*[\w]+|on-[\w-]+|bind-[\w-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	// ngInterp is an interpolation; ngBlock a control-flow block's expression.
	ngInterp = regexp.MustCompile(`\{\{([\s\S]*?)\}\}`)
	ngBlock  = regexp.MustCompile(`@(?:if|for|switch|case|defer)\s*\(([^)]*(?:\([^)]*\)[^)]*)*)\)`)
	ngCall   = regexp.MustCompile(`(?:^|[^\w$.\])'"])([A-Za-z_$][\w$]*)\s*\(`)
	ngLone   = regexp.MustCompile(`^\s*([A-Za-z_$][\w$]*)\s*$`)
	ngTag    = regexp.MustCompile(`<([a-z][\w]*(?:-[\w]+)+)[\s/>]`)
	// ngElement is an element selector (`app-favorite-button`), not an
	// attribute or class selector.
	ngElement = regexp.MustCompile(`^[a-z][\w]*(-[\w]+)+$`)
)

// AngularStats reports one pass.
type AngularStats struct {
	Components int
	Edges      int
}

func bindAngularTemplates(ctx context.Context, r *registry.Registry, runID int64) (AngularStats, error) {
	var st AngularStats
	paths, err := r.FilesReferencing(ctx, runID, "Component", []string{"typescript", "tsx"})
	if err != nil || len(paths) == 0 {
		return st, err
	}
	files, err := r.RunFilePaths(ctx, runID)
	if err != nil {
		return st, err
	}
	var comps []ngComponent
	for _, p := range paths {
		src, err := r.FileContent(ctx, runID, p)
		if err != nil || !strings.Contains(src, "@Component") {
			continue
		}
		fid := files[p]
		syms, err := r.FileSymbols(ctx, fid)
		if err != nil {
			return st, err
		}
		comps = append(comps, ngComponents(p, src, syms)...)
	}
	st.Components = len(comps)

	// An element selector names one component; one two components declare
	// names neither.
	bySelector := map[string]int64{}
	for _, c := range comps {
		for _, s := range c.selectors {
			if prev, ok := bySelector[s]; ok && prev != c.classID {
				bySelector[s] = 0
				continue
			}
			bySelector[s] = c.classID
		}
	}

	var out []model.Edge
	add := func(src, dst int64, kind model.EdgeKind, ev string, line int, detail string) {
		if src == 0 || dst == 0 || src == dst {
			return
		}
		out = append(out, model.Edge{SrcID: src, DstID: dst, Kind: kind, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: ev, Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: detail}})
	}
	for _, c := range comps {
		text, ev, base, src := c.inline, c.file, c.inlineLine, c.classID
		if c.templateURL != "" {
			p := path.Clean(path.Join(path.Dir(c.file), c.templateURL))
			fid, ok := files[p]
			if !ok {
				continue
			}
			t, err := r.FileContent(ctx, runID, p)
			if err != nil {
				continue
			}
			id, err := r.FileCaller(ctx, runID, fid, p)
			if err != nil {
				return st, err
			}
			text, ev, base, src = t, p, 1, id
		}
		if text == "" {
			continue
		}
		for _, u := range templateUses(text) {
			line := base + u.line - 1
			if u.tag != "" {
				add(src, bySelector[u.tag], model.EdgeInstantiates, ev, line, "template <"+u.tag+">")
				continue
			}
			add(src, c.members[u.name], model.EdgeCalls, ev, line, "template of "+c.class)
		}
	}
	n, err := r.AddResolvedEdges(ctx, runID, out)
	st.Edges = n
	return st, err
}

// ngComponents reads the @Component decorators of one file.
func ngComponents(file, src string, syms []registry.EnclosingSymbol) []ngComponent {
	var out []ngComponent
	for _, loc := range ngDecorator.FindAllStringIndex(src, -1) {
		open := loc[1] - 1
		end := matchBrace(src, open)
		if end < 0 {
			continue
		}
		obj := src[open : end+1]
		m := ngClass.FindStringSubmatch(src[end:])
		if m == nil {
			continue
		}
		c := ngComponent{file: file, class: m[1], members: map[string]int64{}}
		var cls registry.EnclosingSymbol
		for _, s := range syms {
			if s.Name == c.class && s.Kind == string(model.KindClass) && s.StartLine >= lineAt(src, end) {
				cls = s
				break
			}
		}
		if cls.ID == 0 {
			continue
		}
		c.classID = cls.ID
		for _, s := range syms {
			if s.ID != cls.ID && s.StartLine >= cls.StartLine && s.StartLine <= cls.EndLine &&
				(s.Kind == string(model.KindMethod) || s.Kind == string(model.KindField) || s.Kind == string(model.KindFunction)) {
				if _, dup := c.members[s.Name]; !dup {
					c.members[s.Name] = s.ID
				}
			}
		}
		if sm := ngSelector.FindStringSubmatch(obj); sm != nil {
			for _, sel := range strings.Split(sm[1], ",") {
				if sel = strings.TrimSpace(sel); ngElement.MatchString(sel) {
					c.selectors = append(c.selectors, sel)
				}
			}
		}
		if um := ngURL.FindStringSubmatch(obj); um != nil && !strings.Contains(um[1], "$") {
			c.templateURL = um[1]
		} else if im := ngInline.FindStringIndex(obj); im != nil {
			start := open + im[1]
			if stop := strings.IndexByte(src[start:], '`'); stop >= 0 {
				c.inline = src[start : start+stop]
				c.inlineLine = lineAt(src, start)
			}
		}
		out = append(out, c)
	}
	return out
}

type templateUse struct {
	name, tag string
	line      int
}

// templateUses lists the calls and component tags of one Angular template,
// each with its line in the template. A call is `name(` not preceded by `.`
// in any bound expression, or an event binding's value when it is one name.
func templateUses(t string) []templateUse {
	var out []templateUse
	seen := map[templateUse]bool{}
	use := func(u templateUse) {
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	calls := func(expr string, off int, event bool) {
		if event {
			if m := ngLone.FindStringSubmatchIndex(expr); m != nil {
				use(templateUse{name: expr[m[2]:m[3]], line: lineAt(t, off+m[2])})
				return
			}
		}
		for _, m := range ngCall.FindAllStringSubmatchIndex(expr, -1) {
			use(templateUse{name: expr[m[2]:m[3]], line: lineAt(t, off+m[2])})
		}
	}
	for _, m := range ngBinding.FindAllStringSubmatchIndex(t, -1) {
		vs, ve := m[4], m[5]
		if vs < 0 {
			vs, ve = m[6], m[7]
		}
		attr := t[m[2]:m[3]]
		calls(t[vs:ve], vs, strings.HasPrefix(attr, "(") || strings.HasPrefix(attr, "on-"))
	}
	for _, m := range ngInterp.FindAllStringSubmatchIndex(t, -1) {
		calls(t[m[2]:m[3]], m[2], false)
	}
	for _, m := range ngBlock.FindAllStringSubmatchIndex(t, -1) {
		calls(t[m[2]:m[3]], m[2], false)
	}
	for _, m := range ngTag.FindAllStringSubmatchIndex(t, -1) {
		use(templateUse{tag: t[m[2]:m[3]], line: lineAt(t, m[2])})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].line < out[j].line })
	return out
}

// matchBrace is the offset of the brace closing the one at open, skipping
// strings and template literals; -1 when it is not closed.
func matchBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'', '"', '`':
			for i++; i < len(s) && s[i] != c; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func lineAt(s string, off int) int { return strings.Count(s[:off], "\n") + 1 }
