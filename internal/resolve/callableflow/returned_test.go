package callableflow

import (
	"context"
	"reflect"
	"testing"
)

// TestReturnedFunctions: a function whose every own return statement returns
// one nested function it declares is recorded with that function; an
// overloaded TypeScript function is keyed by its first signature, and a
// function value bound to a const is keyed by its declaration.
func TestReturnedFunctions(t *testing.T) {
	src := []byte(`export function defineStore(id: string): Def
export function defineStore(id: string, o: any): Def
export function defineStore(id: any, o?: any): Def {
  const opts = o
  function useStore(p?: any) {
    return create(id)
  }
  useStore.$id = id
  return useStore
}

export const make = (a: number) => {
  const inner = () => a
  if (a > 1) {
    return inner
  }
  return inner
}

function two(a) {
  function x() {}
  function y() {}
  if (a) return x
  return y
}

function obj() {
  function x() {}
  return { x }
}

function reassigned() {
  let x = () => 1
  x = other
  return x
}

function notNested(a) {
  return helper
}

function nestedReturnOnly() {
  function inner() {
    function deep() {}
    return deep
  }
  return 1
}
`)
	got, err := ReturnedFunctions(context.Background(), "typescript", src)
	if err != nil {
		t.Fatal(err)
	}
	want := []Returned{
		{Def: "defineStore", DefLine: 1, Name: "useStore", Line: 5},
		{Def: "make", DefLine: 12, Name: "inner", Line: 13},
		{Def: "inner", DefLine: 43, Name: "deep", Line: 44},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if got, _ := ReturnedFunctions(context.Background(), "python", []byte("def f():\n  def g(): pass\n  return g\n")); got != nil {
		t.Fatalf("python: want nothing, got %+v", got)
	}
}
