package parse

import (
	"strings"
	"testing"
)

// TestGoCompositeLiteralIsAConstruction: a Go value of a named type is built
// by a composite literal, `T{...}` or `pkg.T{...}`, which is recorded as a
// construction of T. A literal of an unnamed type (a slice, a map, an anonymous
// struct) names nothing.
func TestGoCompositeLiteralIsAConstruction(t *testing.T) {
	res := parse(t, "a.go", `package a

func M() {
	a := &Widget{N: 1}
	b := shop.Widget{}
	c := Box[int]{}
	d := []int{1}
	e := map[string]int{}
	f := struct{ X int }{1}
	g := []Widget{{N: 2}}
	_ = Widget(a)
}
`)
	var got []string
	for _, r := range refRows(res) {
		if strings.HasPrefix(r, "reference.call.new") {
			got = append(got, strings.SplitN(r, " args=", 2)[0])
		}
	}
	wantList(t, "constructions", got, []string{
		"reference.call.new Box recv=/bare",
		"reference.call.new Widget recv=/bare",
		"reference.call.new Widget recv=shop/name",
	})
}
