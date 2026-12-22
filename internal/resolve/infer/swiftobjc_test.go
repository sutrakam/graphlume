package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

func TestBridgedLabelsDiffer(t *testing.T) {
	specs := NewSpecs()
	r := &Resolver{objcRenamed: map[string][]string{"store:n:": {"- (void)store:(int)a n:(int)b NS_SWIFT_NAME(put(_:count:))"}}}
	for _, c := range []struct {
		name, labels, selector string // the Swift call, and an Objective-C method
		differ                 bool
	}{
		{"foo", "labels(_:bar:)", "foo:bar:", false},
		{"foo", "labels(_:bar:)", "foo:baz:", true},
		{"foo", "labels(_:bar:)", "foo:barely:", true},
		{"foo", "labels(x:bar:)", "foo:bar:", true},
		{"foo", "labels(_:_:)", "foo::", false},
		{"insert", "labels(_:at:)", "insert:atIndex:", false},
		{"report", "labels(withLabel:count:)", "reportWithLabel:count:", false},
		{"init", "labels(url:)", "initWithURL:", false},
		{"init", "labels(name:)", "initWithAge:", true},
		{"run", "labels(_:){_:}", "run:completion:", false},
		{"put", "labels(_:count:)", "store:n:", false},
		{"put", "labels(_:n:)", "store:n:", true},
		{"foo", "", "foo:baz:", false}, // not known
	} {
		ref := registry.Reference{Name: c.name, TypeArgs: c.labels}
		if got := r.bridgedLabelsDiffer(specs.For("swift"), ref, registry.SymbolIndexEntry{Name: c.selector, Language: "objc"}); got != c.differ {
			t.Errorf("%s %s, %s: differ %v, want %v", c.name, c.labels, c.selector, got, c.differ)
		}
	}
	for _, c := range []struct {
		selector, name, labels, objc string // a message, and a Swift method
		differ                       bool
	}{
		{"pay:tip:", "pay", "(_:tip:)", "", false},
		{"pay:tip:", "pay", "(_:tip?:)", "", false},
		{"pay:tip:", "pay", "(_:amount:)", "", true},
		{"pay:tip:", "pay", "(cart:tip:)", "", true},
		{"pay:tip:", "pay", "(_:)", "", true},
		{"initWithName:age:", "init", "(name:age:)", "", false},
		{"loadWithId:error:", "load", "(id:)", "", false},
		{"fetchWithCompletionHandler:", "fetch", "()", "", false},
		{"pay:note:", "pay", "(_:tip:)", "pay:note:", false},
		{"pay:tip:", "pay", "(_:tip:)", "pay:note:", true},
		{"pay:tip:", "pay", "", "", false}, // not known
	} {
		cand := registry.SymbolIndexEntry{Name: c.name, Language: "swift", SwiftLabels: c.labels, SwiftSelector: c.objc}
		if got := r.bridgedLabelsDiffer(specs.For("objc"), registry.Reference{Name: c.selector}, cand); got != c.differ {
			t.Errorf("%s, %s%s: differ %v, want %v", c.selector, c.name, c.labels, got, c.differ)
		}
	}
}
