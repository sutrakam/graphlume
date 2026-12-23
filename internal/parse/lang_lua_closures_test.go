package parse

import (
	"sort"
	"strings"
	"testing"
)

func TestLuaDetachedClosureCallsDropped(t *testing.T) {
	res := parse(t, "h.lua", `local function helper() end
local fmt = function() end

return function(options)
  local handler = {}
  local describe = function(x) return helper() end
  handler.suiteEnd = function()
    io.write(fmt())
  end
  return setmetatable(handler, { __call = function() fmt() end })
end
`)
	_ = res
	res2 := parse(t, "spec.lua", `local function helper() end
describe("x", function()
  helper()
end)
local t = setmetatable({}, { __call = function() helper() end })
`)
	names := func(rs []Reference) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Name)
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	// helper() is kept: `local describe = function` is a definition. fmt()
	// and write() in detached closures are dropped; setmetatable is called by
	// the returned function itself, which is detached too.
	if got := names(res.References); got != "helper" {
		t.Errorf("returned closure: references %q, want helper", got)
	}
	if got := names(res2.References); got != "describe,helper" {
		t.Errorf("spec file: references %q, want describe,helper (setmetatable is the base library)", got)
	}
}

func TestLuaBareBaseLibraryCallIsNotAField(t *testing.T) {
	res := parse(t, "types.lua", `local types = {}
function types.type(obj)
  return type(obj)
end
local function check(v)
  if type(v) == 'table' then return pairs(v) end
end
return types
`)
	for _, r := range res.References {
		if r.Name == "type" || r.Name == "pairs" {
			t.Errorf("bare %s() at line %d is the base library's, want no reference", r.Name, r.Range.Start.Line)
		}
	}
	res2 := parse(t, "x.lua", `local pairs = my_pairs
local function type(x) return x end
local function f(t) pairs(t); return type(t) end
`)
	got := map[string]bool{}
	for _, r := range res2.References {
		got[r.Name] = true
	}
	if !got["pairs"] || !got["type"] {
		t.Errorf("names the file binds itself are kept, got %v", got)
	}
}

func TestLuaBareCallOfLocalValueDropped(t *testing.T) {
	res := parse(t, "u.lua", `local utils = require 'pl.utils'
local concat = table.concat
local assert_arg = utils.assert_arg
local function run(d, q)
  local iter, err = d:select(q)
  assert_arg(1, q)
  return concat({iter()}, ",")
end
`)
	got := map[string]bool{}
	for _, r := range res.References {
		got[r.Name] = true
	}
	if got["concat"] || got["iter"] {
		t.Errorf("calls of locals holding values are dropped, got %v", got)
	}
	if !got["assert_arg"] || !got["select"] {
		t.Errorf("a module member alias and a method call are kept, got %v", got)
	}
}

func TestLuaNestedModuleTable(t *testing.T) {
	res := parse(t, "block.lua", `return function(busted)
  local block = {}
  local plain = {}
  function block.a() return block.b() end
  return block
end
`)
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = string(s.Kind)
	}
	if got["block"] != "variable" {
		t.Errorf("block: %q, want a variable (functions are declared on it)", got["block"])
	}
	if _, ok := got["plain"]; ok {
		t.Errorf("plain: a nested table nothing is declared on is not recorded")
	}
}
