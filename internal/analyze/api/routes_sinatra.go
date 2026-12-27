package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Sinatra (Ruby)
//
// A Sinatra route is a verb call with a literal path and a block:
// `get '/users/:id' do ... end`. The file must require sinatra or subclass
// Sinatra::Base, and the verb must open a block on the same line, so a
// Rack::Test call in a spec (`get '/users/1'`, no block) is not a route.
// sinatra-contrib's `namespace '/api' do` prefixes the routes inside it.
//
// A classic app (`require 'sinatra'`) serves from the root: ConfidenceHigh. A
// modular app (`class App < Sinatra::Base`) is mounted by config.ru or by a
// parent app under a prefix this file does not show: ConfidenceMedium, as for
// Django.

var (
	sinatraClassic = relazy.New(`(?m)^\s*require\s+['"]sinatra['"]`)
	sinatraModular = relazy.New(`<\s*Sinatra::(?:Base|Application)\b`)
	sinatraVerb    = relazy.New(`^(get|post|put|patch|delete)\s*\(?\s*['"]([^'"]*)['"]`)
	sinatraNS      = relazy.New(`^namespace\s*\(?\s*['"]([^'"]*)['"]`)
	rubyOpener     = relazy.New(`^(?:if|unless|case|begin|while|until|for|def|class|module)\b`)
)

// extractSinatra reads the routes of a Sinatra application from the syntax
// tree: a receiverless verb call with a literal path that opens a block, at
// the top of a classic application or in the body of a class of a modular
// one, under the `namespace` blocks around it. The block is the handler, and
// the Ruby parser gives it a symbol (parse.SinatraHandlerName) the route names.
func extractSinatra(lines []string) []Route {
	src := strings.Join(lines, "\n")
	modular := sinatraModular.MatchString(src)
	classic := sinatraClassic.MatchString(src)
	if !modular && !classic {
		return nil
	}
	stmts, ok := dslProgram("ruby", []byte(src))
	if !ok {
		return extractSinatraLines(lines)
	}
	var out []Route
	var walk func(list []*dslNode, raw, prefix, class string, depth int)
	walk = func(list []*dslNode, raw, prefix, class string, depth int) {
		if depth > 64 {
			return
		}
		for _, n := range list {
			switch n.Kind {
			case dslDef:
				if n.Tag == "class" || n.Tag == "module" {
					walk(n.Body, "", "", n.S, depth+1)
				}
				continue
			case dslOther:
				walk(n.Body, raw, prefix, class, depth+1)
				continue
			case dslCall:
			default:
				continue
			}
			if n.Recv != nil || !n.HasBlock {
				continue
			}
			lit, isLit := "", false
			if a := n.arg(0); a != nil && a.Kind == dslStr && !a.Dyn {
				lit, isLit = a.S, true
			}
			verb, isVerb := railsVerbs[n.S]
			switch {
			case n.S == "namespace":
				if !isLit {
					walk(n.Body, raw, joinRoutePath(prefix, UnreadPart), class, depth+1)
					continue
				}
				walk(n.Body, raw+lit, joinRoutePath(prefix, lit), class, depth+1)
			case isVerb:
				if !isLit {
					continue // a pattern or a computed path: not a literal route
				}
				conf := model.ConfidenceHigh
				if class != "" || !classic {
					// A modular application is mounted by config.ru or a
					// parent application under a prefix this file does not show.
					conf = model.ConfidenceMedium
				}
				out = append(out, Route{
					Method: verb, Path: joinRoutePath(prefix, lit),
					// The block's symbol is a function of the file, in a class
					// body as well: the name binds it, with no receiver.
					Handler:   parse.SinatraHandlerName(n.S, raw, lit),
					Framework: FrameworkSinatra, Line: n.Line, Confidence: conf,
				})
			default:
				walk(n.Body, raw, prefix, class, depth+1)
			}
		}
	}
	walk(stmts, "", "", "", 0)
	return out
}

// extractSinatraLines is the line scan extractSinatra falls back to when the
// file has no syntax tree.
func extractSinatraLines(lines []string) []Route {
	src := strings.Join(lines, "\n")
	modular := sinatraModular.MatchString(src)
	if !modular && !sinatraClassic.MatchString(src) {
		return nil
	}
	conf := model.ConfidenceHigh
	if modular {
		conf = model.ConfidenceMedium
	}
	var out []Route
	stack := []string{""}
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "end" || strings.HasPrefix(line, "end ") || strings.HasPrefix(line, "end)") {
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		prefix := stack[len(stack)-1]
		opensDo := railsBlockDo.MatchString(line)
		if m := sinatraNS.FindStringSubmatch(line); m != nil && opensDo {
			stack = append(stack, joinRoutePath(prefix, m[1]))
			continue
		}
		if m := sinatraVerb.FindStringSubmatch(line); m != nil && (opensDo || strings.Contains(line, "{")) &&
			!strings.Contains(m[2], "#{") {
			out = append(out, Route{
				Method: strings.ToUpper(m[1]), Path: joinRoutePath(prefix, m[2]),
				Framework: FrameworkSinatra, Line: i + 1, Confidence: conf,
			})
		}
		if opensDo || rubyOpener.MatchString(line) && !rubyOneLineEnd(line) {
			stack = append(stack, prefix)
		}
	}
	return out
}

// rubyOneLineEnd reports a block opened and closed on one line: `def x; end`.
func rubyOneLineEnd(line string) bool {
	return strings.HasSuffix(line, " end") || strings.HasSuffix(line, ";end")
}
