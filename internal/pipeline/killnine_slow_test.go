//go:build slow && unix

package pipeline

// 20 kills of each of the five commands: the audit's 100.
func init() { killIterations = 20 }
