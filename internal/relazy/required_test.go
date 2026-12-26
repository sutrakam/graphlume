package relazy

import (
	"math/rand"
	"reflect"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// TestRequiredLiterals: the literals read off a pattern, and the patterns that
// have none.
func TestRequiredLiterals(t *testing.T) {
	for expr, want := range map[string][]string{
		`New(\w+)Client\s*\(`:         {"Client"},
		`(\w+)\s*=\s*new\s+(\w+)Stub`: {"Stub"},
		`foo|barbaz`:                  {"foo", "barbaz"},
		`x(?:New|Not)y`:               {"ew", "ot"}, // the parser reads xN(?:ew|ot)y
		`x(?:New|Not)yes`:             {"yes"},
		`foo|\d+`:                     nil,
		`(?:foo)?\d`:                  nil,
		`(?:foo)*`:                    nil,
		`(?:foo)+\d`:                  {"foo"},
		`(?:foo){0,2}\d`:              nil,
		`(?:foo){1,2}\d`:              {"foo"},
		`(?i)Route\(`:                 {"route("},
		`(?i)task`:                    {"ta"}, // the long s and the Kelvin sign match s and k
		`(?i)kk`:                      nil,
		`(?i)É`:                       nil,
		`caf(?i)É`:                    {"caf"},
		`a|b|c`:                       nil, // a character class
		"ab\uFFFDcde":                 {"cde"},
		`[`:                           nil,
		`aa|bb|cc|dd|ee|ff|gg|hh|ii`:  nil,
		``:                            nil,
	} {
		var got []string
		for _, l := range requiredOf(expr).lits {
			got = append(got, l.text)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: literals %q, want %q", expr, got, want)
		}
	}
}

// TestSameAnswersAsRegexp holds every filtered method to the engine's answer,
// on texts built to match, nearly match and not match, in patterns of the
// shapes the extractors use and in ones that trip a careless literal.
func TestSameAnswersAsRegexp(t *testing.T) {
	exprs := []string{
		`([A-Za-z_][\w.]*)\s*(?::?=|:)\s*(?:\w+\.)?New(\w+)Client\s*\(`,
		`(\w+)\s*=\s*new\s+(?:[\w.]+\.)?(\w+)Client\s*\(`,
		`(?i)\b(select|insert\s+into|update|delete\s+from)\b\s*(\w*)`,
		`(?i)task`, `(?i)kiosk|ß`, `(?i:get)Path`, `(?i)caf\x{e9}`, `(?i)straße`,
		`(?:foo|bar)?baz`, `(?:foo|bar)+`, `(?:foo|)baz`, `foo|`, `(?s)a.*b\z`, `(?m)^import\s+(\w+)$`,
		`(?:ab){2,3}`, `(?:ab){0}c`, `\Qa.b\E`, `a\x{fffd}bc`, `é+\d`, `(a|ab)(c|bcd)(d*)`, `(?U)a+b`, `x*`, `^$`,
	}
	pieces := []string{
		"New", "Client", "(", ")", " = ", "new ", ":= ", "pb.", "user", "SELECT ", "insert  into ", "Delete From", "t",
		"taſk", "TAS\u212a", "task", "KIOSK", "ẞ", "GETPath", "getpath", "CAFÉ", "café", "strasse", "STRASSE", "Straße",
		"foo", "bar", "baz", "a", "b", "abab", "c", "a.b", "axb", "\xff", "a\xffbc", "a\uFFFDbc", "é1", "\n", "import x", "", "d",
	}
	rnd := rand.New(rand.NewSource(1)) //nolint:gosec // G404: a repeatable set of texts
	texts := append([]string{"", "users := pb.NewUserServiceClient(conn)", "var client = new Users.UserServiceClient(channel)"}, pieces...)
	for range 1500 {
		var b strings.Builder
		for range 1 + rnd.Intn(6) {
			b.WriteString(pieces[rnd.Intn(len(pieces))])
		}
		texts = append(texts, b.String())
	}
	for _, expr := range exprs {
		r, want := New(expr), regexp.MustCompile(expr)
		matched, skipped := 0, 0
		for _, s := range texts {
			sameAsRegexp(t, r, want, s)
			if want.MatchString(s) {
				matched++
			}
			if r.need.missingFrom(s) {
				skipped++
			}
		}
		if matched == 0 {
			t.Errorf("%q matched no text, so nothing was compared", expr)
		}
		if len(r.need.lits) > 0 && skipped == 0 {
			t.Errorf("%q: no text was ruled out", expr)
		}
	}
}

// sameAsRegexp calls every method that may skip the engine through reflection,
// so one added later is held to the engine's answer too.
func sameAsRegexp(t *testing.T, r *Regexp, want *regexp.Regexp, s string) {
	t.Helper()
	rv, wv := reflect.ValueOf(r), reflect.ValueOf(want)
	for i := range rv.NumMethod() {
		name := rv.Type().Method(i).Name
		w := wv.MethodByName(name)
		if !w.IsValid() || w.Type().NumIn() == 0 || name == "SubexpIndex" {
			continue
		}
		var args []reflect.Value
		for j := range w.Type().NumIn() {
			switch in := w.Type().In(j); {
			case in.Kind() == reflect.Int:
				args = append(args, reflect.ValueOf(-1))
			case in.Kind() == reflect.Func:
				args = append(args, reflect.ValueOf(strings.ToUpper))
			case j > 0:
				args = append(args, reflect.ValueOf("<$1>").Convert(in))
			default:
				args = append(args, reflect.ValueOf(s).Convert(in))
			}
		}
		got, exp := rv.MethodByName(name).Call(args)[0].Interface(), w.Call(args)[0].Interface()
		if !reflect.DeepEqual(got, exp) {
			t.Fatalf("%q.%s(%q) = %#v, want %#v", r, name, s, got, exp)
		}
	}
}

// TestFoldedLiteralsHaveOnlyASCIISpellings: a literal looked for in any ASCII
// case holds no letter Unicode also spells another way.
func TestFoldedLiteralsHaveOnlyASCIISpellings(t *testing.T) {
	for c := rune(0); c < 128; c++ {
		re, err := syntax.Parse(`(?i)`+regexp.QuoteMeta(string(c)), syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		ascii := true
		for f := unicode.SimpleFold(c); f != c; f = unicode.SimpleFold(f) {
			ascii = ascii && f < 128
		}
		if got := len(requiredIn(re).lits) > 0; got != ascii {
			t.Errorf("%q: a literal is derived: %v, want %v", c, got, ascii)
		}
	}
}
