package security

import (
	"strings"
	"testing"
	"time"
)

// statementForms are the places a value stands in away from its name: in an
// SQL statement, on the lines below, in a URL's own punctuation. bare says
// the format has no quotes there, so the value cannot hold any.
var statementForms = []struct {
	path, before, after string
	enc                 func(string) string
}{
	{"a.sql", "CREATE USER bob WITH PASSWORD ", ";\n", doubled},
	{"a.sql", "create role bob login\n  encrypted password ", ";\n", doubled},
	{"a.sql", "ALTER ROLE bob PASSWORD ", " VALID UNTIL 'infinity';\n", doubled},
	{"a.sql", "ALTER USER bob IDENTIFIED BY ", ";\n", doubled},
	{"a.sql", "CREATE USER 'bob'@'%' IDENTIFIED WITH 'caching_sha2_password' BY ", " REQUIRE SSL;\n", doubled},
	{"a.sql", "CREATE USER bob\n  IDENTIFIED WITH mysql_native_password\n  BY\n  ", ";\n", doubled},
	{"a.sql", "ALTER USER bob IDENTIFIED BY 'x1x1x1' REPLACE ", ";\n", doubled},
	{"a.sql", "SET PASSWORD FOR 'bob'@'%' = PASSWORD(", ");\n", doubled},
	{"a.sql", "SET PASSWORD FOR bob = ", ";\n", doubled},
	{"a.sql", "CREATE USER bob IDENTIFIED BY ", ";\n", windowsQuoted},
	{"a.go", "db.Exec(\"CREATE USER bob WITH PASSWORD '", "'\")\n", sqlInString},
	{"a.sh", "psql -c \"ALTER USER bob WITH ENCRYPTED PASSWORD '", "';\"\n", sqlInString},
	{"a.md", "    CREATE USER bob IDENTIFIED BY '", "';\n", sqlInside},
	{"", "mysql> ALTER USER bob IDENTIFIED BY '", "';\n", sqlInside},

	{"a.yaml", "db:\n  password: >-\n    ", "\n  port: 1\n", plain},
	{"a.yaml", "- password: |\n    ", "\n  port: 1\n", plain},
	{"a.yaml", "\"client_secret\": |2-\n\n   ", "\nport: 1\n", plain},
	{"a.yaml", "password: | # note\r\n  ", "\r\nport: 1\r\n", plain},
	{"a.md", "```yaml\npassword: |\n  ", "\n```\n", plain},
	{"", "password: |\n  ", "\nport: 1\n", plain},
	{"a.yaml", "password:\n  ", "\nport: 1\n", plain},
	{"a.yaml", "password:\n  ", "\nport: 1\n", escaped('"')},

	{"a.json", "{\n  \"client_secret\":\n    ", ",\n  \"port\": 1\n}\n", jsonQuoted},
	{"a.json", "{\"client_secret\":\r\n", "}\r\n", jsonQuoted},
	{"a.json", "{\"client_secret\"\n  : ", "}\n", jsonQuoted},
	{"", "{\n  \"client_secret\":\n    ", "\n}\n", jsonQuoted},
	{"a.js", "const apiToken =\n  ", ";\n", escaped('"')},
	{"a.js", "x({ clientSecret:\n    ", ", port: 1 })\n", escaped('\'')},

	{"a.yaml", "url: postgres://admin:", "@db.example/x\n", inURL},
	{"a.go", "dsn := \"postgres://admin:", "@db.example/x?user=a@b\"\n", inURL},
	{"a.py", "help=\"A proxy as scheme://[bob:", "@]proxy.example:1\"\n", inURL},
	{"a.md", "Use `amqp://:", "@db.example` here.\n", inURL},
	{"", "redis://admin:", "@10.0.0.1:6379/0\n", inURL},
}

