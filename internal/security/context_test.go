package security

import (
	"math/rand"
	"strings"
	"testing"
)

// The forms that may stand anywhere on a line, and what may stand around them.
// A credential has to go whatever its neighbours are, so these are combined
// rather than listed case by case.
var (
	inlineForms = []struct {
		paths         []string
		before, after string
		enc           func(string) string
	}{
		{[]string{"a.sh", "a.yaml", "Dockerfile", "a.mk", ""}, "DB_PASSWORD=", "", nil},
		{[]string{"a.sh", "a.yaml", "Dockerfile", ""}, "DB_PASSWORD=", "", escaped('"')},
		{[]string{"a.sh", "Dockerfile"}, "DB_PASSWORD=", "", shellQuoted},
		{[]string{"a.sh", "a.yaml", "Dockerfile"}, "app --password ", "", nil},
		{[]string{"a.sh", "a.yaml", "Dockerfile"}, "app --password ", "", escaped('"')},
		{[]string{"a.sh", "Dockerfile"}, "app --password ", "", shellQuoted},
		{[]string{"a.sh", "a.yaml", "Dockerfile", "a.go", "a.py", "a.md", ""}, "curl -H \"Authorization: Bearer ", "\"", inside('"')},
		{[]string{"a.sh", "a.yaml", "Dockerfile", ""}, "curl -H 'Authorization: Basic ", "'", shellInside},
		{[]string{"a.sh", "a.go", "a.py", "a.md", ""}, "Authorization: Bearer ", "", nil},
		{[]string{"a.js", "a.json", "a.py", "a.rb", ""}, "{\"Authorization\": \"Bearer ", "\"}", inside('"')},
		{[]string{"a.js", "a.go", "a.py", "a.rb", "a.php", "a.json", ""}, "password = ", "", escaped('"')},
		{[]string{"a.js", "a.py", "a.rb", "a.php"}, "password: ", "", jsEscaped},
		{[]string{"a.json", "a.js", "a.go", ""}, "{\"password\":", "}", jsonQuoted},
		{[]string{"a.sql"}, "SET password = ", ";", doubled},
		{[]string{"a.ps1"}, "$password = ", "", windowsQuoted},
		{[]string{"a.ps1", "a.cmd"}, "app --password ", "", windowsQuoted},
		{[]string{"a.sh", "a.yaml", "Dockerfile", "a.mk", ""}, "${DB_PASSWORD:-", "}", nil},
		{[]string{"a.sh", "a.yaml", "Dockerfile", ""}, "${A:-${DB_PASSWORD:-", "}}", nil},
		{[]string{"a.sh", "a.yaml", ""}, "${DB_PASSWORD:-${A:-${B}}", "}", nil},
		{[]string{"a.sh", "a.yaml", ""}, "${A:-${B:-x} ${API_TOKEN=", "}}", nil},
		{[]string{"a.sql", "a.go", "a.sh", "a.md", ""}, "CREATE USER bob WITH PASSWORD '", "'", sqlInside},
		{[]string{"a.sql", "a.go", "a.sh", "a.md", ""}, "ALTER USER bob IDENTIFIED BY '", "'", sqlInside},
		{[]string{"a.sql"}, "ALTER USER bob IDENTIFIED WITH plug BY ", " REPLACE 'x1'", doubled},
		{[]string{"a.yaml", "a.go", "a.sh", "a.md", "a.json", ""}, "postgres://admin:", "@db.example/x", inURL},
		{[]string{"a.py", "a.rb", "a.js", "a.php"}, "d['password'] = ", "", jsEscaped},
	}

	linePrefixes = []string{
		"", "  ", "x ", "echo 'a b' ", "echo \"a b\" ", "echo \"it's\" ", "echo 'a\\' ", "echo \"a\\\\\" ", "echo \"C:\\\\dir\\\" ",
		"don't ", "echo `date` ", "A=\"$B\" ", "A=${B} ", "A=${B:-c} ", "A=${B:-${C}} ", "https://${HOST}/a ", "5\" ", "[\"a\", \"b\"] ",
		"echo '\"' ", "echo \"'\" ", "$(cat f) ", "f(\"a\", 'b') ", "token=$T ", "\"token\" ", "`code` ", "first line \\\n  ", "it's \"\n",
	}
	lineSuffixes = []string{
		"", " x", " https://${HOST}", " https://${HOST}/a?b=\"c\"", " \"$HOME\"", " '${A}'", " $(cat f)", " {{ .Values.a }}", " # don't",
		" \\\n  --verbose", " && echo $?", " | tee \"a b\"", " <%= a %>", " \"", " '", " `", ";", ",", ")", " + b", " %(name)s", "\n${A}\n",
	}
	// A whole command inside a string of another.
	lineWraps = []func(string) string{
		nil,
		func(s string) string { return "x \"" + inside('"')(s) + "\"" },
		func(s string) string { return "[\"sh\", \"-c\", \"" + inside('"')(s) + "\"]" },
		func(s string) string { return "x('" + inside('\'')(s) + "')" },
		func(s string) string { return "sh -c '" + shellInside(s) + "'" },
		func(s string) string { return "`" + s + "`" },
		func(s string) string { return "x \"sh -c \\\"" + inside('"')(inside('"')(s)) + "\\\"\"" },
	}
)

