package parse

import (
	"bytes"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Template expressions
//
// A component's template calls into its script: `@click="onDelete"`,
// `v-on:submit="save(form)"`, `:title="fmt(date)"` and `{{ fmt(date) }}` in Vue;
// `on:click={toggle}`, `onclick={toggle}` and `{format(date)}` in Svelte and
// Astro. Those are the only call sites some functions have, and without them
// callers of `onDelete` answered with nothing.
//
// templateCalls returns each as a bare call of the name, at its line in the
// file, so the resolver binds it like the script's own `onDelete()`: to the
// definition in this file, or through the import that names it. Only a name
// the component's script defines or imports is returned. A name it does not
// is a global (`$t`, `$router`), a template-local (`v-for="item in items"`,
// `{#each items as item}`), or an expression the template evaluates on its
// own, and naming it would bind it by name to whatever shares it.
//
// What is read:
//   - an event attribute whose value is a single name (`@click="onDelete"`,
//     `on:click={toggle}`) is a call of that name: the framework calls it;
//   - in any template expression, `name(` not preceded by `.` is a call.
//
// Not read: a member call (`store.save()`), whose receiver the template does
// not type, and a name used as a value (`:items="list"`).

var (
	// vueAttr is a Vue directive or binding with a quoted value: @x, v-on:x,
	// :x, v-bind:x, v-if, v-for... (group 1 the attribute, 2 the value).
	vueAttr = relazy.New(`\s((?:@|:|v-|#)[\w:.\-\[\]]*)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	// mustache is a Vue interpolation.
	mustache = relazy.New(`\{\{([\s\S]*?)\}\}`)
	// braceExpr is a Svelte or Astro expression, one level of nested braces.
	braceExpr = relazy.New(`\{((?:[^{}]|\{[^{}]*\})*)\}`)
	// svelteEvent is the attribute in front of a brace expression that makes
	// it an event handler: on:click= (Svelte 4) or onclick= (Svelte 5).
	svelteEvent = relazy.New(`\s(on:[\w|]+|on[a-z]+)\s*=\s*$`)
	// bareCall is `name(` where nothing but an operator, a space or the start
	// comes before the name.
	bareCall = relazy.New(`(?:^|[^\w$.\])'"` + "`" + `])([A-Za-z_$][\w$]*)\s*\(`)
	// loneName is an expression that is one identifier.
	loneName = relazy.New(`^\s*([A-Za-z_$][\w$]*)\s*$`)
)

// templateKeywords are words of the expression language, never calls.
var templateKeywords = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "return": true, "typeof": true,
	"new": true, "function": true, "await": true, "async": true, "each": true, "await_": true,
}

func templateCalls(language string, src []byte, blocks [][]int, own map[string]bool) []Reference {
	if len(own) == 0 {
		return nil
	}
	masked := markupOnly(src, blocks)
	var out []Reference
	seen := map[[2]int]bool{}
	emit := func(name string, at int) {
		if !own[name] || templateKeywords[name] {
			return
		}
		line := bytes.Count(masked[:at], []byte("\n")) + 1
		k := [2]int{line, len(name)}
		if seen[k] {
			// One reference per name and line is enough: the call site.
			return
		}
		seen[k] = true
		col := at - lineStart(masked, at)
		out = append(out, Reference{
			Name:         name,
			Kind:         "reference.call",
			ReceiverKind: model.ReceiverBare,
			ArgCount:     model.ArityUnknown,
			Range: model.Range{
				Start: model.Position{Line: line, Col: col},
				End:   model.Position{Line: line, Col: col + len(name)},
			},
		})
	}
	calls := func(expr []byte, off int) {
		for _, m := range bareCall.FindAllSubmatchIndex(expr, -1) {
			emit(string(expr[m[2]:m[3]]), off+m[2])
		}
	}
	handler := func(expr []byte, off int) bool {
		if m := loneName.FindSubmatchIndex(expr); m != nil {
			emit(string(expr[m[2]:m[3]]), off+m[2])
			return true
		}
		return false
	}

	switch language {
	case "vue":
		for _, m := range vueAttr.FindAllSubmatchIndex(masked, -1) {
			attr := string(masked[m[2]:m[3]])
			vs, ve := m[4], m[5]
			if vs < 0 {
				vs, ve = m[6], m[7]
			}
			expr := masked[vs:ve]
			if (strings.HasPrefix(attr, "@") || strings.HasPrefix(attr, "v-on:")) && handler(expr, vs) {
				continue
			}
			calls(expr, vs)
		}
		for _, m := range mustache.FindAllSubmatchIndex(masked, -1) {
			calls(masked[m[2]:m[3]], m[2])
		}
	case "svelte", "astro":
		for _, m := range braceExpr.FindAllSubmatchIndex(masked, -1) {
			es, ee := m[2], m[3]
			expr := masked[es:ee]
			if t := bytes.TrimSpace(expr); len(t) > 0 && (t[0] == '#' || t[0] == ':' || t[0] == '/' || t[0] == '@') {
				// {#if x}, {:else if x}, {#each xs as x}, {@html x}: the
				// expression is what follows the keyword.
				i := bytes.IndexAny(expr, " \t\n")
				if i < 0 {
					continue
				}
				if string(t[:min(len(t), len("#snippet"))]) == "#snippet" {
					// `{#snippet row(x = f())}` declares row; only what follows the
					// name can call.
					open := bytes.IndexByte(expr, '(')
					if open < 0 {
						continue
					}
					i = open
				}
				calls(expr[i:], es+i)
				continue
			}
			if svelteEvent.Match(masked[lineStart(masked, m[0]):m[0]]) && handler(expr, es) {
				continue
			}
			calls(expr, es)
		}
	}
	return out
}

// scriptNames are the names a component's script makes callable from its
// template: its own top-level definitions and the names it imports.
func scriptNames(syms []model.Symbol, imports []Import) map[string]bool {
	own := map[string]bool{}
	for _, s := range syms {
		switch s.Kind {
		case model.KindFunction, model.KindMethod, model.KindConstant, model.KindVariable, model.KindField:
			own[s.Name] = true
		}
	}
	for _, imp := range imports {
		if a := strings.TrimPrefix(imp.Alias, memberAliasPrefix); a != "" {
			own[a] = true
		}
	}
	return own
}
