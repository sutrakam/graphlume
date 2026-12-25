module main

import os

const max_sides = 8

pub const (
	red_hex = 0xff0000
	low     = 1
)

__global (
	counter int
)

pub struct Point {
	x int
	y int
}

union Bits {
	whole int
	part  f32
}

enum Color {
	red
	green = 5
}

interface Shape {
	name string
	area() int
}

type Id = int
pub type Number = f64 | int

fn (p Point) area() int {
	return p.x * p.y
}

pub fn (mut p Point) move(dx int) {
	p.x += dx
}

fn (a Point) + (b Point) Point {
	return a
}

fn Point.new() Point {
	return Point{}
}

// fn commented_out() {}
pub fn largest[T](items []T) T {
	local := items[0]
	return local
}

fn main() {
	println('fn quoted() {}')
}