func shellInside(s string) string { return strings.ReplaceAll(s, "'", `'\''`) }

// windowsQuoted is a string in which a backslash stands for itself.
func windowsQuoted(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func plainSecret(r *rand.Rand) string {
	const chars = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ0123456789"
	b := []byte{chars[r.Intn(48)]}
	for n := 9 + r.Intn(20); len(b) < n; {
		b = append(b, chars[r.Intn(len(chars))])
	}
	return string(append(b, 'x', '7'))
}

// checkContext puts one secret in one form, with one thing before it, one
// after it and one around it.
func checkContext(t *testing.T, path string, form, prefix, suffix, wrap int, secret string) {
	t.Helper()
	f := inlineForms[form]
	written := secret
	if f.enc != nil {
		written = f.enc(secret)
	}
	around := func(s string) string { return linePrefixes[prefix] + f.before + s + f.after + lineSuffixes[suffix] }
	text := around(written)
	if w := lineWraps[wrap]; w != nil {
		text, written = w(text), w(written)
		written = written[strings.IndexByte(written, secret[0]):]
		written = written[:strings.LastIndex(written, "x7")+2]
	}
	if !strings.Contains(text, written) {
		return // the wrapping's own letters, by chance
	}
	got, _ := RedactFile(path, text+"\n")
	// What is around it has some of the same escapes.
	rest := strings.Replace(text, written, "\x00", 1)
	written = strings.ReplaceAll(written, oldPlaceholder, "\x00")
	for i := 0; i+6 <= len(written); i++ {
		if part := written[i : i+6]; strings.Contains(got, part) && !strings.Contains(rest, part) {
			t.Errorf("%s: %q of the value is visible\nin:  %.500q\nout: %.500q", path, part, text, got)
			break
		}
	}
	if a, b := strings.Count(text, "\n")+1, strings.Count(got, "\n"); a != b {
		t.Errorf("%s: line count changed from %d to %d", path, a, b)
	}
	if again, _ := RedactFile(path, got); again != got {
		t.Errorf("%s: a second pass changed\n%s\nto\n%s", path, got, again)
	}
}

// TestRedactHidesInContext tries every form with a spread of the neighbours it
// can have, more often for a value of letters and digits than for an awkward
// one. Set every to 1 for all of them, which takes minutes.
func TestRedactHidesInContext(t *testing.T) {
	const every = 17
	for i, f := range inlineForms {
		for _, path := range f.paths {
			t.Run(path+" "+f.before, func(t *testing.T) {
				r := rand.New(rand.NewSource(int64(i)))
				n := i + len(path)
				for w := range lineWraps {
					for p := range linePrefixes {
						for s := range lineSuffixes {
							if n++; n%every != 0 {
								continue
							}
							checkContext(t, path, i, p, s, w, plainSecret(r))
							if n%(3*every) == 0 {
								checkContext(t, path, i, p, s, w, aroundPlaceholder(plainSecret(r)))
							}
							if n%(5*every) == 0 {
								checkContext(t, path, i, p, s, w, awkwardSecret(r))
							}
							if t.Failed() {
								return
							}
						}
					}
				}
			})
		}
	}
}

const oldPlaceholder = "[REDACTED:aws-access-key]"

// aroundPlaceholder is the secret as older rules may have stored it, with a
// vendor's token redacted in the middle of it.
func aroundPlaceholder(secret string) string {
	n := len(secret) / 2
	return secret[:n] + "-" + oldPlaceholder + "-" + secret[n:]
}

func FuzzRedactContext(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(6), uint8(2), uint8(1), int64(1))
	f.Add(uint8(3), uint8(2), uint8(0), uint8(0), uint8(0), int64(3))
	f.Fuzz(func(t *testing.T, form, path, prefix, suffix, wrap uint8, seed int64) {
		i := int(form) % len(inlineForms)
		paths := inlineForms[i].paths
		secret := awkwardSecret(rand.New(rand.NewSource(seed)))
		if seed%3 == 0 {
			secret = aroundPlaceholder(plainSecret(rand.New(rand.NewSource(seed))))
		}
		checkContext(t, paths[int(path)%len(paths)], i, int(prefix)%len(linePrefixes), int(suffix)%len(lineSuffixes),
			int(wrap)%len(lineWraps), secret)
	})
}
