// Package observed reads run-time profiles and turns what they saw into calls
// the index can label.
//
// A profile says which function was on the stack under which other function
// while the program ran. That is evidence of a different kind than a parse or
// a compiler's proof: it covers dynamic dispatch and reflection, and it covers
// only the paths one run happened to take. So an observed call is a tier of
// its own, never merged into exact/high/medium/low, and every line that shows
// one says it was seen running.
package observed

import (
	"fmt"
	"sort"
	"strings"
)

// Tier is the label of an edge a profile supplied.
const Tier = "observed"

// Source names a profile format.
type Source string

const (
	SourcePprof      Source = "pprof"
	SourceCProfile   Source = "cprofile"
	SourceCPUProfile Source = "cpuprofile"
)

// Call is one caller to callee pair a profile saw, named as the profiler
// printed it.
type Call struct {
	CallerName string `json:"caller_name"`
	CallerFile string `json:"caller_file,omitempty"`
	CalleeName string `json:"callee_name"`
	CalleeFile string `json:"callee_file,omitempty"`
	// Calls is how many times the profiler counted the call (samples for a
	// sampling profiler). Weight is the cost under it: nanoseconds of the
	// callee's stack time, the figure "how hot" is judged by.
	Calls  int64 `json:"calls"`
	Weight int64 `json:"weight"`
}

// Describe is the one place an observed edge is worded.
func Describe(c Call) string {
	return fmt.Sprintf("%s -> %s [%s: seen running in a profile, %d call(s); not proved by source]",
		c.CallerName, c.CalleeName, Tier, c.Calls)
}

// merge sums calls sharing both ends and returns them in a stable order.
func merge(in []Call) []Call {
	type key struct{ a, af, b, bf string }
	idx := map[key]int{}
	var out []Call
	for _, c := range in {
		if c.CallerName == "" || c.CalleeName == "" {
			continue
		}
		k := key{c.CallerName, c.CallerFile, c.CalleeName, c.CalleeFile}
		if i, ok := idx[k]; ok {
			out[i].Calls += c.Calls
			out[i].Weight += c.Weight
			continue
		}
		idx[k] = len(out)
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		if out[i].CallerName != out[j].CallerName {
			return out[i].CallerName < out[j].CallerName
		}
		return out[i].CalleeName < out[j].CalleeName
	})
	return out
}

// Detect names the format of a profile from its bytes: gzip is a pprof file,
// a JSON object is a V8 profile, and a marshal dump of a dict is cProfile's.
func Detect(b []byte) Source {
	if len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b {
		return SourcePprof
	}
	t := strings.TrimLeft(string(b[:min(len(b), 64)]), " \t\r\n")
	if len(t) > 1 && t[0] == '{' && strings.ContainsRune("\"} \t\r\n", rune(t[1])) {
		return SourceCPUProfile
	}
	if len(b) > 0 && (b[0] == 0xfb || b[0] == '{') {
		return SourceCProfile
	}
	return SourcePprof
}

// Parse reads a profile of the given source.
func Parse(src Source, b []byte) ([]Call, error) {
	switch src {
	case SourcePprof:
		return parsePprof(b)
	case SourceCProfile:
		return parseCProfile(b)
	case SourceCPUProfile:
		return parseCPUProfile(b)
	}
	return nil, fmt.Errorf("unknown profile format %q (want pprof, cprofile or cpuprofile)", src)
}
