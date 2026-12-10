package slice

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
)

// minOmitRun is the shortest run of unremarkable lines worth replacing by a
// marker: a shorter run costs about as much as the marker that would stand in
// for it.
const minOmitRun = 4

// Condense shortens a body that exceeds its grant without clipping its tail.
//
// text holds the body starting at file line firstLine. When it fits in limit
// characters it is returned byte for byte. Otherwise the signature (first
// line), the closing line (last) and every control-flow line are kept, and each
// run of minOmitRun or more other lines becomes one marker naming the exact
// file lines it stands for. The result is a pure function of its inputs.
//
// When nothing could be omitted the input is returned unchanged, and the caller
// still decides how to clip it.
func Condense(text string, firstLine int, language string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	lines := strings.Split(text, "\n")
	n := len(lines)
	keep := make([]bool, n)
	for i, ln := range lines {
		keep[i] = i == 0 || i == n-1 || parse.IsControlFlowLine(language, ln)
	}

	out := make([]string, 0, n)
	omitted := false
	for i := 0; i < n; {
		if keep[i] {
			out = append(out, lines[i])
			i++
			continue
		}
		j := i
		for j < n && !keep[j] {
			j++
		}
		if j-i >= minOmitRun {
			out = append(out, fmt.Sprintf("… lines %d-%d omitted", firstLine+i, firstLine+j-1))
			omitted = true
		} else {
			out = append(out, lines[i:j]...)
		}
		i = j
	}
	if !omitted {
		return text
	}
	return strings.Join(out, "\n")
}
