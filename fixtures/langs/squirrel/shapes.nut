// function commented() {}
# class AlsoCommented {}
const MAX = 10;
enum Color { Red, Green = 5, Blue }

class Base {
  name = "base";
  static count = 0;
  constructor(n) { name = n; }
  static function make() { return Base("static function no"); }
  function area() { return helper(1); }
}

class Point extends Base {
  x = 0;
  function area() { return x; }
}

class Dotted extends geo.Base {
  function go() {}
}

function Point::outside() { helper(1); }

function helper(a, b = 2) {
  local function inner() { return a; }
  local hidden = 3;
  return inner();
}

counter <- 0;
onTick <- function(t) { return t; }
