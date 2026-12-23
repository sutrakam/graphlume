//go:build race

package cli

// raceEnabled: a race run is several times slower, so defaultRunBudget does
// not hold it (see checkRunBudget).
const raceEnabled = true
