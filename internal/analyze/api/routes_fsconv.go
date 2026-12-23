package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- file-system routing
//
// Next.js pages and server actions, SvelteKit, Nuxt and Remix declare a route
// by where its file sits. The path comes from the directories, and a file
// outside the framework's tree yields nothing. Handlers are proven by the
// file's own exports (a verb, a loader, a default handler), never by its name.

var (
	nextPageFile   = relazy.New(`^page\.(?:ts|tsx|js|jsx|mjs)$`)
	useServerLine  = relazy.New(`^["']use server["']\s*;?\s*$`)
	exportedAsync  = relazy.New(`^export\s+async\s+function\s+(\w+)\s*\(`)
	exportedAction = relazy.New(`^export\s+const\s+(\w+)\s*(?::[^=]+)?=\s*async\b`)

	svelteServerFile    = relazy.New(`^\+server\.(?:ts|js)$`)
	sveltePageFile      = relazy.New(`^\+page(?:\.server)?\.(?:ts|js)$`)
	sveltePageComponent = relazy.New(`^\+page\.svelte$`)
	svelteLoadExport    = relazy.New(`^export\s+(?:async\s+)?(?:function\s+load\b|const\s+load\b)`)

	nuxtFile    = relazy.New(`^(.*?)(?:\.(get|post|put|patch|delete))?\.(?:ts|js|mjs)$`)
	nuxtDefault = relazy.New(`^export\s+default\b`)

	remixFile   = relazy.New(`\.(?:ts|tsx|js|jsx|mjs)$`)
	remixLoader = relazy.New(`^export\s+(?:async\s+)?function\s+loader\b|^export\s+(?:const|let)\s+loader\s*=`)
	remixAction = relazy.New(`^export\s+(?:async\s+)?function\s+action\b|^export\s+(?:const|let)\s+action\s*=`)
)

