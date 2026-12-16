package parse

import (
	"fmt"
	"strings"
	"testing"
)

// `new pkg.Type[T](x)` constructs Type, as `new pkg.Type(x)` and `new Type[T](x)` do.
func TestScalaNewOfAQualifiedGenericType(t *testing.T) {
	res := parse(t, "A.scala", `object A {
  val a = new scopt.OptionParser[Unit]("x") { head("y") }
  val b = new scopt.OptionParser("x")
  val c = new OptionParser[Unit]("x")
}
`)
	var got []string
	for _, r := range res.References {
		if r.Name == "OptionParser" {
			got = append(got, fmt.Sprintf("%d %s %s %s", r.Range.Start.Line, r.Name, r.Kind, strings.TrimSpace(r.Receiver)))
		}
	}
	wantList(t, "calls", got, []string{
		"2 OptionParser reference.call.new scopt",
		"3 OptionParser reference.call.new scopt",
		"4 OptionParser reference.call.new ",
	})
}
