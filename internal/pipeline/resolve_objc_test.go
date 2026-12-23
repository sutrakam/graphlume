package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestObjCResolution indexes a small Objective-C application and checks every
// message and C call against what the #imports make it reach.
//
// What it is built to catch: two Pricing classes in different directories where
// only the one the file imports is meant; two classes that both declare
// saveItem: where the receiver's declared class says which; a C function and a
// static helper; and a framework call (`[NSNotificationCenter
// postNotificationName:...]`) whose method name a repository class also
// declares. The last one binds at low, wrongly, and is listed as known: the
// receiver of that message is the value of another message, whose type the
// source does not state.
func TestObjCResolution(t *testing.T) {
	got := langEdges(t, objcFixture())
	high, med := model.ConfidenceHigh, model.ConfidenceMedium
	wants := []want{
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Cart.m:Cart.recalc", high},
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Cart.m:helper", high},
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Models/Item.h:Item.initWithName:", high},
		// The message also reaches the method Item's @implementation defines.
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Models/Item.m:Item.initWithName:", high},
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Store/Store.m:Store.saveItem:", high},
		{"Shop/Pricing/Pricing.m:Pricing.discountFor:", "Shop/Models/Item.m:Item.price", med},
		{"ShopTests/CartTests.m:CartTests.testAdd", "Shop/Cart.m:Cart.recalc", high},
		{"ShopTests/CartTests.m:CartTests.testAdd", "Shop/Cart.m:Cart.sharedCart", high},
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Pricing/Pricing.h:Pricing.discountFor:", high},
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Pricing/Pricing.m:taxRate", high},
		{"Shop/Cart.m:Cart.addItem:quantity:", "Shop/Store/Store.h:Store.saveItem:", high},
		// Item.h reaches Pricing.m only through Pricing.h: a type found by its
		// name alone is a preference.
		{"Shop/Pricing/Pricing.m:Pricing.discountFor:", "Shop/Models/Item.h:Item.price", med},
		{"ShopTests/CartTests.m:CartTests.testAdd", "Shop/Cart.h:Cart.recalc", high},
		{"ShopTests/CartTests.m:CartTests.testAdd", "Shop/Cart.h:Cart.sharedCart", high},
	}
	forbid := []want{
		{Src: "Shop/", Dst: "Vendor/"},
		{Src: "Shop/Cart.m", Dst: "Shop/Store/Cache"},
	}
	scoreEdges(t, got, wants, forbid, nil,
		want{Src: "Shop/Cart.m:Cart.addItem:quantity:", Dst: "Shop/Events/Events.h:Events.postNotificationName:object:"},
		want{Src: "Shop/Cart.m:Cart.addItem:quantity:", Dst: "Shop/Events/Events.m:Events.postNotificationName:object:"})
}

