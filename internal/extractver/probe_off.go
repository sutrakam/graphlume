//go:build !graphlume_extractver_probe

package extractver

// ProbeTag is the build tag that stands for an extractor change in tests: a
// build with it reports another BuildIdentity, as a build with edited
// extractor sources would. No release build sets it.
const ProbeTag = "graphlume_extractver_probe"

// probeSalt is empty in every real build.
const probeSalt = ""
