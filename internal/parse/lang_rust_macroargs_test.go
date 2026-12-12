package parse

import (
	"reflect"
	"testing"
)

func TestRustCallsInAMacroTokenTree(t *testing.T) {
	cases := []struct {
		args string
		want []string // receiver text before the name, then the name
	}{
		{`("{}", total(&xs))`, []string{"|total"}},
		{`(a.b.read(), 2)`, []string{"a.b.|read"}},
		{`(crate::m::Tally::start(1))`, []string{"crate::m::Tally::|start"}},
		{`(parse::<u32>(s))`, []string{"|parse"}},
		{`("total({})", r"f(x)", r#"g("y")"#, b"h(z)", 'k', x)`, nil},
		{`(make().read())`, []string{"|make", ").|read"}},
		{`(|c| c.get(), 'a, x) // later(y)`, []string{"c.|get"}},
		{`(if ok(x) { 1 } else { 2 })`, []string{"|ok"}},
		{`(vec!(one()), two ())`, []string{"|one", "|two"}},
	}
	for _, c := range cases {
		src := []byte(c.args)
		var got []string
		for _, call := range rustCallsIn(src, 0, len(src)) {
			got = append(got, string(src[call.start:call.nameStart])+"|"+string(src[call.nameStart:call.nameEnd]))
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.args, got, c.want)
		}
	}
}