func objcFixture() map[string]string {
	return map[string]string{
		"Shop/Models/Item.h": `#import <Foundation/Foundation.h>

@interface Item : NSObject
@property (nonatomic, copy) NSString *name;
- (instancetype)initWithName:(NSString *)name;
- (double)price;
@end
`,
		"Shop/Models/Item.m": `#import "Item.h"

@implementation Item
- (instancetype)initWithName:(NSString *)name {
    self = [super init];
    if (self) {
        _name = name;
    }
    return self;
}
- (double)price { return 1.0; }
@end
`,
		"Shop/Pricing/Pricing.h": `#import <Foundation/Foundation.h>
#import "Item.h"

@interface Pricing : NSObject
+ (double)discountFor:(Item *)item;
@end

double taxRate(void);
`,
		"Shop/Pricing/Pricing.m": `#import "Pricing.h"

@implementation Pricing
+ (double)discountFor:(Item *)item {
    return [item price] * 0.9;
}
@end

double taxRate(void) { return 0.2; }
`,
		"Vendor/Pricing/Pricing.h": `#import <Foundation/Foundation.h>

@interface Pricing : NSObject
+ (double)discountFor:(id)thing;
@end
`,
		"Vendor/Pricing/Pricing.m": `#import "Pricing.h"

@implementation Pricing
+ (double)discountFor:(id)thing { return 0; }
@end
`,
		"Shop/Store/Store.h": `#import <Foundation/Foundation.h>
#import "Item.h"

@interface Store : NSObject
- (void)saveItem:(Item *)item;
@end
`,
		"Shop/Store/Store.m": `#import "Store.h"

@implementation Store
- (void)saveItem:(Item *)item { }
@end
`,
		"Shop/Store/Cache.h": `#import <Foundation/Foundation.h>
#import "Item.h"

@interface Cache : NSObject
- (void)saveItem:(Item *)item;
@end
`,
		"Shop/Store/Cache.m": `#import "Cache.h"

@implementation Cache
- (void)saveItem:(Item *)item { }
@end
`,
		"Shop/Events/Events.h": `#import <Foundation/Foundation.h>

@interface Events : NSObject
- (void)postNotificationName:(NSString *)name object:(id)object;
@end
`,
		"Shop/Events/Events.m": `#import "Events.h"

@implementation Events
- (void)postNotificationName:(NSString *)name object:(id)object { }
@end
`,
		"Shop/Cart.h": `#import <Foundation/Foundation.h>
#import "Item.h"

@interface Cart : NSObject
- (void)addItem:(Item *)item quantity:(NSInteger)q;
- (void)recalc;
+ (instancetype)sharedCart;
@end
`,
		"Shop/Cart.m": `#import "Cart.h"
#import "Models/Item.h"
#import "Pricing/Pricing.h"
#import "Store/Store.h"
@import UIKit;

static double helper(double x) { return x; }

@implementation Cart

- (void)addItem:(Item *)item quantity:(NSInteger)q {
    double x = [Pricing discountFor:item];
    Store *store = [[Store alloc] init];
    [store saveItem:item];
    Item *y = [[Item alloc] initWithName:@"a"];
    [self recalc];
    helper(x);
    double t = taxRate();
    NSLog(@"total %f", x + t);
    [[NSNotificationCenter defaultCenter] postNotificationName:@"added" object:nil];
}

+ (instancetype)sharedCart { return nil; }
- (void)recalc { }
@end
`,
		"ShopTests/CartTests.m": `#import <XCTest/XCTest.h>
#import "Cart.h"

@interface CartTests : XCTestCase
@end

@implementation CartTests
- (void)testAdd {
    Cart *cart = [Cart sharedCart];
    [cart recalc];
}
@end
`,
	}
}

