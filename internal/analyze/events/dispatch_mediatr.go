package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

func init() { registerDispatch(mediatrBindings, ".cs") }

// ---- C#: MediatR and Mediator ----

var (
	reCsNamespace   = relazy.New(`(?m)^\s*namespace\s+([\w.]+)`)
	reCsHandlerBase = relazy.New(`\bI(Request|Notification|Command|Query|StreamRequest)Handler\s*<\s*([\w.]+)`)
	reCsHandle      = relazy.New(`\bHandle\s*\(`)
	reCsMediatorVar = relazy.New(`\b(?:IMediator|ISender|IPublisher)\s+(\w+)`)
	reCsSend        = relazy.New(`\b(\w+)\s*\.\s*(Send|Publish)\s*\(\s*(?:new\s+([A-Z][\w.]*)|(\w+)\s*[,)])`)
)

func mediatrBindings(src string, lines []string) []EventBinding {
	handlers := strings.Contains(src, "Handler<")
	sends := strings.Contains(src, "IMediator") || strings.Contains(src, "ISender") ||
		strings.Contains(src, "IPublisher") || strings.Contains(src, "ediator.")
	if !handlers && !sends {
		return nil
	}
	ns := ""
	if m := reCsNamespace.FindStringSubmatch(src); m != nil {
		ns = m[1]
	}
	decls := scanTypes(lines)
	// A type the file declares is spelled with its namespace and enclosing
	// types; one it does not is left as written for the pairing pass.
	qualify := func(written string) string {
		head := written
		if k := strings.IndexByte(written, '.'); k >= 0 {
			head = written[:k]
		}
		d := declNamed(decls, head)
		if d == nil {
			return written
		}
		parts := append([]string{}, d.chain...)
		if ns != "" {
			parts = append([]string{ns}, parts...)
		}
		return strings.Join(append(parts, written), ".")
	}

	var out []EventBinding
	if handlers {
		for _, d := range decls {
			m := reCsHandlerBase.FindStringSubmatch(d.header)
			if m == nil {
				continue
			}
			at := firstLine(lines, d.bodyStart, d.bodyEnd, reCsHandle)
			if at < 0 {
				continue
			}
			broker := BrokerMediatR
			if m[1] == "Notification" {
				broker = BrokerMediatRNotification
			}
			out = append(out, dispatchConsume(broker, qualify(m[2]), at+1))
		}
	}
	if !sends {
		return out
	}
	receivers := map[string]bool{}
	for _, m := range reCsMediatorVar.FindAllStringSubmatch(src, -1) {
		receivers[m[1]] = true
	}
	for i := range lines {
		if !strings.Contains(lines[i], ".Send") && !strings.Contains(lines[i], ".Publish") {
			continue
		}
		m := reCsSend.FindStringSubmatch(joinNext(lines, i))
		if m == nil {
			continue
		}
		// Send and Publish are names a socket and a message client have too:
		// only a receiver the file types as a mediator, or names one, counts.
		if !receivers[m[1]] && !strings.Contains(strings.ToLower(m[1]), "mediator") {
			continue
		}
		typ := m[3]
		if typ == "" {
			typ = csVarType(lines, i, m[4])
		}
		if typ == "" {
			continue
		}
		broker := BrokerMediatR
		if m[2] == "Publish" {
			broker = BrokerMediatRNotification
		}
		out = append(out, dispatchPublish(broker, qualify(typ), i+1))
	}
	return out
}

// csVarType is the declared type of a parameter or local named in a dispatch,
// read from the lines just above it: `Create.Command command` in the method's
// parameter list, or `var command = new Create.Command(...)`.
func csVarType(lines []string, at int, name string) string {
	return varTypeAbove(lines, at, name,
		relazy.New(`\b([A-Z][\w.]*)(?:<[^>]*>)?\s+`+name+`\s*[,)=;]`),
		relazy.New(`\b`+name+`\s*=\s*new\s+([A-Z][\w.]*)`))
}

// varTypeAbove tries each pattern on the dispatch line and the 25 lines above
// it, nearest first.
func varTypeAbove(lines []string, at int, name string, res ...*relazy.Regexp) string {
	if name == "" {
		return ""
	}
	for i := at; i >= 0 && i >= at-25; i-- {
		if !strings.Contains(lines[i], name) {
			continue
		}
		for _, re := range res {
			if m := re.FindStringSubmatch(lines[i]); m != nil && !notATypeWord[m[1]] {
				return stripGenerics(m[1])
			}
		}
	}
	return ""
}

var notATypeWord = map[string]bool{"Task": true, "ValueTask": true, "String": true, "Object": true}
