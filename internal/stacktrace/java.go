package stacktrace

import (
	"regexp"
	"strings"
)

// Java and Kotlin print one frame per line, and name the file but not its
// directory:
//
//	Exception in thread "main" java.lang.IllegalStateException: boom
//		at com.shop.orders.OrderService.place(OrderService.java:42)
//		at java.base/java.lang.Thread.run(Thread.java:833)
//	Caused by: java.sql.SQLException: timeout
//		at com.shop.db.Pool.get(Pool.kt:17)
//		... 12 more
var (
	javaAtRe         = regexp.MustCompile(`^\s*at\s+([^\s()]+)\(([^()]*)\)(?:\s*~?\[[^\]]*\])?\s*$`)
	javaCausedRe     = regexp.MustCompile(`^\s*Caused by:\s*\S`)
	javaSuppressedRe = regexp.MustCompile(`^\s*Suppressed:\s*\S`)
	javaMoreRe       = regexp.MustCompile(`^\s*\.\.\.\s*(\d+)\s+(?:more|common frames omitted)\s*$`)
	javaLocRe        = regexp.MustCompile(`^([^:/\\\s][^:/\\]*?)(?::(\d+))?$`)
)

func (p *parser) javaLine(i int) bool {
	l := p.lines[i]
	switch {
	case javaCausedRe.MatchString(l):
		p.open(Java, l).CausedBy = true
		return true
	case javaSuppressedRe.MatchString(l):
		p.open(Java, l).Suppressed = true
		return true
	}
	if m := javaMoreRe.FindStringSubmatch(l); m != nil {
		if p.cur >= 0 {
			p.tr.Sections[p.cur].Omitted += atoi(m[1])
		}
		return true
	}
	m := javaAtRe.FindStringSubmatch(l)
	if m == nil {
		return false
	}
	qualified := m[1]
	// A module or class-loader prefix: java.base/java.lang.Thread.run,
	// app//com.shop.Main.main.
	if k := strings.LastIndex(qualified, "/"); k >= 0 {
		qualified = qualified[k+1:]
	}
	dot := strings.LastIndex(qualified, ".")
	if dot <= 0 || dot == len(qualified)-1 {
		return false
	}
	f := Frame{Language: Java, Function: qualified, Class: qualified[:dot], InputLine: i + 1}
	switch loc := strings.TrimSpace(m[2]); loc {
	case "Native Method", "Unknown Source", "":
	default:
		lm := javaLocRe.FindStringSubmatch(loc)
		if lm == nil {
			return false
		}
		f.File, f.Line = lm[1], atoi(lm[2])
		if f.File == "Unknown Source" {
			f.File = ""
		}
	}
	p.add(f)
	return true
}
