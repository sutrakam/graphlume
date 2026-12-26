package parse

import (
	"reflect"
	"strings"
	"testing"
	"time"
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

// Every macro's arguments are read, so a run of calls inside calls, of calls
// that never close and of type arguments that never close must cost what the
// text does.
func TestRustMacroCallsAreLinear(t *testing.T) {
	for name, src := range map[string]string{
		"nested":     strings.Repeat("f(", 300_000) + strings.Repeat(")", 300_000),
		"open":       strings.Repeat("f(\"a\", ", 200_000),
		"turbofish":  strings.Repeat("a::<", 300_000),
		"attributes": strings.Repeat("#[", 300_000),
	} {
		began := time.Now()
		calls := rustCallsIn([]byte(src), 0, len(src))
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("%s: %v for %d bytes", name, took, len(src))
		}
		if want := map[string]int{"nested": 300_000}[name]; len(calls) != want {
			t.Errorf("%s: %d calls, want %d", name, len(calls), want)
		}
	}
}
