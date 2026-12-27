package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Grape (Ruby)
//
// A Grape API is a class that subclasses Grape::API. `prefix` and a path
// `version` lead every route; `resource`/`namespace`/`group`/`segment` blocks
// add a segment and `route_param :id` adds `/:id`; a verb with a block is a
// route, its literal argument (if any) the last segment.
//
// A Grape API is always mounted — `mount Shop::API` in a parent API or in
// config/routes.rb — at a path this file does not show, so every route is
// ConfidenceMedium, as for Django.

var (
	grapeGate    = relazy.New(`<\s*Grape::API\b`)
	grapeVerb    = relazy.New(`^(get|post|put|patch|delete)\b\s*\(?\s*(?:['"]([^'"]*)['"]|:(\w+))?`)
	grapeScope   = relazy.New(`^(?:resources?|namespace|group|segment)\s*\(?\s*(?:['"]([^'"]*)['"]|:(\w+))`)
	grapeParam   = relazy.New(`^route_param\s*\(?\s*:(\w+)`)
	grapePrefix  = relazy.New(`^prefix\s*\(?\s*(?:['"]([^'"]*)['"]|:(\w+))`)
	grapeVersion = relazy.New(`^version\s*\(?\s*['"]([^'"]+)['"]`)
	// The same words with a constant or a method for the path.
	grapeUnread = relazy.New(`^(?:resources?|namespace|group|segment|prefix)\b\s*\(?\s*(?:[A-Z]\w*|\w+\.\w)`)
	// A verb whose path is a constant or a method's value.
	grapeVerbUnread = relazy.New(`^(?:get|post|put|patch|delete)\b\s*\(?\s*(?:[A-Z@]\w*|\w+\.\w)`)
	grapeUsing      = relazy.New(`\busing:\s*:(\w+)`)
)

func extractGrape(lines []string) []Route {
	if !grapeGate.MatchString(strings.Join(lines, "\n")) {
		return nil
	}
	var out []Route
	prefix, version := "", ""
	stack := []string{""}
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "end" || strings.HasPrefix(line, "end ") {
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if m := grapePrefix.FindStringSubmatch(line); m != nil {
			prefix = m[1] + m[2]
			continue
		}
		if strings.HasPrefix(line, "prefix") && grapeUnread.MatchString(line) {
			prefix = UnreadPart
			continue
		}
		if m := grapeVersion.FindStringSubmatch(line); m != nil {
			// Grape's default versioning strategy is the path; header and
			// parameter versions add nothing to it.
			if u := grapeUsing.FindStringSubmatch(line); u == nil || u[1] == "path" {
				version = m[1]
			}
			continue
		}
		base := stack[len(stack)-1]
		opensDo := railsBlockDo.MatchString(line)
		if opensDo {
			if m := grapeScope.FindStringSubmatch(line); m != nil {
				stack = append(stack, joinRoutePath(base, m[1]+m[2]))
				continue
			}
			if grapeUnread.MatchString(line) {
				stack = append(stack, joinRoutePath(base, UnreadPart))
				continue
			}
			if m := grapeParam.FindStringSubmatch(line); m != nil {
				stack = append(stack, joinRoutePath(base, ":"+m[1]))
				continue
			}
		}
		if m := grapeVerb.FindStringSubmatch(line); m != nil && (opensDo || strings.Contains(line, "{")) {
			own := m[2] + m[3]
			if grapeVerbUnread.MatchString(line) {
				own = UnreadPart
			}
			p := joinRoutePath(joinRoutePath(prefix, version), joinRoutePath(base, own))
			if p == "" {
				p = "/"
			}
			out = append(out, Route{
				Method: strings.ToUpper(m[1]), Path: p,
				Framework: FrameworkGrape, Line: i + 1, Confidence: model.ConfidenceMedium,
			})
		}
		if opensDo || rubyOpener.MatchString(line) && !rubyOneLineEnd(line) {
			stack = append(stack, base)
		}
	}
	return out
}
