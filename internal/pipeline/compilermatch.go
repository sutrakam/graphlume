package pipeline

import "fmt"

// poorMatchShare is the share of a compiler index's definitions that must
// join an indexed symbol for the step to count as having proved what it ran
// for. `graphlume scip` warns at the same point. Below it the run says little
// about this repository: on expressjs/express, planned as TypeScript,
// scip-typescript matched 64 of 6,781 definitions and the step read as done.
const poorMatchShare = 0.10

// MatchShare is the share of the compiler's definitions the import joined to
// an indexed symbol, and false when the import read none.
func (s CompilerIndexStep) MatchShare() (float64, bool) {
	total := s.Import.SymbolsMatched + s.Import.SymbolsUnmatched
	if s.Err != nil || total == 0 {
		return 0, false
	}
	return float64(s.Import.SymbolsMatched) / float64(total), true
}

// Degraded is why a step that imported an index proved little: under a tenth
// of the compiler's definitions matched the index, so most of what it knows is
// about code the graph does not hold (another commit, another root, generated
// or dependency code). "" when the step is not degraded.
func (s CompilerIndexStep) Degraded() string {
	share, ok := s.MatchShare()
	if !ok || share >= poorMatchShare {
		return ""
	}
	return fmt.Sprintf("%d of %d compiler definitions (%.1f%%) matched the index; most of what this run read is not in the graph",
		s.Import.SymbolsMatched, s.Import.SymbolsMatched+s.Import.SymbolsUnmatched, share*100)
}