// spacedForms hold a value of several words, whose end the format marks.
var spacedForms = []struct{ path, before, after string }{
	{"a.yaml", "password: ", "\nport: 1\n"},
	{"a.yaml", "- password: ", " # note\n"},
	{"a.yaml", "password: >-\n  ", "\nport: 1\n"},
	{"a.yaml", "password:\n  ", "\nport: 1\n"},
	{"a.ini", "password = ", "\nport = 1\n"},
	{"a.ini", "password: ", " ; note\n"},
	{"a.conf", "password=", "\n"},
	{"a.properties", "db.password = ", "\n"},
	{"a.xml", "<password>", "</password>\n"},
	{"a.xml", "<password><![CDATA[", "]]></password>\n"},
	{"a.xml", "<add key=\"ApiSecret\" value=\"", "\"/>\n"},
	{"a.xml", "<property name=\"password\">", "</property>\n"},
	{"a.xml", "<property name=\"password\" value=\"", "\"/>\n"},
	{"a.xml", "<key>Password</key>\n<string>", "</string>\n"},
	{"a.py", "d['password'] = '", "'\n"},
	{"a.rb", "d[\"password\"] = \"", "\"\n"},
	{"a.js", "d[ 'password' ] = '", "';\n"},
	{"a.java", "p.setProperty(\"db.password\", \"", "\");\n"},
	{"a.py", "os.environ.setdefault('DB_PASSWORD', '", "')\n"},
	{"a.json", "{\"client_secret\":\n  \"", "\"}\n"},
	{"a.sql", "CREATE USER bob WITH PASSWORD '", "';\n"},
}

func plain(s string) string { return s }

func sqlInside(s string) string   { return strings.ReplaceAll(s, "'", "''") }
func sqlInString(s string) string { return inside('"')(sqlInside(s)) }

