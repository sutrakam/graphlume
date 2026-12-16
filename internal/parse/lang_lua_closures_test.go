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
	if got := names(res2.References); got != "describe,helper,setmetatable" {
		t.Errorf("spec file: references %q, want describe,helper,setmetatable", got)
	}
}