// TestObjCFrameworkUmbrella: a test target imports the framework the
// repository builds through its umbrella header, `#import <Kit/Kit.h>`, which
// imports the framework's public headers in turn. A message to one of the
// framework's classes reaches its declaration and its @implementation: the
// class method, not the instance method of the same name, and of the methods
// that share a first keyword, the one whose whole selector the message spells. A
// category on a Foundation class adds methods to that class.
func TestObjCFrameworkUmbrella(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Kit/include/Kit.h": `#import <Foundation/Foundation.h>
#import "Widget.h"
#import "NSArray+Kit.h"
`,
		"Kit/include/NSArray+Kit.h": `#import <Foundation/Foundation.h>

@interface NSArray (Kit)
- (NSArray *)kit_without:(id)object;
+ (NSArray *)kit_empty;
@end
`,
		"Kit/NSArray+Kit.m": `#import "NSArray+Kit.h"

@implementation NSArray (Kit)
- (NSArray *)kit_without:(id)object {
    return self;
}
+ (NSArray *)kit_empty {
    return @[];
}
@end
`,
		"Kit/include/Widget.h": `#import <Foundation/Foundation.h>

@interface Widget : NSObject
+ (instancetype)widgetNamed:(NSString *)name;
- (instancetype)widgetNamed:(NSString *)name;
+ (instancetype)sized:(int)w;
+ (instancetype)sized:(int)w height:(int)h;
@end
`,
		"Kit/Widget.m": `#import "Widget.h"

@implementation Widget
+ (instancetype)widgetNamed:(NSString *)name {
    return [[self alloc] init];
}
- (instancetype)widgetNamed:(NSString *)name {
    return self;
}
+ (instancetype)sized:(int)w {
    return nil;
}
+ (instancetype)sized:(int)w height:(int)h {
    return nil;
}
@end
`,
		"KitTests/WidgetTests.m": `#import <XCTest/XCTest.h>
#import <Kit/Kit.h>

@interface WidgetTests : XCTestCase
@end

@implementation WidgetTests
- (void)testNamed {
    Widget *w = [Widget widgetNamed:@"a"];
    XCTAssertNotNil(w);
}
- (void)testSized {
    XCTAssertNotNil([Widget sized:1 height:2]);
}
- (void)testCategory {
    NSArray *list = [NSArray kit_empty];
    XCTAssertNotNil([list kit_without:@1]);
}
@end
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"KitTests/WidgetTests.m:WidgetTests.testNamed", "Kit/include/Widget.h:Widget.widgetNamed:", high},
		{"KitTests/WidgetTests.m:WidgetTests.testNamed", "Kit/Widget.m:Widget.widgetNamed:", high},
		// sized: and sized:height: share the name; the selector's parts choose.
		{"KitTests/WidgetTests.m:WidgetTests.testSized", "Kit/include/Widget.h:Widget.sized:height:", high},
		{"KitTests/WidgetTests.m:WidgetTests.testSized", "Kit/Widget.m:Widget.sized:height:", high},
		// A category the framework adds to a Foundation class: its methods
		// are the class's, for the class and for a value of it.
		{"KitTests/WidgetTests.m:WidgetTests.testCategory", "Kit/include/NSArray+Kit.h:NSArray.kit_empty", high},
		{"KitTests/WidgetTests.m:WidgetTests.testCategory", "Kit/NSArray+Kit.m:NSArray.kit_empty", high},
		{"KitTests/WidgetTests.m:WidgetTests.testCategory", "Kit/include/NSArray+Kit.h:NSArray.kit_without:", high},
		{"KitTests/WidgetTests.m:WidgetTests.testCategory", "Kit/NSArray+Kit.m:NSArray.kit_without:", high},
	}
	scoreEdges(t, got, wants, nil, nil)
}

// TestObjCInheritedMessage: a subclass declared `@interface Sub : Base` sends
// itself, and its superclass, a message Base declares. The class's own
// methods do not declare it; its superclass does, in its header, and defines
// it in its @implementation.
func TestObjCInheritedMessage(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Tests/BaseCase.h": `#import <XCTest/XCTest.h>

@interface BaseCase : XCTestCase
- (void)waitCommon;
@end
`,
		"Tests/BaseCase.m": `#import "BaseCase.h"

@implementation BaseCase
- (void)setUp {
    [super setUp];
}
- (void)waitCommon {
}
@end
`,
		"Tests/LoaderTests.m": `#import "BaseCase.h"

@interface LoaderTests : BaseCase
@end

@implementation LoaderTests
- (void)setUp {
    [super setUp];
}
- (void)testLoad {
    [self waitCommon];
}
@end
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		// The superclass's declaration and definition are one method; the
		// definition is what runs.
		{"Tests/LoaderTests.m:LoaderTests", "Tests/BaseCase.h:BaseCase", model.ConfidenceMedium},
		{"Tests/LoaderTests.m:LoaderTests.testLoad", "Tests/BaseCase.m:BaseCase.waitCommon", high},
		{"Tests/LoaderTests.m:LoaderTests.setUp", "Tests/BaseCase.m:BaseCase.setUp", high},
	}
	scoreEdges(t, got, wants, nil, nil)
}

