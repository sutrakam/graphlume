package parse

import (
	"sort"
	"strings"
	"testing"
)

func TestRubySuperIsACall(t *testing.T) {
	res := parse(t, "a.rb", `class Request < Base
  def initialize(env)
    super
    @env = env
  end

  def run(a)
    super(a, 1)
  end

  def self.build
    super()
  end

  def other
    super.merge(1)
  end

  define_method(:dyn) { super() }
end
`)
	var got []string
	for _, r := range refRows(res) {
		if strings.Contains(r, "recv=super/super") {
			got = append(got, r)
		}
	}
	wantList(t, "super calls", got, []string{
		"reference.call build recv=super/super args=?",
		"reference.call initialize recv=super/super args=?",
		// `super.merge(1)` is a call of merge on the result; it is not a super call
		// of other.
		"reference.call merge recv=super/super args=1",
		"reference.call run recv=super/super args=?",
	})
}

func TestRubyMixinStatementIsNotACall(t *testing.T) {
	res := parse(t, "a.rb", `module M
  include Comparable
  extend Forwardable
  prepend Rack::Hooks
  include some_helper
  host.include(Other)
  thing.extend(Mod)
end
`)
	var calls, supers []string
	for _, r := range res.References {
		switch {
		case strings.HasPrefix(r.Kind, "reference.call"):
			calls = append(calls, r.Name+"/"+r.Receiver)
		case strings.HasPrefix(r.Kind, "reference.implementation"):
			supers = append(supers, r.Name)
		}
	}
	// A bare mixin statement (even `include some_helper`, which names no module)
	// is no call; one with a receiver is still a call.
	sort.Strings(calls)
	wantList(t, "calls", calls, []string{"extend/thing", "include/host"})
	wantList(t, "supertypes", supers, []string{"Comparable", "Forwardable", "Hooks"})
}

// A name written alone in a method body is a call of a method of that name on
// self unless the method declares a local of it. The grammar reads both as an
// identifier, so the calls had no reference.
func TestRubyBareNameInAMethodIsACallUnlessItIsALocal(t *testing.T) {
	res := parse(t, "a.rb", `class T
  def run(arg)
    helper
    x = 1
    puts x + arg
    list.each { |item| item.go }
    timestamp + 1
  end
  value
end
`)
	wantList(t, "references", refRows(res), []string{
		"reference.call each recv=list/name args=?",
		"reference.call go recv=item/name args=?",
		"reference.call helper recv=/bare args=?",
		"reference.call list recv=/bare args=?",
		"reference.call puts recv=/bare args=1",
		"reference.call timestamp recv=/bare args=?",
	})
}

// A method defined inside another (`obj.instance_eval do def persisted? ...`)
// is a definition: its name is not a bare call, and a held-out project had one
// bound to itself per nested definition. Its own body is still read.
func TestRubyNestedDefNameIsNotACall(t *testing.T) {
	res := parse(t, "a.rb", `class T
  def stub(obj)
    obj.instance_eval do
      def persisted?
        helper
      end
    end
  end
end
`)
	wantList(t, "references", refRows(res), []string{
		"reference.call helper recv=/bare args=?",
		"reference.call instance_eval recv=obj/name args=?",
	})
}

// An attribute declared in a block with no class or module around it
// (`define_class("User") do attr_accessor :foo end`, `Class.new do ... end`)
// belongs to a class made at run time that has no name here. Recorded as a
// method of the file, it caught the DSL call `foo { 123 }` written beside it,
// at high. Declared in a class body, or in a block inside a module, it stays.
func TestRubyAttributeInATopLevelBlockIsNotAFileMethod(t *testing.T) {
	res := parse(t, "a_spec.rb", `describe "x" do
  it "y" do
    define_class("User") do
      attr_accessor :foo
    end
    foo { 123 }
  end
end

module Concern
  included do
    attr_reader :bar
  end
end

class T
  attr_writer :baz
end
`)
	wantList(t, "symbols", symbolNames(res), []string{"Concern", "bar", "T", "baz"})
}
