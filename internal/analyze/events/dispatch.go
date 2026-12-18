package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// In-process dispatch: a mediator, a command bus, a job queue or an event
// publisher hands an object to the framework, and the framework calls the one
// class (or every listener) registered for that object's type. No call is
// written between the two, so a call graph read from calls alone ends at
// `mediator.Send(...)` and the handler has no callers.
//
// Each side is recorded as an event binding on an in-process broker whose
// topic is the dispatched type: the dispatcher publishes it, the handler
// method consumes it. Both ends are read one file at a time, so the type is
// spelled as far as its own file can qualify it; the whole-run pass
// (registry.BindDispatch) pairs the two spellings and writes the
// dispatcher -> handler CALLS edge at medium confidence, never higher: the
// pairing is a naming rule of the framework, read without a type checker.

// In-process brokers. The suffix "-event" or "-notification" marks one whose
// dispatch reaches every registered listener rather than exactly one handler.
const (
	BrokerMediatR             Broker = "mediatr"
	BrokerMediatRNotification Broker = "mediatr-notification"
	BrokerLaravelJob          Broker = "laravel-job"
	BrokerLaravelEvent        Broker = "laravel-event"
	BrokerActiveJob           Broker = "activejob"
	BrokerSidekiq             Broker = "sidekiq"
	BrokerSpringEvent         Broker = "spring-event"
	BrokerNestCQRS            Broker = "nest-cqrs"
	BrokerNestCQRSEvent       Broker = "nest-cqrs-event"
)

// DispatchBroker describes one in-process broker to the pairing pass.
type DispatchBroker struct {
	Broker Broker
	// Label names the mechanism in an edge's stated reason.
	Label string
	// FanOut is true when one dispatch reaches every consumer of the type
	// (events, notifications) and false when it reaches exactly one handler
	// (requests, commands, jobs).
	FanOut bool
	// Fallback is a second broker whose consumers are tried when none of this
	// broker's consumes the type: the dispatching call does not always say
	// which of two mechanisms the class belongs to (`X::dispatch()` is a
	// Laravel job or a Laravel event).
	Fallback Broker
}

// DispatchBrokers lists the brokers whose publish/consume pairs are calls
// inside one process. Celery is among them: `task.delay()` runs the task
// function.
func DispatchBrokers() []DispatchBroker {
	return []DispatchBroker{
		{Broker: BrokerMediatR, Label: "MediatR request"},
		{Broker: BrokerMediatRNotification, Label: "MediatR notification", FanOut: true},
		{Broker: BrokerLaravelJob, Label: "Laravel job", Fallback: BrokerLaravelEvent},
		{Broker: BrokerLaravelEvent, Label: "Laravel event", FanOut: true},
		{Broker: BrokerActiveJob, Label: "ActiveJob", Fallback: BrokerSidekiq},
		{Broker: BrokerSidekiq, Label: "Sidekiq job", Fallback: BrokerActiveJob},
		{Broker: BrokerSpringEvent, Label: "Spring application event", FanOut: true},
		{Broker: BrokerNestCQRS, Label: "NestJS CQRS command/query"},
		{Broker: BrokerNestCQRSEvent, Label: "NestJS CQRS event", FanOut: true},
		{Broker: BrokerCelery, Label: "Celery task"},
	}
}

func dispatchPublish(b Broker, topic string, line int) EventBinding {
	return EventBinding{Broker: b, Direction: DirectionPublish, Topic: topic, Line: line,
		Confidence: model.ConfidenceMedium, EdgeKind: model.EdgePublishes}
}

func dispatchConsume(b Broker, topic string, line int) EventBinding {
	return EventBinding{Broker: b, Direction: DirectionConsume, Topic: topic, Line: line,
		Confidence: model.ConfidenceMedium, EdgeKind: model.EdgeConsumes}
}

// dispatchReaders are the per-language readers, by file extension.
var dispatchReaders = map[string][]func(src string, lines []string) []EventBinding{}

func registerDispatch(reader func(src string, lines []string) []EventBinding, exts ...string) {
	for _, e := range exts {
		dispatchReaders[e] = append(dispatchReaders[e], reader)
	}
}

// dispatchBindings reads the in-process dispatch sites of one file. Function
// is left empty on every binding: the caller attributes it to the innermost
// definition containing the line, which is the handler method for a consume
// and the dispatching function for a publish.
func dispatchBindings(ext, src string, lines []string) []EventBinding {
	var out []EventBinding
	for _, read := range dispatchReaders[ext] {
		out = append(out, read(src, lines)...)
	}
	return out
}

