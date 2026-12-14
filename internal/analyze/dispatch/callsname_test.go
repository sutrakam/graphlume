package dispatch

import (
	"regexp"
	"testing"
)

// callsNameRegexp is callsName as it was written: the definition the byte
// scan must not drift from.
func callsNameRegexp(text, name string) bool {
	return regexp.MustCompile(`(^|[^\w$.])` + regexp.QuoteMeta(name) + `\s*\(`).MatchString(text)
}

// setterName is what useStateRe captures as a setter: the only names
// callsName is ever asked about.
var setterName = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)

func TestCallsNameMatchesTheRegexp(t *testing.T) {
	cases := []struct{ text, name string }{
		{"setCount(1)", "setCount"},
		{"  setCount (1)", "setCount"},
		{"x.setCount(1)", "setCount"},
		{"$setCount(1)", "setCount"},
		{"_setCount(1)", "setCount"},
		{"resetCount(1)", "setCount"},
		{"setCount\t\n\f\r (1)", "setCount"},
		{"setCount\v(1)", "setCount"},
		{"setCount", "setCount"},
		{"setCountX(1)", "setCount"},
		{"é setCount(1)", "setCount"},
		{"ésetCount(1)", "setCount"},
		{"\xffsetCount(1)", "setCount"},
		{"a.setCount = 1; setCount(2)", "setCount"},
		{"setsetCount(", "setCount"},
		{"onClick={() => setOpen(!open)}", "setOpen"},
		{"$set(1)", "$set"},
		{"a$set(1)", "$set"},
		{"", "setCount"},
	}
	for _, c := range cases {
		if got, want := callsName(c.text, c.name), callsNameRegexp(c.text, c.name); got != want {
			t.Errorf("callsName(%q, %q) = %v, the regexp says %v", c.text, c.name, got, want)
		}
	}
}

func FuzzCallsNameMatchesTheRegexp(f *testing.F) {
	f.Add("setCount(1)", "setCount")
	f.Add("x.setCount (1)", "setCount")
	f.Add("é$a(", "$a")
	f.Add("\xff$a\r(", "$a")
	f.Fuzz(func(t *testing.T, text, name string) {
		if !setterName.MatchString(name) {
			t.Skip()
		}
		if got, want := callsName(text, name), callsNameRegexp(text, name); got != want {
			t.Fatalf("callsName(%q, %q) = %v, the regexp says %v", text, name, got, want)
		}
	})
}

func BenchmarkCallsName(b *testing.B) {
	line := `      onClick={() => { setOpen(!open); track("toggle", count) }}`
	b.ReportAllocs()
	for b.Loop() {
		callsName(line, "setOpen")
		callsName(line, "setCount")
	}
}
