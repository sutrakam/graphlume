const helpers = @import("helpers.zig");

fn twice(x: i32) i32 {
    return x * 2;
}

pub fn run() i32 {
    return twice(21);
}
