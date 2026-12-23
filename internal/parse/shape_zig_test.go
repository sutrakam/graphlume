package parse

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// zigtools/zls: `var eds: std.ArrayList(types.TextEdit) = try
// .initCapacity(...)` then `eds.appendAssumeCapacity(...)` (src/diff.zig:37,
// :49), and `var stack: std.ArrayList(...) = .empty;` then `stack.pop()`
// (src/features/selection_range.zig:32, :54). The receivers are values of a
// standard-library type, which the declaration states; read as bare names they
// were bound to repository methods of the same name.
func TestZigACallOnALocalIsACallOnTheTypeItsDeclarationStates(t *testing.T) {
	res := parse(t, "a.zig", `const std = @import("std");
const Stack = @import("stack.zig").Stack;
fn f(allocator: std.mem.Allocator, out: *std.ArrayList(u8)) !void {
    var eds: std.ArrayList(u8) = try .initCapacity(allocator, 4);
    eds.appendAssumeCapacity(1);
    var own: Stack = .{};
    own.pop();
    var list = std.ArrayList(u8).init(allocator);
    list.append(2);
    out.append(3);
}
`)
	want := map[int]map[string][2]string{
		4:  {"initCapacity": {"std.ArrayList", model.ReceiverType}, "ArrayList": {"std", model.ReceiverName}},
		5:  {"appendAssumeCapacity": {"std.ArrayList", model.ReceiverType}},
		7:  {"pop": {"Stack", model.ReceiverType}},
		9:  {"append": {"std.ArrayList", model.ReceiverType}},
		10: {"append": {"std.ArrayList", model.ReceiverType}},
	}
	for _, r := range res.References {
		w, ok := want[r.Range.Start.Line][r.Name]
		if !ok {
			continue
		}
		if r.Receiver != w[0] || r.ReceiverKind != w[1] {
			t.Errorf("line %d %s: receiver %q (%s), want %q (%s)", r.Range.Start.Line, r.Name, r.Receiver, r.ReceiverKind, w[0], w[1])
		}
		delete(want[r.Range.Start.Line], r.Name)
	}
	for line, names := range want {
		for name := range names {
			t.Errorf("no call of %s on line %d", name, line)
		}
	}
}