// TestObjCPropertyAndReturnTypes: `[self.cache purge]` is a message to what the
// property `cache` declares it holds, and `Cache *c = [Cache shared]` gives c
// the class `+shared` declares it returns.
func TestObjCPropertyAndReturnTypes(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Lib/Cache.h": `#import <Foundation/Foundation.h>

@interface Cache : NSObject
+ (nullable Cache *)shared;
- (void)purge;
@end

@interface Store : NSObject
- (void)purge;
@end
`,
		"Lib/Cache.m": `#import "Cache.h"

@implementation Cache
+ (Cache *)shared { return nil; }
- (void)purge {}
@end

@implementation Store
- (void)purge {}
@end
`,
		"Tests/CacheTests.m": `#import <XCTest/XCTest.h>
#import "Cache.h"

@interface CacheTests : XCTestCase
@property (nonatomic, strong, nullable) Cache *cache;
@end

@implementation CacheTests
- (void)tearDown {
    [self.cache purge];
}
- (void)testShared {
    [[Cache shared] purge];
}
- (void)testStored {
    Cache *c = [Cache shared];
    [c purge];
}
@end
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"Tests/CacheTests.m:CacheTests.tearDown", "Lib/Cache.h:Cache.purge", high},
		{"Tests/CacheTests.m:CacheTests.tearDown", "Lib/Cache.m:Cache.purge", high},
		{"Tests/CacheTests.m:CacheTests.testShared", "Lib/Cache.h:Cache.shared", high},
		{"Tests/CacheTests.m:CacheTests.testShared", "Lib/Cache.m:Cache.shared", high},
		{"Tests/CacheTests.m:CacheTests.testStored", "Lib/Cache.h:Cache.shared", high},
		{"Tests/CacheTests.m:CacheTests.testStored", "Lib/Cache.m:Cache.shared", high},
		{"Tests/CacheTests.m:CacheTests.testStored", "Lib/Cache.h:Cache.purge", high},
		{"Tests/CacheTests.m:CacheTests.testStored", "Lib/Cache.m:Cache.purge", high},
	}
	forbid := []want{{Src: "Tests/", Dst: "Lib/Cache.h:Store"}, {Src: "Tests/", Dst: "Lib/Cache.m:Store"}}
	scoreEdges(t, got, wants, forbid, nil)
}

// TestObjCHeaderInOtherDirectory: a framework that keeps its public headers in
// include/ and its sources beside it. Kit/include/Adapter.h and Kit/Adapter.m
// are one class, and a message to it is bound, not left between two.
func TestObjCHeaderInOtherDirectory(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Kit/include/Adapter.h": `#import <Foundation/Foundation.h>

@interface Adapter : NSObject
+ (id)adapterForClass:(Class)cls;
@end
`,
		"Kit/Adapter.m": `#import "Adapter.h"

@implementation Adapter
+ (id)adapterForClass:(Class)cls {
    return nil;
}
@end
`,
		"KitTests/AdapterTests.m": `#import "Adapter.h"

@interface AdapterTests : NSObject
@end

@implementation AdapterTests
- (void)testAdapter {
    [Adapter adapterForClass:nil];
}
@end
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"KitTests/AdapterTests.m:AdapterTests.testAdapter", "Kit/include/Adapter.h:Adapter.adapterForClass:", high},
		{"KitTests/AdapterTests.m:AdapterTests.testAdapter", "Kit/Adapter.m:Adapter.adapterForClass:", high},
	}
	scoreEdges(t, got, wants, nil, nil)
}

// TestObjCOwnClass: in a class method, `[[self alloc] initWithName:n]` makes an
// instance of the class the method is written in, and `[self.class shared]`
// and `[[self class] shared]` are messages to that class.
func TestObjCOwnClass(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Lib/Adapter.m": `#import <Foundation/Foundation.h>

@interface Adapter : NSObject
@end

@implementation Adapter
+ (instancetype)adapterNamed:(NSString *)name {
    return [[self alloc] initWithName:name];
}
+ (instancetype)initWithName:(NSString *)name {
    return nil;
}
- (instancetype)initWithName:(NSString *)name {
    return self;
}
+ (instancetype)shared {
    return nil;
}
- (void)reset {
    [self.class shared];
    [[self class] shared];
}
@end
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"Lib/Adapter.m:Adapter.adapterNamed:", "Lib/Adapter.m:Adapter.initWithName:", high},
		{"Lib/Adapter.m:Adapter.reset", "Lib/Adapter.m:Adapter.shared", high},
	}
	scoreEdges(t, got, wants, nil, nil)
}