// ---- shared reading of brace languages ----

// typeDecl is one class-like declaration.
type typeDecl struct {
	name string
	// chain is the enclosing types, outermost first.
	chain []string
	// header is the declaration's text up to its body or terminator: the
	// base list of a C# class may sit on the line after its name.
	header string
	// line, bodyStart and bodyEnd are 0-based line indexes.
	line, bodyStart, bodyEnd int
	openDepth                int
}

var reTypeDecl = relazy.New(`\b(?:class|record|struct|interface|trait|enum|object)\s+([A-Z_]\w*)`)

// scanTypes finds the class-like declarations of a brace language and where
// each body starts and ends. Strings and comments are not lexed: a brace in a
// string shifts a body's end by a line or two, which costs a handler's line,
// never invents one.
func scanTypes(lines []string) []*typeDecl {
	var (
		out     []*typeDecl
		stack   []*typeDecl
		pending *typeDecl
		depth   int
	)
	for i, raw := range lines {
		line := raw
		if k := strings.Index(line, "//"); k >= 0 {
			line = line[:k]
		}
		t := strings.TrimSpace(line)
		if pending == nil && !strings.HasPrefix(t, "*") && !strings.HasPrefix(t, "#") {
			if m := reTypeDecl.FindStringSubmatch(line); m != nil && !strings.Contains(line, "::class") {
				d := &typeDecl{name: m[1], line: i, bodyStart: i, bodyEnd: i}
				for _, s := range stack {
					d.chain = append(d.chain, s.name)
				}
				pending = d
				out = append(out, d)
				// Only what follows the keyword decides where the body opens.
				at := strings.Index(line, m[0])
				for _, c := range line[:at] {
					switch c {
					case '{':
						depth++
					case '}':
						depth = closeType(&stack, depth, i)
					}
				}
				line = line[at:]
			}
		}
		for j := 0; j < len(line); j++ {
			switch line[j] {
			case '{':
				depth++
				if pending != nil {
					pending.header += " " + line[:j]
					pending.openDepth, pending.bodyStart, pending.bodyEnd = depth, i, len(lines)-1
					stack = append(stack, pending)
					pending = nil
					line, j = line[j+1:], -1
				}
			case '}':
				depth = closeType(&stack, depth, i)
			case ';':
				if pending != nil {
					pending.header += " " + line[:j]
					pending.bodyEnd = i
					pending = nil
					line, j = line[j+1:], -1
				}
			}
		}
		if pending != nil {
			pending.header += " " + line
			if i-pending.line > 8 {
				// Kotlin and Scala-like declarations with no body and no
				// terminator: the header ends where it was declared.
				pending.bodyEnd = pending.line
				pending = nil
			}
		}
	}
	return out
}

func closeType(stack *[]*typeDecl, depth, line int) int {
	if n := len(*stack); n > 0 && (*stack)[n-1].openDepth == depth {
		(*stack)[n-1].bodyEnd = line
		*stack = (*stack)[:n-1]
	}
	if depth > 0 {
		depth--
	}
	return depth
}

// declNamed is the declaration of a type name in the file, or nil.
func declNamed(decls []*typeDecl, name string) *typeDecl {
	for _, d := range decls {
		if d.name == name {
			return d
		}
	}
	return nil
}

// innermost is the declaration whose body holds the line, or nil.
func innermost(decls []*typeDecl, line int) *typeDecl {
	var best *typeDecl
	for _, d := range decls {
		if d.bodyStart <= line && line <= d.bodyEnd && d.bodyEnd > d.bodyStart {
			if best == nil || d.bodyStart >= best.bodyStart {
				best = d
			}
		}
	}
	return best
}

// firstLine is the first line in [from, to] matching re, or -1.
func firstLine(lines []string, from, to int, re *relazy.Regexp) int {
	for i := from; i <= to && i < len(lines); i++ {
		if re.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

// joinNext is line i, with the next line appended when i ends inside an
// argument list: `mediator.Send(` followed by `new X(...)`.
func joinNext(lines []string, i int) string {
	l := lines[i]
	if t := strings.TrimSpace(l); strings.HasSuffix(t, "(") && i+1 < len(lines) {
		return l + " " + strings.TrimSpace(lines[i+1])
	}
	return l
}

// stripGenerics drops a type's type arguments: `Foo<Bar>` is `Foo`.
func stripGenerics(t string) string {
	if k := strings.IndexByte(t, '<'); k >= 0 {
		t = t[:k]
	}
	return strings.TrimSpace(t)
}
