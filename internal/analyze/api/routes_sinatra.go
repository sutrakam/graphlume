package api

import (
	"strings"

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

func extractSinatra(lines []string) []Route {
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