func extractFSConv(path string, lines []string) []Route {
	segs := strings.Split(strings.ReplaceAll(path, `\`, "/"), "/")
	base := segs[len(segs)-1]
	dirs := segs[:len(segs)-1]
	var out []Route

	// Next.js page and server actions.
	if app := nextAppRoot(dirs); app >= 0 && nextPageFile.MatchString(base) {
		// A page is a page of the application, shown by the router; the
		// whole-run pass attaches the layouts that wrap it.
		if i := firstLineMatching(lines, nextDefault); i >= 0 {
			out = append(out, Route{Method: UIRouteMethod, Path: nextURL(dirs[app+1:]), Handler: nextDefaultName(lines[i]),
				Framework: FrameworkNext, Line: i + 1, Confidence: model.ConfidenceHigh})
		}
	}
	if app := lastIndexOf(dirs, "app"); app >= 0 {
		if remixFile.MatchString(base) {
			if app+1 < len(dirs) && dirs[app+1] == "routes" {
				out = append(out, extractRemix(dirs[app+2:], base, lines)...)
			}
		}
	}
	if hasUseServer(lines) && remixFile.MatchString(base) {
		// A server action has no URL of its own: the framework posts to an
		// internal endpoint, so the route is named for the function.
		for i, l := range lines {
			t := strings.TrimSpace(l)
			m := exportedAsync.FindStringSubmatch(t)
			if m == nil {
				m = exportedAction.FindStringSubmatch(t)
			}
			if m == nil {
				continue
			}
			out = append(out, Route{Method: "POST", Path: "action:" + m[1], Handler: m[1],
				Framework: FrameworkNext, Line: i + 1, Confidence: model.ConfidenceMedium})
		}
	}

	// SvelteKit.
	if rt := lastIndexOf(dirs, "routes"); rt >= 0 && (rt == 0 || dirs[rt-1] == "src") {
		switch {
		case svelteServerFile.MatchString(base):
			urlPath := svelteURL(dirs[rt+1:])
			for i, l := range lines {
				t := strings.TrimSpace(l)
				m := nextVerbFunc.FindStringSubmatch(t)
				if m == nil {
					m = nextVerbConst.FindStringSubmatch(t)
				}
				if m == nil {
					continue
				}
				out = append(out, Route{Method: m[1], Path: urlPath, Handler: m[1],
					Framework: FrameworkSvelteKit, Line: i + 1, Confidence: model.ConfidenceHigh})
			}
		case sveltePageFile.MatchString(base):
			// +page.js / +page.server.js load the page's data; the page is
			// the same URL, so it is reported under the same route.
			line := max(firstLineMatching(lines, svelteLoadExport), 0)
			out = append(out, Route{Method: UIRouteMethod, Path: svelteURL(dirs[rt+1:]), Handler: "load",
				Framework: FrameworkSvelteKit, Line: line + 1, Confidence: model.ConfidenceHigh})
		case sveltePageComponent.MatchString(base):
			out = append(out, Route{Method: UIRouteMethod, Path: svelteURL(dirs[rt+1:]),
				Handler:   UIImportPrefix + stripScriptExt(strings.Join(segs, "/")),
				Framework: FrameworkSvelteKit, Line: 1, Confidence: model.ConfidenceHigh})
		}
	}

	// Nuxt: server/api/** and server/routes/**.
	if sv := lastIndexOf(dirs, "server"); sv >= 0 && sv+1 < len(dirs) && (dirs[sv+1] == "api" || dirs[sv+1] == "routes") {
		if m := nuxtFile.FindStringSubmatch(base); m != nil && m[1] != "" {
			if i := firstLineMatching(lines, nuxtDefault); i >= 0 {
				parts := append([]string{}, dirs[sv+1:]...)
				if parts[0] == "routes" {
					parts = parts[1:]
				}
				if m[1] != "index" {
					parts = append(parts, m[1])
				}
				out = append(out, Route{Method: strings.ToUpper(m[2]), Path: nuxtURL(parts), Handler: "default",
					Framework: FrameworkNuxt, Line: i + 1, Confidence: model.ConfidenceHigh})
			}
		}
	}
	return out
}

// nextDefaultName is the name of a page's default export, or "default" when
// the export is anonymous.
func nextDefaultName(line string) string {
	if m := nextDefault.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
		if n := m[1] + m[2]; n != "" {
			return n
		}
	}
	return "default"
}

func firstLineMatching(lines []string, re *relazy.Regexp) int {
	for i, l := range lines {
		if re.MatchString(strings.TrimSpace(l)) {
			return i
		}
	}
	return -1
}

// hasUseServer reports a file-level "use server" directive: the first
// statement of the file, ahead of any code.
func hasUseServer(lines []string) bool {
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*") {
			continue
		}
		return useServerLine.MatchString(t)
	}
	return false
}

// svelteURL turns SvelteKit directories into a path: "(group)" adds nothing,
// "[id]" and "[id=matcher]" are parameters, "[...rest]" a catch-all and
// "[[opt]]" an optional parameter.
func svelteURL(dirs []string) string {
	var parts []string
	for _, d := range dirs {
		switch {
		case d == "" || strings.HasPrefix(d, "(") && strings.HasSuffix(d, ")"):
			continue
		case strings.HasPrefix(d, "[[") && strings.HasSuffix(d, "]]"):
			parts = append(parts, "{"+stripMatcher(d[2:len(d)-2])+"?}")
		case strings.HasPrefix(d, "[...") && strings.HasSuffix(d, "]"):
			parts = append(parts, "{"+stripMatcher(d[4:len(d)-1])+"*}")
		case strings.HasPrefix(d, "[") && strings.HasSuffix(d, "]"):
			parts = append(parts, "{"+stripMatcher(d[1:len(d)-1])+"}")
		default:
			parts = append(parts, d)
		}
	}
	return "/" + strings.Join(parts, "/")
}

func stripMatcher(s string) string {
	if i := strings.Index(s, "="); i >= 0 {
		return s[:i]
	}
	return s
}

// nuxtURL: "[id]" is a parameter, "[...path]" a catch-all, "[[id]]" optional.
func nuxtURL(parts []string) string {
	var out []string
	for _, d := range parts {
		switch {
		case strings.HasPrefix(d, "[...") && strings.HasSuffix(d, "]"):
			out = append(out, "{"+d[4:len(d)-1]+"*}")
		case strings.HasPrefix(d, "[[") && strings.HasSuffix(d, "]]"):
			out = append(out, "{"+d[2:len(d)-2]+"?}")
		case strings.HasPrefix(d, "[") && strings.HasSuffix(d, "]"):
			out = append(out, "{"+d[1:len(d)-1]+"}")
		default:
			out = append(out, d)
		}
	}
	return "/" + strings.Join(out, "/")
}

var remixOptional = relazy.New(`^\((\w+)\)$`)

// extractRemix reads app/routes: a flat file "users.$id.tsx" or a folder with
// route.tsx. Dots separate segments, "$id" is a parameter, "$" a splat, a
// leading underscore makes a pathless layout and "_index" the parent's index.
// A loader answers GET and an action the writes (reported as POST).
func extractRemix(dirs []string, base string, lines []string) []Route {
	name := remixFile.ReplaceAllString(base, "")
	var flat []string
	switch {
	case name == "route" && len(dirs) > 0:
		flat = []string{strings.Join(dirs, ".")}
	case len(dirs) == 0:
		flat = []string{name}
	default:
		return nil
	}
	var parts []string
	for _, seg := range strings.Split(flat[0], ".") {
		switch {
		case seg == "" || seg == "_index" || strings.HasPrefix(seg, "_") || seg == "route":
			continue
		case seg == "$":
			parts = append(parts, "{*}")
		case strings.HasPrefix(seg, "$"):
			parts = append(parts, "{"+seg[1:]+"}")
		case remixOptional.MatchString(seg):
			parts = append(parts, "{"+remixOptional.FindStringSubmatch(seg)[1]+"?}")
		default:
			parts = append(parts, strings.Trim(seg, "[]"))
		}
	}
	urlPath := "/" + strings.Join(parts, "/")
	var out []Route
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case remixLoader.MatchString(t):
			out = append(out, Route{Method: "GET", Path: urlPath, Handler: "loader",
				Framework: FrameworkRemix, Line: i + 1, Confidence: model.ConfidenceHigh})
		case remixAction.MatchString(t):
			out = append(out, Route{Method: "POST", Path: urlPath, Handler: "action",
				Framework: FrameworkRemix, Line: i + 1, Confidence: model.ConfidenceHigh})
		}
	}
	return out
}
