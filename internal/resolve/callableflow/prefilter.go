package callableflow

// mayPassFunctions is a cheap test that a file could use a named function as
// a value: some name that follows a function keyword (def, function, func)
// or a declaration keyword (const, let, var) also appears where a value is
// written, after one of ( , = : [ { or return and before one of ) , ; } ] or
// the end of the line. A file that fails it has no function value to follow,
// so it is not parsed.
func mayPassFunctions(src []byte) bool {
	type tok struct{ start, end int }
	var toks []tok
	for i := 0; i < len(src); {
		if isIdentStart(src[i]) {
			j := i + 1
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			toks = append(toks, tok{i, j})
			i = j
			continue
		}
		i++
	}
	text := func(t tok) string { return string(src[t.start:t.end]) }
	names := map[string]bool{}
	for k, t := range toks {
		switch text(t) {
		case "def", "function":
			if k+1 < len(toks) {
				names[text(toks[k+1])] = true
			}
		case "const", "let", "var":
			// Only a name given a function: = function, = async, = (...) =>.
			if k+1 < len(toks) && initialisedWithFunction(src, toks[k+1].end) {
				names[text(toks[k+1])] = true
			}
		case "func":
			// func Name(  or  func (r T) Name(
			p := skipSpace(src, t.end)
			if p < len(src) && src[p] == '(' {
				depth := 0
				for ; p < len(src); p++ {
					if src[p] == '(' {
						depth++
					} else if src[p] == ')' {
						depth--
						if depth == 0 {
							break
						}
					}
				}
				for m := k + 1; m < len(toks); m++ {
					if toks[m].start > p {
						names[text(toks[m])] = true
						break
					}
				}
			} else if k+1 < len(toks) {
				names[text(toks[k+1])] = true
			}
		}
	}
	if len(names) == 0 {
		return false
	}
	for k, t := range toks {
		if !names[text(t)] {
			continue
		}
		if k > 0 {
			switch text(toks[k-1]) {
			case "def", "function", "func", "const", "let", "var":
				continue
			}
		}
		if k > 0 && text(toks[k-1]) == "return" {
			return true
		}
		switch prevNonSpace(src, t.start) {
		case '(', ',', '=', ':', '[', '{':
		default:
			continue
		}
		p := skipSpace(src, t.end)
		if p == len(src) {
			return true
		}
		switch src[p] {
		case ')', ',', ';', '}', ']':
			return true
		}
		if src[t.end] == '\n' || src[t.end] == '\r' {
			return true
		}
	}
	return false
}

func isIdentStart(b byte) bool {
	return b == '_' || b == '$' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b >= 0x80
}

func isIdentPart(b byte) bool { return isIdentStart(b) || (b >= '0' && b <= '9') }

func skipSpace(src []byte, i int) int {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	return i
}

func prevNonSpace(src []byte, i int) byte {
	for i--; i >= 0; i-- {
		switch src[i] {
		case ' ', '\t', '\n', '\r':
			continue
		}
		return src[i]
	}
	return 0
}

// initialisedWithFunction reports whether the declaration whose name ends at
// i is initialised with something that may be a function: `= function`,
// `= async` or `= (`.
func initialisedWithFunction(src []byte, i int) bool {
	p := skipSpace(src, i)
	if p >= len(src) || src[p] != '=' || (p+1 < len(src) && (src[p+1] == '=' || src[p+1] == '>')) {
		return false
	}
	q := skipSpace(src, p+1)
	rest := src[q:]
	return len(rest) > 0 && (rest[0] == '(' || hasWord(rest, "function") || hasWord(rest, "async"))
}

func hasWord(b []byte, w string) bool {
	return len(b) >= len(w) && string(b[:len(w)]) == w && (len(b) == len(w) || !isIdentPart(b[len(w)]))
}