// inURL is a password that was encoded no more than its surroundings need.
func inURL(s string) string {
	return strings.NewReplacer(`"`, "%22", "'", "%27", `\`, "%5C").Replace(s)
}

// The tests of the values beside a name, awkward ones and those an earlier
// version redacted in part, cover these too.
func init() { valueForms = append(valueForms, statementForms...) }

func checkWritten(t *testing.T, path, before, written, after string) {
	t.Helper()
	text := before + written + after
	got, _ := RedactFile(path, text)
	for i := 0; i+4 <= len(written); i++ {
		part := written[i : i+4]
		if strings.ContainsAny(part, " '\"\\") || strings.Contains(before+after, part) {
			continue
		}
		if strings.Contains(got, part) {
			t.Errorf("%s: %q of the value is visible\nin:  %q\nout: %q", path, part, text, got)
			break
		}
	}
	if a, b := strings.Count(text, "\n"), strings.Count(got, "\n"); a != b {
		t.Errorf("%s: line count changed from %d to %d: %q", path, a, b, got)
	}
	if again, _ := RedactFile(path, got); again != got {
		t.Errorf("%s: a second pass changed\n%q\nto\n%q", path, got, again)
	}
}

func TestRedactValuesAwayFromTheirName(t *testing.T) {
	values := []string{"Zq7hunter2Kx", "Zq7/hunter2+Kx==", "Zq7:hunter2@Kx", "hunter!!two", "Zq7#hunter2$Kx", "Zq7@b/cKx9"}
	for _, f := range statementForms {
		for _, v := range values {
			checkWritten(t, f.path, f.before, f.enc(v), f.after)
		}
	}
	for _, f := range spacedForms {
		for _, v := range []string{"Zq7 hunter2 Kx", "hunter2x Kx", "correct horse battery9 staple", "Zq7w Kx!9 pppp"} {
			checkWritten(t, f.path, f.before, v, f.after)
		}
	}
}

// TestRedactKeepsTextNearAName: labels, grammars, code that builds a statement
// and addresses stay as they are.
func TestRedactKeepsTextNearAName(t *testing.T) {
	for _, tc := range []struct{ path, text string }{
		{"a.sql", "-- password 'must be changed'\nALTER USER bob PASSWORD NULL;\nALTER USER bob IDENTIFIED BY RANDOM PASSWORD;\n"},
		{"a.sql", "CREATE USER bob WITH PASSWORD '$DB_PASSWORD';\nCREATE USER bob WITH PASSWORD :'pw';\n"},
		{"a.sql", "ALTER USER bob IDENTIFIED BY '&new_pw';\n"},
		{"a.go", "db.Exec(\"ALTER USER bob WITH PASSWORD '\" + pw + \"'\")\ndb.Exec(fmt.Sprintf(\"ALTER USER %s WITH PASSWORD '%s'\", u, p))\n"},
		{"a.py", "f\"ALTER USER bob IDENTIFIED BY '{settings.password}'\"\n"},
		{"a.rb", "\"ALTER USER bob IDENTIFIED BY '#{password}'\"\n"},
		{"a.g4", "| IDENTIFIED BY PASSWORD? STRING_LITERAL\n| IDENTIFIED BY 'auth_string'\n"},
		{"a.md", "`IDENTIFIED BY 'auth_string'` sets it; IDENTIFIED BY the owner.\nLog in with password 'as shown'.\n"},
		{"a.h", "** all columns identified by \"aOrderBy1\" and the user identified by 'nameID1'.\n"},
		{"a.py", "# {NULL IDENTIFIED BY id-hmacWithSHA256},\n"},
		{"a.rb", "[\"password\", \"host=h1x port=#{port} user=bob1x dbname=test1x\"]\n"},
		{"a.md", "CREATE USER name WITH PASSWORD 'password';\n"},

		{"a.yaml", "password: Enter your password\ntoken: The OAuth2 token to use with sha256\n"},
		{"a.yaml", "password: Must have at least 8 characters, or a 12-character passphrase\n"},
		{"a.yaml", "password: |\n  Enter your password,\n  then press return.\nnext1: visible1\n"},
		{"a.yaml", "secrets: |\n  \"npm_token=${{ secrets.NPM_TOKEN }}\"\n  id=npm,src=.npmrc1\n"},
		{"a.yaml", "password: |\n  {{ .Values.password }}\nnext1: visible1\n"},
		{"a.yaml", "password:\n  type: string1\n  minLength: 8\n"},
		{"a.yaml", "password:\n  - item1one\npassword:\nother1: x\n"},
		{"a.yaml", "token:\n  \"name1x\": value1x\n"},
		{"a.yaml", "password:\n  $ref: '#/components/schemas/Password1'\n"},

		{"a.json", "{\n  \"password\":\n    \"Password\",\n  \"token\":\n    \"Enter the token from your email\"\n}\n"},
		{"a.json", "{\n  \"password\":\n    {\"a1b2c3\": 1}\n}\n"},
		{"a.py", "if token:\n    \"visible1 text\"\n"},
		{"a.js", "const token =\n  await getToken1();\n"},

		{"a.md", "http://localhost:3000/a1@b https://host:${PORT}/x1@y http://h:%d/x1@y http://[::1]:80/a1@b\n"},
		{"a.md", "redis://h1:6379,redis://h2:6379/0 and mail bob1@x.example\n"},
		{"a.md", "https://medium.example:443/@user1/post docker://localhost:5000/img1@sha256:abc\n"},

		{"a.conf", "pw_line = host1 password_file=/run/x1 and more1\n"},
		{"a.ini", "password = ; none1 set\nport = 1\n"},
		{"a.xml", "<password>Enter your password</password>\n<string name=\"password\">Votre mot de passe</string>\n"},
		{"a.xml", "<add key=\"Password\" value=\"The password of the account\"/>\n"},
		{"a.py", "labels['password'] = 'Password'\nlabels['token'] = 'Enter the token'\nd['token'] = form['token1']\n"},
		{"a.java", "p.put(\"password\", \"Enter your password\");\n"},
	} {
		if got, _ := RedactFile(tc.path, tc.text); got != tc.text {
			t.Errorf("%s changed\n%q\nto\n%q", tc.path, tc.text, got)
		}
	}
	for _, text := range []string{"password = correct horse battery ; note1\n", "password = [REDACTED:generic-password] horse battery ; note1\n"} {
		if got, _ := RedactFile("a.ini", text); strings.Contains(got, "horse") || strings.Contains(got, "battery") || !strings.Contains(got, "note1") {
			t.Errorf("%q gives %q", text, got)
		}
	}
	got, _ := RedactFile("a.go", "\"https://u:Zq7hunter2@npm.example/@scope1/pkg1@v1.2\"\n")
	if want := "\"https://u:[REDACTED:connection-string]@npm.example/@scope1/pkg1@v1.2\"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// linePieces are what the lines around a name are made of.
var linePieces = []string{"password:", "- token: |", "\"secret\":", "\n", "\r\n", "  ", "\t", "#", "# note1", "value1x", "\"", "' '", " ", "=", "WITH PASSWORD ", "IDENTIFIED BY ", "://u:", "@", ":",
	"password: >-", "password", "--password ", "SET PASSWORD FOR b = ", "d['token'] = ", "Zq7 hunter2 Kx", "[REDACTED:generic-password]", "/", "\\"}

var pieceFiles = []string{"a.yaml", "a.json", "a.ini", "a.sql", "a.properties", "a.md", "a.xml", "a.sh", ""}

// FuzzRedactPieces builds a file of them, each byte one.
func FuzzRedactPieces(f *testing.F) {
	f.Add(uint8(0), []byte{0, 3, 5, 7})
	f.Add(uint8(0), []byte{0, 3, 5, 8, 3, 5, 9})
	f.Fuzz(func(t *testing.T, file uint8, picks []byte) {
		var b strings.Builder
		for _, p := range picks[:min(len(picks), 64)] {
			b.WriteString(linePieces[int(p)%len(linePieces)])
		}
		path, text := pieceFiles[int(file)%len(pieceFiles)], b.String()
		got, _ := RedactFile(path, text)
		if strings.Count(got, "\n") != strings.Count(text, "\n") {
			t.Errorf("%s: the line count of %q changed: %q", path, text, got)
		}
		if again, _ := RedactFile(path, got); again != got {
			t.Errorf("%s: a second pass over %q changed\n%q\nto\n%q", path, text, got, again)
		}
	})
}

// TestRedactReadsNothingUnderAName: a name with a comment, blanks or nothing
// below it. Every way to put the pieces together is read without a fault, and
// a second pass changes nothing.
func TestRedactReadsNothingUnderAName(t *testing.T) {
	try := func(text string) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%q: %v", text, r)
			}
		}()
		for _, path := range pieceFiles {
			got, _ := RedactFile(path, text)
			if again, _ := RedactFile(path, got); again != got {
				t.Errorf("%s: a second pass over %q changed %q to %q", path, text, got, again)
			}
		}
	}
	for _, a := range linePieces[:19] {
		for _, b := range linePieces[:19] {
			for _, c := range linePieces[:19] {
				try(a + b + c)
				try("password:\n  " + a + b + c)
			}
		}
	}
	try("password:\n  # comment\n")
	got, _ := RedactFile("a.yaml", "password:\n  # comment\n  Zq7hunter2Kx\n")
	if want := "password:\n  # comment\n  [REDACTED:generic-password]\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestRedactReadsALongLineOnce: four times the text takes about four times the
// processor time, whatever one line of it is made of.
func TestRedactReadsALongLineOnce(t *testing.T) {
	cost := func(path, text string) time.Duration {
		best := time.Hour
		for range 5 {
			start := cpuTime(t)
			_, _ = RedactFile(path, text)
			best = min(best, cpuTime(t)-start)
		}
		return best
	}
	for _, tc := range []struct{ path, unit string }{
		{"a.yaml", "a: b: c: "}, {"a.yaml", "password: x "}, {"a.yaml", "token: a1 b: "}, {"a.ini", "password: a1 "}, {"a.ini", "token = b "},
		{"a.yaml", "password: |  x "}, {"a.json", "\"password\" : "}, {"a.json", "\"token\", \"a b\" "}, {"a.py", "d['token'] = x "},
		{"a.md", "@a"}, {"a.md", "://u:p/@a"}, {"a.md", "://u:p?"}, {"a.sql", "WITH PASSWORD '"}, {"a.sql", "IDENTIFIED BY "}, {"a.sql", "SET PASSWORD FOR b "},
		{"a.yaml", "password: |\n  "}, {"a.yaml", "password:\n"}, {"a.yaml", "password: |\n   "}, {"a.ini", "password = [REDACTED:generic-password] x "},
	} {
		const n = 2000
		prefix := ""
		if tc.unit == "@a" {
			prefix = "://u:p/x"
		}
		small, large := cost(tc.path, prefix+strings.Repeat(tc.unit, n)), cost(tc.path, prefix+strings.Repeat(tc.unit, 4*n))
		// Linear is 4 times, quadratic 16.
		if large > 10*max(small, time.Millisecond) {
			t.Errorf("%s: %q took %s, and 4 times as much of it %s", tc.path, tc.unit, small, large)
		}
	}
}
