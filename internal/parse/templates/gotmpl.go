package templates

import "bytes"

// GoTemplate reads the fields and methods a Go text/template action reads off
// the dot: `{{ .Title }}`, `{{ range .Items }}`, `{{ $.Site }}`. Only the
// first segment of a chain is a name of the data the template is executed with
// (`.User.Name` reads User); comments and string literals are not code. The
// data type is chosen where the template is executed, so a use has no owner.
func GoTemplate(_ string, src []byte) []Use {
	var out []Use
	for i := 0; i+1 < len(src); i++ {
		if src[i] != '{' || src[i+1] != '{' {
			continue
		}
		end := bytes.Index(src[i+2:], []byte("}}"))
		if end < 0 {
			break
		}
		action := src[i+2 : i+2+end]
		base := i + 2
		i = i + 2 + end + 1
		if t := bytes.TrimLeft(action, "- \t\r\n"); bytes.HasPrefix(t, []byte("/*")) {
			continue
		}
		for j := 0; j < len(action); j++ {
			c := action[j]
			switch {
			case c == '"' || c == '\'':
				j++
				for j < len(action) && action[j] != c {
					if action[j] == '\\' {
						j++
					}
					j++
				}
			case c == '`':
				j++
				for j < len(action) && action[j] != '`' {
					j++
				}
			case c == '.' && j+1 < len(action) && isIdentStart(action[j+1]):
				if j > 0 && isIdentByte(action[j-1]) {
					continue // a chain's later segment, or a number
				}
				k := j + 1
				for k < len(action) && isIdentByte(action[k]) {
					k++
				}
				line, col := lineCol(src, base+j+1)
				out = append(out, Use{Name: string(action[j+1 : k]), Kind: KindMember, Line: line, Col: col})
				// Skip the rest of the chain.
				for k+1 < len(action) && action[k] == '.' && isIdentStart(action[k+1]) {
					k++
					for k < len(action) && isIdentByte(action[k]) {
						k++
					}
				}
				j = k - 1
			}
		}
	}
	return out
}
