package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// An Objective-C method is named by its whole selector (addItem:quantity:),
// and Swift calls it by its first piece with labels (addItem(_:quantity:)), or
// without the `With` that names the first argument (initWithName:age: is
// init(name:age:)). A Swift call reaches the Objective-C method, and an
// Objective-C message reaches a Swift method, at medium: never above, since
// Swift's import rules are read in part.
func TestSwiftAndObjectiveCMeetAcrossSelectorNames(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Shop/Cart.h": `#import <Foundation/Foundation.h>
@interface Cart : NSObject
- (void)addItem:(NSString *)item quantity:(int)q;
- (void)addItem:(NSString *)item;
- (void)clear;
@end
`,
		"Shop/Cart.m": `#import "Cart.h"
@implementation Cart
- (void)addItem:(NSString *)item quantity:(int)q {
}
- (void)addItem:(NSString *)item {
}
- (void)clear {
}
- (void)reportWithLabel:(NSString *)label count:(int)n {
}
- (void)sendTo:(Checkout *)c {
    [c pay:self amount:3];
}
@end
`,
		"Shop/Checkout.swift": `import Foundation

@objc class Checkout: NSObject {
    @objc func pay(_ cart: Cart, amount: Int) {
    }

    func run(cart: Cart) {
        cart.addItem("apple", quantity: 2)
        cart.clear()
        cart.report(label: "x", count: 1)
    }
}
`,
	})
	// An Objective-C method is declared in the header and defined in the
	// implementation; either is the method, so the destination is compared
	// without its file.
	type key struct{ src, dst string }
	edges := map[key]langEdge{}
	for _, e := range got {
		if e.Kind == model.EdgeCalls {
			dst := e.Dst
			if strings.HasPrefix(dst, "Shop/Cart.h:") || strings.HasPrefix(dst, "Shop/Cart.m:") {
				dst = "Cart:" + dst[len("Shop/Cart.h:"):]
			}
			edges[key{e.Src, dst}] = e
		}
	}
	run := "Shop/Checkout.swift:Checkout.run"
	for _, want := range []key{
		{run, "Cart:Cart.addItem:quantity:"},
		{run, "Cart:Cart.reportWithLabel:count:"},
		{"Shop/Cart.m:Cart.sendTo:", "Shop/Checkout.swift:Checkout.pay"},
	} {
		e, ok := edges[want]
		if !ok {
			t.Errorf("no call %s -> %s; calls: %v", want.src, want.dst, got)
			continue
		}
		if e.Confidence != model.ConfidenceMedium && e.Confidence != model.ConfidenceLow {
			t.Errorf("%s -> %s at %s, want medium at most: %+v", want.src, want.dst, e.Confidence, e)
		}
	}
	if _, ok := edges[key{run, "Cart:Cart.addItem:"}]; ok {
		t.Errorf("the two-argument Swift call reached the one-argument selector: %v", got)
	}
	if e, ok := edges[key{run, "Cart:Cart.clear"}]; !ok {
		t.Errorf("a selector of no arguments is one name in both languages: %v", got)
	} else if e.Confidence == model.ConfidenceExact {
		t.Errorf("a heuristic binding is exact: %+v", e)
	}
}

// An Objective-C method renamed for Swift (NS_SWIFT_NAME, CF_SWIFT_NAME or
// the swift_name attribute) is called from Swift by the new name only: a
// Swift call of the new name reaches the method, at medium at most, and the
// name Swift would otherwise have imported reaches nothing. The rename may
// sit on a later line of a long declaration.
func TestSwiftCallsFollowNSSwiftNameRenames(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Shop/Cart.h": `#import <Foundation/Foundation.h>
@interface Cart : NSObject
- (void)addItem:(NSString *)item
       quantity:(int)q NS_SWIFT_NAME(add(_:count:));
- (void)removeAll NS_SWIFT_NAME(clear());
- (void)checkoutWithCard:(NSString *)card __attribute__((swift_name("pay(card:)")));
@end
`,
		"Shop/Cart.m": `#import "Cart.h"
@implementation Cart
- (void)addItem:(NSString *)item quantity:(int)q {
}
- (void)removeAll {
}
- (void)checkoutWithCard:(NSString *)card {
}
@end
`,
		"Shop/Till.swift": `import Foundation

class Till {
    func run(cart: Cart) {
        cart.add("apple", count: 2)
        cart.clear()
        cart.pay(card: "visa")
    }

    func old(cart: Cart) {
        cart.addItem("apple", quantity: 2)
        cart.checkout(card: "visa")
    }
}
`,
	})
	type key struct{ src, dst string }
	edges := map[key]langEdge{}
	for _, e := range got {
		if e.Kind == model.EdgeCalls {
			dst := e.Dst
			if strings.HasPrefix(dst, "Shop/Cart.h:") || strings.HasPrefix(dst, "Shop/Cart.m:") {
				dst = "Cart:" + dst[len("Shop/Cart.h:"):]
			}
			edges[key{e.Src, dst}] = e
		}
	}
	run := "Shop/Till.swift:Till.run"
	for _, want := range []key{
		{run, "Cart:Cart.addItem:quantity:"},
		{run, "Cart:Cart.removeAll"},
		{run, "Cart:Cart.checkoutWithCard:"},
	} {
		e, ok := edges[want]
		if !ok {
			t.Errorf("no call %s -> %s; calls: %v", want.src, want.dst, got)
			continue
		}
		if e.Confidence != model.ConfidenceMedium && e.Confidence != model.ConfidenceLow {
			t.Errorf("%s -> %s at %s, want medium at most: %+v", want.src, want.dst, e.Confidence, e)
		}
	}
	for k, e := range edges {
		if k.src == "Shop/Till.swift:Till.old" && strings.HasPrefix(k.dst, "Cart:") {
			t.Errorf("a renamed method was reached by the name Swift no longer imports: %+v", e)
		}
	}
}
