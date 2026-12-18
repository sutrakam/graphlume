package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

func init() { registerDispatch(nestCQRSBindings, ".ts", ".tsx", ".js", ".mjs") }

// ---- TypeScript: NestJS CQRS ----

var (
	reNestHandler = relazy.New(`@(CommandHandler|QueryHandler|EventsHandler)\s*\(\s*([^)]*)\)`)
	reNestMethod  = relazy.New(`^\s*(?:public\s+|async\s+)*(?:execute|handle)\s*\(`)
	reNestExecute = relazy.New(`\b\w*(?:[cC]ommand|[qQ]uery)Bus\s*\.\s*execute\s*(?:<[^>]*>\s*)?\(\s*new\s+([A-Z]\w*)`)
	reNestPublish = relazy.New(`\b\w*[eE]ventBus\s*\.\s*publish(?:All)?\s*(?:<[^>]*>\s*)?\(\s*\[?\s*new\s+([A-Z]\w*)`)
)

func nestCQRSBindings(src string, lines []string) []EventBinding {
	handlers := strings.Contains(src, "Handler(")
	buses := strings.Contains(src, "Bus")
	if !handlers && !buses {
		return nil
	}
	var out []EventBinding
	for i, l := range lines {
		if handlers {
			if m := reNestHandler.FindStringSubmatch(l); m != nil {
				at := firstLine(lines, i+1, i+60, reNestMethod)
				if at < 0 {
					continue
				}
				broker := BrokerNestCQRS
				if m[1] == "EventsHandler" {
					broker = BrokerNestCQRSEvent
				}
				for _, name := range strings.Split(m[2], ",") {
					if name = strings.TrimSpace(name); name != "" && name[0] >= 'A' && name[0] <= 'Z' {
						out = append(out, dispatchConsume(broker, name, at+1))
					}
				}
				continue
			}
		}
		if buses && strings.Contains(l, "Bus") {
			j := joinNext(lines, i)
			if m := reNestExecute.FindStringSubmatch(j); m != nil {
				out = append(out, dispatchPublish(BrokerNestCQRS, m[1], i+1))
			} else if m := reNestPublish.FindStringSubmatch(j); m != nil {
				out = append(out, dispatchPublish(BrokerNestCQRSEvent, m[1], i+1))
			}
		}
	}
	return out
}
