package parse

import (
	"strings"
	"testing"
)

// A method renamed for Swift carries the rename in its signature, written
// NS_SWIFT_NAME(name(labels:)), wherever the declaration puts it.
func TestObjCSwiftNameInSignature(t *testing.T) {
	res := parseAs(t, "objc", "Cart.m", `@interface Cart : NSObject
- (void)addItem:(NSString *)item
       quantity:(int)q NS_SWIFT_NAME(add(_:count:));
- (void)removeAll NS_SWIFT_NAME(clear());
- (void)checkoutWithCard:(NSString *)card __attribute__((swift_name("pay(card:)")));
- (void)plain:(int)x;
@end
`)
	want := map[string]string{
		"addItem:quantity:": "NS_SWIFT_NAME(add(_:count:))",
		"removeAll":         "NS_SWIFT_NAME(clear())",
		"checkoutWithCard:": "NS_SWIFT_NAME(pay(card:))",
		"plain:":            "",
	}
	for _, s := range res.Symbols {
		w, ok := want[s.Name]
		if !ok {
			continue
		}
		delete(want, s.Name)
		if w == "" {
			if strings.Contains(s.Signature, "SWIFT_NAME") {
				t.Errorf("%s: %q has a Swift name", s.Name, s.Signature)
			}
			continue
		}
		if strings.Count(strings.ReplaceAll(s.Signature, " ", ""), w) != 1 {
			t.Errorf("%s: signature %q does not carry %s once", s.Name, s.Signature, w)
		}
	}
	if len(want) > 0 {
		t.Errorf("no symbols for %v", want)
	}
}
