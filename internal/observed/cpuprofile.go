package observed

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// A V8 profile (node --cpu-prof, a .cpuprofile file) is a tree of call frames
// with the samples that landed in each.
type cpuNode struct {
	ID        int `json:"id"`
	CallFrame struct {
		FunctionName string `json:"functionName"`
		URL          string `json:"url"`
	} `json:"callFrame"`
	HitCount int   `json:"hitCount"`
	Children []int `json:"children"`
}

type cpuProfile struct {
	Nodes      []cpuNode `json:"nodes"`
	Samples    []int     `json:"samples"`
	TimeDeltas []int64   `json:"timeDeltas"`
}

func cpuFile(u string) string {
	if strings.HasPrefix(u, "file://") {
		if p, err := url.PathUnescape(strings.TrimPrefix(u, "file://")); err == nil {
			return p
		}
	}
	return u
}

func parseCPUProfile(b []byte) ([]Call, error) {
	var p cpuProfile
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("decode cpuprofile: %w", err)
	}
	if len(p.Nodes) == 0 {
		return nil, errors.New("cpuprofile has no nodes")
	}
	byID := make(map[int]*cpuNode, len(p.Nodes))
	for i := range p.Nodes {
		byID[p.Nodes[i].ID] = &p.Nodes[i]
	}

	// Self cost per node: the time between samples when the profile has it,
	// else the hit count. Counts are the sample count either way.
	self := map[int]int64{}
	hits := map[int]int64{}
	if len(p.Samples) > 0 {
		for i, id := range p.Samples {
			hits[id]++
			if i < len(p.TimeDeltas) && p.TimeDeltas[i] > 0 {
				self[id] += p.TimeDeltas[i] * 1000 // microseconds to nanoseconds
			} else {
				self[id] += 1000
			}
		}
	} else {
		for _, n := range p.Nodes {
			hits[n.ID] = int64(n.HitCount)
			self[n.ID] = int64(n.HitCount) * 1000
		}
	}

	type total struct{ weight, hits int64 }
	incl := map[int]total{}
	var walk func(id, depth int) total
	walk = func(id, depth int) total {
		if t, ok := incl[id]; ok {
			return t
		}
		n := byID[id]
		t := total{self[id], hits[id]}
		if n != nil && depth < 10000 {
			for _, c := range n.Children {
				ct := walk(c, depth+1)
				t.weight += ct.weight
				t.hits += ct.hits
			}
		}
		incl[id] = t
		return t
	}

	named := func(n *cpuNode) (string, string, bool) {
		f := n.CallFrame.FunctionName
		if f == "" {
			f = "(anonymous)"
		}
		if strings.HasPrefix(f, "(") && f != "(anonymous)" { // (root), (program), (idle), (garbage collector)
			return "", "", false
		}
		return f, cpuFile(n.CallFrame.URL), true
	}

	var calls []Call
	for i := range p.Nodes {
		parent := &p.Nodes[i]
		pn, pf, ok := named(parent)
		if !ok {
			continue
		}
		for _, cid := range parent.Children {
			child := byID[cid]
			if child == nil {
				continue
			}
			cn, cf, ok := named(child)
			if !ok {
				continue
			}
			t := walk(cid, 0)
			calls = append(calls, Call{
				CallerName: pn, CallerFile: pf, CalleeName: cn, CalleeFile: cf,
				Calls: t.hits, Weight: t.weight,
			})
		}
	}
	return merge(calls), nil
}
