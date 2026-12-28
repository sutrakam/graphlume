package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Which object a call is made on.
//
// publish, subscribe, on and emit are methods of a broker's client and of
// every in-process bus, store and emitter beside it. That the file imports a
// broker does not make `bus.on("saved")` a message to it, so the generic
// patterns look at the object the call is written on.

// callChain is every name of the expression a method is called on, nearest
// last: `this.io.to(room).emit(` gives this, io, to. at is the offset of the
// dot before the method in line i; a chain that starts on an earlier line
// (`io\n  .to(room)\n  .emit("x")`) is followed up.
func callChain(lines []string, i, at int) []string {
	text := lines[i][:at]
	for up := 1; up <= 3 && i-up >= 0 && (strings.TrimSpace(text) == "" || strings.HasPrefix(strings.TrimSpace(text), ".")); up++ {
		text = strings.TrimRight(lines[i-up], " \t\r") + strings.TrimSpace(text)
	}
	var names []string
	for j := len(text); j > 0; {
		switch c := text[j-1]; {
		case c == ')' || c == ']':
			depth := 0
			for ; j > 0; j-- {
				switch text[j-1] {
				case ')', ']':
					depth++
				case '(', '[':
					depth--
				}
				if depth == 0 {
					j--
					break
				}
			}
			if depth != 0 {
				return names
			}
		case c == '.' || c == '?' || c == '!' || c == '$' || c == '#' || c == '@':
			j--
		case isWord(c):
			k := j
			for k > 0 && isWord(text[k-1]) {
				k--
			}
			names = append([]string{text[k:j]}, names...)
			j = k
			if j == 0 || text[j-1] != '.' && text[j-1] != '#' && text[j-1] != '$' {
				return names
			}
		default:
			return names
		}
	}
	return names
}

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// inProcessNames are the parts of a name that say the object hands events to
// code in the same process.
var inProcessNames = []string{"bus", "emitter", "store", "observable", "mediator", "dispatcher"}

// inProcess reports a chain whose object is named as an in-process one.
func inProcess(chain []string) bool {
	for _, n := range chain {
		low := strings.ToLower(n)
		for _, p := range inProcessNames {
			if strings.Contains(low, p) {
				return true
			}
		}
	}
	return false
}

var (
	// const io = new Server(http), socket = io("https://..."),
	// sio = socketio.AsyncServer(), socketio = SocketIO(app)
	reSIOAssigned = relazy.New(`\b(\w+)\s*(?::\s*[\w.<>, ]+)?=\s*(?:await\s+)?(?:new\s+(?:Server|Namespace)\b|(?:new\s+)?(?:socketio|socketIO|SocketIO|socket_io|io)(?:\.\w+)?\s*\(|require\s*\(\s*['"]socket\.io[^'"]*['"]\s*\))`)
	// client: Socket, server: Server
	reSIOTyped = relazy.New(`\b(\w+)\s*[!?]?\s*:\s*(?:\w+\.)?(?:Socket|Server|Namespace)\b`)
	// io.on("connection", (socket) => ...)
	reSIOConnection = relazy.New(`\.on\s*\(\s*['"]connect(?:ion)?['"]\s*,\s*(?:async\s*)?(?:function\s*\w*\s*)?\(?\s*(\w+)`)
	// import connect from "socket.io-client"
	reSIOImport = relazy.New(`\bimport\s+(?:\*\s+as\s+)?(\w+)\s+from\s*['"]socket\.io[^'"]*['"]`)
)

// socketVars is every variable of the file that holds a socket.io server,
// namespace or socket.
func socketVars(src string) map[string]bool {
	out := map[string]bool{"io": true, "sio": true, "nsp": true}
	for _, re := range []*relazy.Regexp{reSIOAssigned, reSIOTyped, reSIOConnection} {
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			out[m[1]] = true
		}
	}
	for _, m := range reSIOImport.FindAllStringSubmatch(src, -1) {
		out[m[1]] = true
		// const s = connect(url)
		for _, l := range strings.Split(src, "\n") {
			if name, value, ok := strings.Cut(l, "="); ok && strings.HasPrefix(strings.TrimSpace(value), m[1]+"(") {
				if f := strings.Fields(name); len(f) > 0 {
					out[f[len(f)-1]] = true
				}
			}
		}
	}
	return out
}

// onSocket reports whether the chain is a socket.io object's.
func onSocket(chain []string, vars map[string]bool) bool {
	for _, n := range chain {
		if vars[n] || strings.Contains(strings.ToLower(n), "socket") {
			return true
		}
	}
	return false
}

// mentionsRedis reports a lower-cased source that names redis, and not only
// a word that starts the same way.
func mentionsRedis(low string) bool {
	for at := 0; ; {
		i := strings.Index(low[at:], "redis")
		if i < 0 {
			return false
		}
		rest := low[at+i+len("redis"):]
		if !strings.HasPrefix(rest, "tribut") && !strings.HasPrefix(rest, "cover") &&
			!strings.HasPrefix(rest, "play") && !strings.HasPrefix(rest, "trict") {
			return true
		}
		at += i + len("redis")
	}
}

// commentLine reports a line that is nothing but a comment: a call in one is
// an example, not a call.
func commentLine(ext, trimmed string) bool {
	switch ext {
	case ".py", ".rb":
		return strings.HasPrefix(trimmed, "#")
	case ".php":
		if strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "#[") {
			return true
		}
	}
	return strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") ||
		trimmed == "*" || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "*/")
}

// callText is the line with the lines after it while its last call is still
// open, so an argument on the next line is read as one on this one.
func callText(lines []string, i int) string {
	text := strings.TrimSpace(lines[i])
	for j := i + 1; j < len(lines) && j <= i+4 && strings.Count(text, "(") > strings.Count(text, ")"); j++ {
		text += " " + strings.TrimSpace(lines[j])
	}
	return text
}

// onChannel reports a chain whose object is named as an AMQP channel.
func onChannel(chain []string) bool {
	if len(chain) == 0 {
		return false
	}
	last := strings.ToLower(chain[len(chain)-1])
	return last == "ch" || strings.HasSuffix(last, "channel")
}
