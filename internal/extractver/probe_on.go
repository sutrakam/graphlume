//go:build graphlume_extractver_probe

package extractver

// ProbeTag is the build tag that stands for an extractor change in tests.
const ProbeTag = "graphlume_extractver_probe"

// probeSalt changes BuildIdentity as an edit to the extractors would.
const probeSalt = "\nprobe: simulated extractor change"
