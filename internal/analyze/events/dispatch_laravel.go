package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

func init() { registerDispatch(laravelBindings, ".php") }

// ---- PHP: Laravel jobs and events ----

var (
	rePhpNamespace = relazy.New(`(?m)^\s*namespace\s+([\w\\]+)\s*;`)
	rePhpUse       = relazy.New(`(?m)^use\s+\\?([\w\\]+?)(?:\s+as\s+(\w+))?\s*;`)
	rePhpHandle    = relazy.New(`\bfunction\s+handle\s*\(([^)]*)\)?`)
	rePhpJobTrait  = relazy.New(`\buse\s+[\w\\, ]*\b(?:Dispatchable|Queueable|InteractsWithQueue)\b`)
	rePhpParam     = relazy.New(`^\s*\??\\?([A-Z][\w\\]*)\s+\$\w+\s*$`)

	rePhpEventNew    = relazy.New(`(?:\bevent\s*\(|\bEvent::dispatch\s*\(|->dispatcher->dispatch\s*\()\s*new\s+\\?([A-Z][\w\\]*)`)
	rePhpDispatchNew = relazy.New(`\bdispatch(?:_now|_sync|Sync|Now|AfterResponse)?\s*\(\s*new\s+\\?([A-Z][\w\\]*)`)
	rePhpStatic      = relazy.New(`\\?\b([A-Z][\w\\]*)::dispatch(?:Sync|Now|If|Unless|AfterResponse)?\s*\(`)
)

// phpFacades are classes whose static dispatch() sends something else.
var phpFacades = map[string]bool{"Bus": true, "Event": true, "Queue": true, "Artisan": true, "Mail": true, "Notification": true}

func laravelBindings(src string, lines []string) []EventBinding {
	if !strings.Contains(src, "dispatch") && !strings.Contains(src, "event(") &&
		!strings.Contains(src, "function handle") {
		return nil
	}
	ns := ""
	if m := rePhpNamespace.FindStringSubmatch(src); m != nil {
		ns = m[1]
	}
	uses := map[string]string{}
	for _, m := range rePhpUse.FindAllStringSubmatch(src, -1) {
		alias := m[2]
		if alias == "" {
			alias = m[1][strings.LastIndexByte(m[1], '\\')+1:]
		}
		uses[alias] = m[1]
	}
	fq := func(name string) string {
		name = strings.TrimPrefix(name, `\`)
		head, rest, _ := strings.Cut(name, `\`)
		if full, ok := uses[head]; ok {
			if rest == "" {
				return full
			}
			return full + `\` + rest
		}
		if strings.Contains(name, `\`) || ns == "" {
			return name
		}
		return ns + `\` + name
	}

	var out []EventBinding
	for _, d := range scanTypes(lines) {
		if d.bodyEnd <= d.bodyStart {
			continue
		}
		at := firstLine(lines, d.bodyStart, d.bodyEnd, rePhpHandle)
		if at < 0 {
			continue
		}
		body := strings.Join(lines[d.bodyStart:d.bodyEnd+1], "\n")
		params := ""
		if m := rePhpHandle.FindStringSubmatch(lines[at]); m != nil {
			params = m[1]
		}
		switch {
		case rePhpJobTrait.MatchString(body):
			// A job: the class itself is what is dispatched.
			out = append(out, dispatchConsume(BrokerLaravelJob, fq(d.name), at+1))
		case rePhpParam.MatchString(params):
			// A listener: handle() takes the one event it listens to.
			typ := rePhpParam.FindStringSubmatch(params)[1]
			if typ != "Request" && typ != "Closure" {
				out = append(out, dispatchConsume(BrokerLaravelEvent, fq(typ), at+1))
			}
		case strings.Contains(d.header, "ShouldQueue"):
			out = append(out, dispatchConsume(BrokerLaravelJob, fq(d.name), at+1))
		}
	}
	for i, l := range lines {
		if !strings.Contains(l, "dispatch") && !strings.Contains(l, "event(") {
			continue
		}
		l = joinNext(lines, i)
		if m := rePhpEventNew.FindStringSubmatch(l); m != nil {
			out = append(out, dispatchPublish(BrokerLaravelEvent, fq(m[1]), i+1))
			continue
		}
		if m := rePhpDispatchNew.FindStringSubmatch(l); m != nil {
			out = append(out, dispatchPublish(BrokerLaravelJob, fq(m[1]), i+1))
			continue
		}
		if m := rePhpStatic.FindStringSubmatch(l); m != nil && !phpFacades[m[1]] {
			out = append(out, dispatchPublish(BrokerLaravelJob, fq(m[1]), i+1))
		}
	}
	return out
}
