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
