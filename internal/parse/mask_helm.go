package parse

import "bytes"

// maskHelmTemplates blanks Helm and Go-template actions in a YAML file.
//
// A chart template starts with `{{ include ... }}`. The YAML grammar cannot
// read that, and on this repository's chart the parse stopped at byte 0, so
// the file was indexed with no definitions and no usable reason. Blanking the
// actions, keeping length and line feeds, lets the YAML underneath parse.
// Offsets stay those of the file as written.
func maskHelmTemplates(src []byte) []byte {
	if !bytes.Contains(src, []byte("{{")) {
		return src
	}
	out := bytes.Clone(src)
	i := 0
	for i < len(out) {
		start := bytes.Index(out[i:], []byte("{{"))
		if start < 0 {
			break
		}
		start += i
		end := bytes.Index(out[start+2:], []byte("}}"))
		if end < 0 {
			break
		}
		end = start + 2 + end + 2
		for j := start; j < end; j++ {
			if out[j] != '\n' && out[j] != '\r' {
				out[j] = ' '
			}
		}
		i = end
	}
	return out
}

func init() {
	sourceNormalizers["yaml"] = maskHelmTemplates
}
