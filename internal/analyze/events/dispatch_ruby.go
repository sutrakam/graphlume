package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

func init() { registerDispatch(rubyJobBindings, ".rb") }

// ---- Ruby: ActiveJob and Sidekiq ----

var (
	reRbScope   = relazy.New(`^(\s*)(module|class)\s+([A-Z][\w:]*)(?:\s*<\s*([\w:]+))?`)
	reRbPerform = relazy.New(`^(\s*)def\s+perform\b`)
	reRbSidekiq = relazy.New(`^\s*include\s+Sidekiq::(?:Worker|Job)\b`)
	reRbEnqueue = relazy.New(`(?:^|[^\w:.])([A-Z][\w:]*)\s*(?:\.set\s*\([^)]*\)\s*)?\.(perform_later|perform_now|perform_async|perform_in|perform_at|perform_bulk)\b`)
)

func rubyJobBindings(src string, lines []string) []EventBinding {
	if !strings.Contains(src, "perform") {
		return nil
	}
	type scope struct {
		indent      int
		name        string
		class       bool
		activeJob   bool
		sidekiq     bool
		performLine int
	}
	var (
		out   []EventBinding
		stack []*scope
	)
	flush := func(s *scope) {
		if !s.class || s.performLine == 0 || (!s.activeJob && !s.sidekiq) {
			return
		}
		broker := BrokerActiveJob
		if s.sidekiq {
			broker = BrokerSidekiq
		}
		out = append(out, dispatchConsume(broker, s.name, s.performLine))
	}
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		indent := len(l) - len(strings.TrimLeft(l, " \t"))
		// A line at or left of a scope's own indentation ends it, apart from
		// the scope's `end`.
		for n := len(stack); n > 0 && indent <= stack[n-1].indent; n = len(stack) {
			flush(stack[n-1])
			stack = stack[:n-1]
		}
		if m := reRbScope.FindStringSubmatch(l); m != nil {
			name := m[3]
			if n := len(stack); n > 0 {
				name = stack[n-1].name + "::" + name
			}
			parent := m[4]
			stack = append(stack, &scope{indent: indent, name: name, class: m[2] == "class",
				activeJob: parent == "ApplicationJob" || parent == "ActiveJob::Base" || strings.HasSuffix(parent, "Job")})
			continue
		}
		if n := len(stack); n > 0 {
			top := stack[n-1]
			if reRbSidekiq.MatchString(l) {
				top.sidekiq = true
			}
			if reRbPerform.MatchString(l) && top.performLine == 0 {
				top.performLine = i + 1
			}
		}
		if strings.Contains(l, ".perform_") {
			if m := reRbEnqueue.FindStringSubmatch(l); m != nil {
				broker := BrokerSidekiq
				if m[2] == "perform_later" || m[2] == "perform_now" {
					broker = BrokerActiveJob
				}
				out = append(out, dispatchPublish(broker, strings.TrimPrefix(m[1], "::"), i+1))
			}
		}
	}
	for n := len(stack); n > 0; n-- {
		flush(stack[n-1])
	}
	return out
}
