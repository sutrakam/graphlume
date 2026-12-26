package parse

import (
	"sort"

	ts "github.com/odvcencio/gotreesitter"
)

// descIndex finds the node at a byte range, as ts.Node's
// NamedDescendantForByteRange does, for many ranges of one tree.
//
// From gotreesitter v0.59 a node's i-th child is found by walking its children
// from the first, so NamedDescendantForByteRange costs the square of a node's
// child count at every level it descends through. Called once per definition
// on a file of 40,000 top-level functions (1.4 MB of Go) that is minutes of
// work where it was a second. The index reads each node's children once, as a
// slice, the first time a lookup passes through it, and finds the child that
// holds a range by binary search.
//
// It lives for one pass over one tree: the caller makes it before its loop
// over the tags and drops it after. It is not safe for concurrent use.
type descIndex struct {
	root *ts.Node
	kids map[*ts.Node][]*ts.Node

	// clock is the time left to read the tree (readclock.go). Past it no node
	// is found, which ends the caller's loop over its tags.
	clock *readClock

	// bound holds, per MATLAB workspace, the names it binds (lang_matlab.go),
	// and private, per D body, its private members (lang_d.go).
	bound   map[*ts.Node]map[string]bool
	private map[*ts.Node]map[*ts.Node]bool
}

func newDescIndex(root *ts.Node) *descIndex {
	return &descIndex{root: root, kids: map[*ts.Node][]*ts.Node{}, clock: readClockOf(root)}
}

func (d *descIndex) children(n *ts.Node) []*ts.Node {
	if ks, ok := d.kids[n]; ok {
		return ks
	}
	ks := n.Children()
	d.kids[n] = ks
	return ks
}

// named is root.NamedDescendantForByteRange(start, end): the deepest named
// node whose range holds [start, end], or the root when no named node below
// it does. The rules for each child are the library's, applied from the first
// child that ends at or after end (siblings end in order).
func (d *descIndex) named(start, end uint32) *ts.Node {
	if d == nil || d.root == nil || end < start || d.clock.out() {
		return nil
	}
	node, last := d.root, d.root
	for {
		ks := d.children(node)
		i := sort.Search(len(ks), func(i int) bool { return ks[i] != nil && ks[i].EndByte() >= end })
		var next *ts.Node
		for ; i < len(ks); i++ {
			c := ks[i]
			if c == nil {
				continue
			}
			cs, ce := c.StartByte(), c.EndByte()
			if ce < end {
				continue
			}
			if cs == ce {
				if ce < start {
					continue
				}
			} else if ce <= start {
				continue
			}
			if cs > start {
				break
			}
			next = c
			break
		}
		if next == nil {
			return last
		}
		node = next
		if next.IsNamed() {
			last = next
		}
	}
}
