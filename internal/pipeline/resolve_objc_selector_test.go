package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A message reaches only a method of its whole selector: `[t foo:a bar:b]` is
// foo:bar:, and neither foo: nor foo:baz:, whether the class declares all
// three or only the others.
func TestObjCMessageReachesItsWholeSelectorOnly(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Lib/Thing.h": `#import <Foundation/Foundation.h>
@interface Thing : NSObject
- (void)foo:(int)a;
- (void)foo:(int)a baz:(int)b;
- (void)foo:(int)a bar:(int)b;
@end
@interface Other : NSObject
- (void)foo:(int)a;
- (void)foo:(int)a baz:(int)b;
@end
`,
		"Lib/Use.m": `#import "Thing.h"
@implementation Use
- (void)whole:(Thing *)t {
    [t foo:1 bar:2];
}
- (void)missing:(Other *)o {
    [o foo:1 qux:2];
}
- (void)untyped:(id)o {
    [o foo:1 qux:2];
}
@end
`,
	})
	n := 0
	for _, e := range got {
		if e.Kind != model.EdgeCalls {
			continue
		}
		if strings.HasSuffix(e.Src, "Use.whole:") && strings.HasSuffix(e.Dst, "Thing.foo:bar:") {
			n++
			continue
		}
		t.Errorf("wrong edge %+v", e)
	}
	if n != 1 {
		t.Errorf("foo:bar: was reached %d times, want 1: %+v", n, got)
	}
}

// Across the two languages the labels count as well: an Objective-C message
// reaches the Swift method that has its selector, and a Swift call the
// Objective-C method that is imported with its labels.
func TestSwiftAndObjectiveCCompareLabels(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Shop/Checkout.swift": `import Foundation

@objc class Checkout: NSObject {
    @objc func pay(_ cart: Int, amount: Int) { }
    @objc func pay(_ cart: Int, tip: Int) { }
    @objc func send(_ a: Int, to: Int) { }
    @objc func load(id: Int, kind: Int) { }
    @objc func fetch(id: Int) async { }
}
class Till {
    func right(cart: Cart) { cart.addItem(1, quantity: 2) }
    func wrong(cart: Cart) { cart.addItem(1, colour: 2) }
    func pruned(cart: Cart) { cart.insertItem(1, at: 2) }
    func trailing(cart: Cart) { cart.runItem(1) { } }
    func renamed(cart: Cart) { cart.put(1, count: 2) }
    func renamedWrong(cart: Cart) { cart.put(1, size: 2) }
}
`,
		"Shop/Cart.h": `#import <Foundation/Foundation.h>
@interface Cart : NSObject
- (void)addItem:(int)item quantity:(int)q;
- (void)insertItem:(int)item atIndex:(int)i;
- (void)runItem:(int)item completion:(void (^)(void))done;
- (void)storeItem:(int)item n:(int)n NS_SWIFT_NAME(put(_:count:));
@end
`,
		"Shop/Use.m": `#import "Cart.h"
@implementation Use
- (void)payTip:(Checkout *)c {
    [c pay:1 tip:3];
}
- (void)sendFrom:(Checkout *)c {
    [c send:1 from:3];
}
- (void)loadIt:(Checkout *)c {
    [c loadWithId:1 kind:3];
}
- (void)fetchIt:(Checkout *)c {
    [c fetchWithId:1 completionHandler:nil];
}
@end
`,
	})
	calls := map[string][]langEdge{}
	for _, e := range got {
		if e.Kind == model.EdgeCalls {
			src := e.Src[strings.LastIndexByte(e.Src, '.')+1:]
			calls[src] = append(calls[src], e)
		}
	}
	for _, w := range []struct {
		src, dst string
		line     int
	}{
		{"payTip:", "Checkout.pay", 5},
		{"sendFrom:", "", 0},
		{"loadIt:", "Checkout.load", 7},
		{"fetchIt:", "Checkout.fetch", 8},
		{"right", "Cart.addItem:quantity:", 3},
		{"wrong", "", 0},
		{"pruned", "Cart.insertItem:atIndex:", 4},
		{"trailing", "Cart.runItem:completion:", 5},
		{"renamed", "Cart.storeItem:n:", 6},
		{"renamedWrong", "", 0},
	} {
		es := calls[w.src]
		if w.dst == "" {
			if len(es) != 0 {
				t.Errorf("%s reaches %+v, want nothing", w.src, es)
			}
			continue
		}
		if len(es) != 1 || !strings.HasSuffix(es[0].Dst, w.dst) || es[0].DstLine != w.line {
			t.Errorf("%s reaches %+v, want %s line %d", w.src, es, w.dst, w.line)
			continue
		}
		if es[0].Confidence.AtLeast(model.ConfidenceHigh) {
			t.Errorf("%s is %s, want medium at most", w.src, es[0].Confidence)
		}
	}
}

// A selector `@objc(...)` gives a Swift method is its name in Objective-C,
// whatever its labels, on whichever line above the declaration it is written.
func TestObjCMessageReachesASwiftMethodByItsStatedSelector(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Shop/Checkout.swift": `import Foundation

@objc class Checkout: NSObject {
    @objc(pay:note:)
    func pay(_ cart: Int, tip: Int) { }
    @objc(send:from:)
    // not @objc(send:to:)
    @available(iOS 13, *)
    @discardableResult
    public func send(_ a: Int, sender: Int) -> Int { 1 }
    @objc(drop:for:) func drop(_ a: Int, reason: Int) { }
    @objc
    func keep(_ a: Int, tag: Int) { }
    @available(*, message: "was @objc(move:by:)")
    func move(_ a: Int, to: Int) { }
    @objc(initWithCart:owner:) /* the old name */
    init(cart: Int, user: Int) { }
}
`,
		"Shop/Use.m": `#import <Foundation/Foundation.h>
@implementation Use
- (void)payIt:(Checkout *)c { [c pay:1 note:3]; }
- (void)payLabel:(Checkout *)c { [c pay:1 tip:3]; }
- (void)sendIt:(Checkout *)c { [c send:1 from:3]; }
- (void)dropIt:(Checkout *)c { [c drop:1 for:3]; }
- (void)keepIt:(Checkout *)c { [c keep:1 tag:3]; }
- (void)keepWrong:(Checkout *)c { [c keep:1 by:3]; }
- (void)moveIt:(Checkout *)c { [c move:1 by:3]; }
- (void)initIt:(Checkout *)c { [c initWithCart:1 owner:3]; }
@end
`,
	})
	reached := map[string][]langEdge{}
	for _, e := range got {
		if e.Kind == model.EdgeCalls {
			src := e.Src[strings.LastIndexByte(e.Src, '.')+1:]
			reached[src] = append(reached[src], e)
		}
	}
	for src, dst := range map[string]string{
		"payIt:": "Checkout.pay", "payLabel:": "", "sendIt:": "Checkout.send", "dropIt:": "Checkout.drop",
		"keepIt:": "Checkout.keep", "keepWrong:": "", "moveIt:": "", "initIt:": "Checkout.init",
	} {
		es := reached[src]
		if dst == "" {
			if len(es) != 0 {
				t.Errorf("%s reaches %+v, want nothing", src, es)
			}
		} else if len(es) != 1 || !strings.HasSuffix(es[0].Dst, dst) || es[0].Confidence != model.ConfidenceMedium {
			t.Errorf("%s reaches %+v, want %s at medium", src, es, dst)
		}
	}
}
