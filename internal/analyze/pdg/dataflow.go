package pdg

// solve computes the control dependences and reaching definitions of a built
// graph. It returns false when the reaching-definitions sets would pass
// maxDataflowBits; the caller then skips the function whole.
func (f *Func) solve() bool {
	n := len(f.Nodes)
	f.reachExit()
	preds := f.preds()
	ipdom := f.postDominators(preds)
	f.cdeps = make([][]dep, n)
	for a := range f.Nodes {
		if ipdom[a] < 0 {
			continue
		}
		for _, e := range f.Nodes[a].Succ {
			if e.To == ipdom[a] {
				continue
			}
			d := dep{cond: a, label: e.Label}
			for r, steps := e.To, 0; r >= 0 && r != ipdom[a] && steps <= n; r, steps = ipdom[r], steps+1 {
				if !hasDep(f.cdeps[r], d) {
					f.cdeps[r] = append(f.cdeps[r], d)
				}
				if r == exitNode {
					break
				}
			}
		}
	}
	return f.reachingDefinitions(preds)
}

func hasDep(ds []dep, d dep) bool {
	for _, x := range ds {
		if x == d {
			return true
		}
	}
	return false
}

func (f *Func) preds() [][]int {
	p := make([][]int, len(f.Nodes))
	for a, nd := range f.Nodes {
		for _, e := range nd.Succ {
			p[e.To] = append(p[e.To], a)
		}
	}
	return p
}

// reachExit gives every node a way to the exit: a loop with no exit (Go's
// bare for) gets an edge from its head, so post-dominance is defined.
func (f *Func) reachExit() {
	for _, condsOnly := range []bool{true, false} {
		reached := make([]bool, len(f.Nodes))
		preds := f.preds()
		stack := []int{exitNode}
		reached[exitNode] = true
		for len(stack) > 0 {
			x := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, p := range preds[x] {
				if !reached[p] {
					reached[p] = true
					stack = append(stack, p)
				}
			}
		}
		for i := range f.Nodes {
			if !reached[i] && (!condsOnly || f.Nodes[i].Kind == KindCond) {
				f.Nodes[i].Succ = append(f.Nodes[i].Succ, Edge{To: exitNode})
			}
		}
	}
}

// postDominators returns each node's immediate post-dominator (the exit's is
// itself), by the iterative dominator algorithm on the reversed graph.
func (f *Func) postDominators(preds [][]int) []int {
	n := len(f.Nodes)
	order := make([]int, 0, n) // post-order of the reversed graph from the exit
	po := make([]int, n)
	seen := make([]bool, n)
	type frame struct{ node, next int }
	stack := []frame{{node: exitNode}}
	seen[exitNode] = true
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next < len(preds[top.node]) {
			p := preds[top.node][top.next]
			top.next++
			if !seen[p] {
				seen[p] = true
				stack = append(stack, frame{node: p})
			}
			continue
		}
		po[top.node] = len(order)
		order = append(order, top.node)
		stack = stack[:len(stack)-1]
	}
	ipdom := make([]int, n)
	for i := range ipdom {
		ipdom[i] = -1
	}
	ipdom[exitNode] = exitNode
	intersect := func(a, b int) int {
		for a != b {
			for po[a] < po[b] {
				a = ipdom[a]
			}
			for po[b] < po[a] {
				b = ipdom[b]
			}
		}
		return a
	}
	for changed := true; changed; {
		changed = false
		for i := len(order) - 1; i >= 0; i-- {
			x := order[i]
			if x == exitNode {
				continue
			}
			nd := -1
			for _, e := range f.Nodes[x].Succ {
				s := e.To
				if ipdom[s] < 0 {
					continue
				}
				if nd < 0 {
					nd = s
				} else {
					nd = intersect(s, nd)
				}
			}
			if nd >= 0 && ipdom[x] != nd {
				ipdom[x] = nd
				changed = true
			}
		}
	}
	return ipdom
}

// reachingDefinitions fills reachIn by the classic forward dataflow.
func (f *Func) reachingDefinitions(preds [][]int) bool {
	byVar := map[string][]int{}
	f.defs = nil
	for i, nd := range f.Nodes {
		for _, v := range nd.Defs {
			byVar[v] = append(byVar[v], len(f.defs))
			f.defs = append(f.defs, defSite{node: i, v: v})
		}
	}
	n := len(f.Nodes)
	if n*len(f.defs) > maxDataflowBits {
		return false
	}
	words := (len(f.defs) + 63) / 64
	in := make([][]uint64, n)
	out := make([][]uint64, n)
	for i := range in {
		in[i] = make([]uint64, words)
		out[i] = make([]uint64, words)
	}
	transfer := func(i int) bool {
		next := make([]uint64, words)
		copy(next, in[i])
		for _, v := range f.Nodes[i].Defs {
			for _, d := range byVar[v] {
				next[d/64] &^= 1 << (uint(d) % 64)
			}
		}
		for _, v := range f.Nodes[i].Defs {
			for _, d := range byVar[v] {
				if f.defs[d].node == i {
					next[d/64] |= 1 << (uint(d) % 64)
				}
			}
		}
		changed := false
		for w := range next {
			if next[w] != out[i][w] {
				changed = true
			}
		}
		out[i] = next
		return changed
	}
	for changed := true; changed; {
		changed = false
		for i := 0; i < n; i++ {
			for w := range in[i] {
				in[i][w] = 0
			}
			for _, p := range preds[i] {
				for w := range in[i] {
					in[i][w] |= out[p][w]
				}
			}
			if transfer(i) {
				changed = true
			}
		}
	}
	f.reachIn = in
	return true
}
