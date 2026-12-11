//go:build race

package callableflow

// raceClockScale stretches the wall-clock parse ceiling in a build with the
// race detector, which runs the parser about four times slower than a normal
// build. The ceiling is a last resort sized on normal builds; without the
// stretch a file only slow under the detector ran into it, and whether it was
// analysed depended on how busy the machine was.
const raceClockScale = 4
