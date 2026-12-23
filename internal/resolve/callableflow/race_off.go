//go:build !race

package callableflow

// raceClockScale is 1 in a normal build: the parse ceiling is used as
// written. See race_on.go.
const raceClockScale = 1
