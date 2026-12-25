package security

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// hides fails when any six characters in a row of value are left in got.
func hides(t *testing.T, path, text, got, value string) {
	t.Helper()
	for i := 0; i+6 <= len(value); i++ {
		if strings.Contains(got, value[i:i+6]) {
			if len(text) > 600 {
				text, got = text[:300]+"...", got[:min(len(got), 600)]
			}
			t.Errorf("%s: %q of the value is visible\nin:  %s\nout: %s", path, value[i:i+6], text, got)
			return
		}
	}
}

// TestRedactReadsWholeValue: where a value could end in more than one place,
// all of it goes.
func TestRedactReadsWholeValue(t *testing.T) {
	long := strings.Repeat("Ab3dE6gH", 900)
	for _, tc := range []struct{ path, text, value string }{
		// YAML doubles a single quote and takes a backslash as itself.
		{"a.yaml", "kind: Secret\ndata:\n  foo: 'Fak3Zq''secondhalf1'\n", "secondhalf1"},
		{"a.yaml", "kind: Secret\ndata:\n  foo: 'Fak3 Zq\\'\n  bar: other1x\n", "other1x"},
		{"a.yaml", "- name: DB_PASSWORD\n  value: 'Fak3Zq''secondhalf1'\n", "secondhalf1"},
		{"a.yaml", "- name: DB_PASSWORD\n  value: \"Fak3Zq\" secondhalf1\n", "secondhalf1"},
		{"a.yaml", "password: 'Fak3Zq''secondhalf1'\n", "secondhalf1"},
		{"a.yaml", "password: 'two words\\' # note\n", "words\\"},
		{"a.yaml", "env: [{name: DB_PASSWORD, value: 'Fak3Zq''secondhalf1'}]\n", "secondhalf1"},
		{"a.yaml", "kind: Secret\ndata: {foo: 'firsthalf1''secondhalf1'}\n", "firsthalf1"},
		{"d.sh", "app --password 'Fak3Zq'\\''secondhalf1'\n", "secondhalf1"},
		{"d.sh", "app --password 'Fak3Zq'\"'\"'secondhalf1'\n", "secondhalf1"},
		// A '$' does not make a value a reference.
		{"a.yaml", "kind: Secret\nstringData:\n  foo: $tr0ng-Fak3Zq\n", "Fak3Zq"},
		{"a.yaml", "kind: Secret\nstringData:\n  foo: abcdef1${X}Fak3Zq9\n", "abcdef1"},
		{"a.yaml", "- name: DB_PASSWORD\n  value: Fak3Zq{{ .X }}\n", "Fak3Zq"},
		{"a.sh", "DB_PASSWORD=$tr0ng-Fak3Zq\n", "Fak3Zq"},
		{"a.go", "password := \"Fak3Zq${X}secondhalf1\"\n", "secondhalf1"},
		{"a.conf", "password $2y$10$Fak3ZqFak3ZqFak3Zq\n", "Fak3Zq"},
		{"d.sh", "app --password '$tr0ng-Fak3Zq'\n", "Fak3Zq"},
		// A continued properties value goes on whatever the next line holds.
		{"a.properties", "api.token=abc\\\nFak3Zq+/x==\n", "Fak3Zq+/x=="},
		{"a.properties", "api.token=abc\\\n  Fak3Zq:tail=9\\\n  more words1\n", "Fak3Zq:tail=9"},
		{"a.properties", "api.token=abc\\\n  Fak3Zq:tail=9\\\n  morewords1\n", "morewords1"},
		{"a.properties", "api.token=abc\\\n  [REDACTED:generic-token]Fak3Zq9\\\n  secondhalf1\n", "secondhalf1"},
		{"a.properties", "api.token=[REDACTED:generic-token]\nFak3ZqAbCd==\n", "Fak3ZqAbCd"},
		{"a.properties", "api.token=[REDACTED:generic-token]\n  Fak3Zq9\\\n  a=b:secondhalf1\n", "secondhalf1"},
		// A marker that is not one of ours hides nothing.
		{"a.sh", "DB_PASSWORD=[REDACTED:Fak3Zq9]\n", "Fak3Zq9"},
		{"a.dhall", "{ token = [REDACTED:Fak3Zq9] \"secondhalf1\" }\n", "Fak3Zq9"},
		{"a.yaml", "kind: Secret\ndata:\n  foo: [REDACTED:Fak3Zq9]\n", "Fak3Zq9"},
		// No closing quote, and values longer than any window.
		{"a.yaml", "password: \"two wordsFak3Zq\n", "wordsFak3Zq"},
		{"d.sh", "app --password \"two wordsFak3Zq\n", "wordsFak3Zq"},
		{"a.kdl", "password \"two wordsFak3Zq\n", "wordsFak3Zq"},
		{"tmux.conf", "setenv DB_PASSWORD 'two wordsFak3Zq\n", "wordsFak3Zq"},
		{"a.conf", "password 'two wordsFak3Zq\n", "wordsFak3Zq"},
		{"redis.conf", "requirepass \"two wordsFak3Zq\n", "wordsFak3Zq"},
		{"a.csv", "name,password\nbob,\"two,wordsFak3Zq\n", "wordsFak3Zq"},
		{"a.csv", "name,password\nbob,\"two\"wordsFak3Zq,x\n", "wordsFak3Zq"},
		{"d.sh", "app --password " + long + "\n", long},
		{"", "+ app --password " + long + "\n", long},
		{"a.http", "Authorization: Bearer " + long + "\n", long},
		{"", "> Authorization: Bearer " + long + "\n", long},
		{"a.xml", "<password>" + long + "</password>\n", long},
		{"a.xml", "<add key=\"ApiToken\"\nvalue=\"" + long + "\"/>\n", long},
		{"a.py", "getenv(\"DB_PASSWORD\", \"" + long + "\")\n", long},
		{"d.sh", "X=${DB_PASSWORD:-" + long + "}\n", long},
	} {
		got, _ := RedactFile(tc.path, tc.text)
		hides(t, tc.path, tc.text, got, tc.value)
		if a, b := strings.Count(tc.text, "\n"), strings.Count(got, "\n"); a != b {
			t.Errorf("%s: line count changed from %d to %d:\n%s", tc.path, a, b, got)
		}
		if again, _ := RedactFile(tc.path, got); again != got && len(got) < 600 {
			t.Errorf("%s: a second pass changed\n%s\nto\n%s", tc.path, got, again)
		}
	}
}

// TestRedactStopsAtTheValue: the rule for an uncertain end does not take the
// code after a value whose end is certain, or a value that only refers to one.
func TestRedactStopsAtTheValue(t *testing.T) {
	for _, tc := range []struct{ path, text string }{
		{"a.c", "printf(\"Password: \"); next(1);\n"},
		{"a.js", "log(\"token: \" + token.id1, other1);\n"},
		{"a.js", "const h = { Authorization: `Bearer ${token}`, other: 1 }\n"},
		{"a.js", "const token = `${prefix}`, other = 1\n"},
		{"a.sh", "echo \"--password \" \"$X\" other1\n"},
		{"a.sh", "DB_URL=\"postgres://$DB_USER:$DB_PASSWORD@$HOST/db1\"\n"},
		{"a.php", "$password = $this->config['password'];\n"},
		{"a.go", "msg := \"Password for \" + user + \": \"\n"},
		{"a.js", "const password = `user=${user} pass=${pass}`;\n"},
		{"a.yaml", "token_url: \"https://${HOST}/oauth/token\"\n"},
		{"a.go", "secretFormat := \"table {{.ID}}\\t{{.Name}}\\t{{.CreatedAt}}\"\n"},
		{"a.go", "// https://${BUCKET}/${KEY}?AWSAccessKeyId=${ID}&Expires=${TIME}&Signature=${SIGNATURE}\n"},
		{"a.go", "b.Run(\"Key=smallType/Elem=int32\", sizes)\n"},
		{"a.go", "f(withEnv(\"PWD=\"+dir, \"GOPROXY=off\"))\n"},
		{"a.go", "get(\"token=\" + q, `{\"id\":1,\"method\":\"ping\"}`, nil)\n"},
		{"a.go", "write(\"token=${API_TOKEN}\\n\" + rest)\n"},
		{"a.go", "\"src/Token.sol\": `// SPDX-License-Identifier: MIT\ncontract Token {}\n`,\n"},
		{"a.go", "// Runs `curl -H \"Authorization: Bearer …\"`.\n"},
		{"a.md", "A request with `?hub_token=` is answered by `login` (`session.go`): it sets\n"},
		{"a.md", "Top-level `secrets:` and `configs:` name the credentials a deployment\n"},
		{"a.php", "$token = $request->token;\n"},
		{"a.ps1", "$password = $env:DB_PASSWORD\n"},
		{"Makefile", "TOKEN := $(shell cat f1)\n"},
		{"a.yaml", "kind: Secret\nstringData:\n  foo: ${DB_PASSWORD}\n  bar: {{ .Values.bar | b64enc }}\n  baz: $BAZ\n"},
		{"a.yaml", "password: {{ .Values.password | quote }}\n"},
		{"a.properties", "api.token=[REDACTED:generic-token]\nname=visible1\n"},
		{"a.properties", "api.token=[REDACTED:generic-token]\nname visible1\n"},
		{"a.properties", "api.token=[REDACTED:generic-token]\n# note1\nother\n"},
		{"a.properties", "api.token=[REDACTED:generic-token]\\\\\nname=visible1\n"},
	} {
		if got, _ := RedactFile(tc.path, tc.text); got != tc.text {
			t.Errorf("%s changed\n%s\nto\n%s", tc.path, tc.text, got)
		}
	}
}

// valueForms are the ways a credential is written beside its name. enc writes
// a value as the format has it; nil is as it is, up to the line's end.
var valueForms = []struct {
	path, before, after string
	enc                 func(string) string
}{
	{"a.sh", "DB_PASSWORD=", "\nNAME=visible1\n", nil},
	{"a.sh", "DB_PASSWORD=", "\n", escaped('"')},
	{"a.sh", "DB_PASSWORD=", "\n", shellQuoted},
	{"a.yaml", "password: ", "\nname: visible1\n", nil},
	{"a.yaml", "password: ", " # note\n", doubled},
	{"a.yaml", "password: ", "\n", escaped('"')},
	{"a.yaml", "- name: DB_PASSWORD\n  value: ", "\n", nil},
	{"a.yaml", "- name: DB_PASSWORD\n  value: ", "\n", doubled},
	{"a.yaml", "- value: ", "\n  name: DB_PASSWORD\n", escaped('"')},
	{"a.yaml", "env: [{name: DB_PASSWORD, value: ", "}]\n", doubled},
	{"a.yaml", "kind: Secret\ndata:\n  foo: ", "\n", nil},
	{"a.yaml", "kind: Secret\ndata:\n  foo: ", "\n", doubled},
	{"a.yaml", "kind: Secret\ndata:\n  foo: ", "\n", escaped('"')},
	{"a.yaml", "kind: Secret\ndata:\n  foo: |\n    ", "\n", nil},
	{"", "kind: Secret\ndata:\n  foo: ", "\n", doubled},
	{"a.json", "{\"kind\":\"Secret\",\"data\":{\"foo\":", "}}\n", jsonQuoted},
	{"a.json", "{\"env\":[{\"name\":\"DB_PASSWORD\",\"value\":", "}]}\n", jsonQuoted},
	{"a.json", "{\"password\":", ",\"count\":7}\n", jsonQuoted},
	{"a.properties", "db.password=", "\nname=visible1\n", nil},
	{"a.properties", "db.password ", "\n", nil},
	{"a.properties", "db.password=abc\\\n  ", "\n", nil},
	{"a.ini", "password = ", "\n", nil},
	{"a.ini", "password ", "\n", nil},
	{"a.conf", "password ", ";\n", escaped('"')},
	{"redis.conf", "requirepass ", "\n", nil},
	{"redis.conf", "requirepass ", "\n", escaped('"')},
	{"redis.conf", "user bob on >", " ~* +@all\n", nil},
	{"tmux.conf", "setenv -g DB_PASSWORD ", "\n", nil},
	{"tmux.conf", "setenv -g DB_PASSWORD ", "\n", escaped('"')},
	{"Dockerfile", "ENV DB_PASSWORD ", "\n", nil},
	{"Dockerfile", "ENV DB_PASSWORD \\\n  ", "\n", nil},
	{"", "Step 1/2 : ENV DB_PASSWORD ", "\n", nil},
	{"d.sh", "app --password ", " --verbose\n", nil},
	{"d.sh", "app --password ", " --verbose\n", escaped('"')},
	{"d.sh", "app --password ", " --verbose\n", shellQuoted},
	{"", "+ app --password ", "\n", nil},
	{"d.sh", "curl -H \"Authorization: Bearer ", "\" http://x\n", inside('"')},
	{"a.http", "Authorization: Bearer ", "\n", nil},
	{"a.hurl", "[BasicAuth]\nbob: ", "\n", nil},
	{"x.mk", "DB_PASSWORD ?= ", "\n", nil},
	{"a.kdl", "password ", "\n", escaped('"')},
	{"a.gradle", "password ", "\n", jsEscaped},
	{"m.jsonnet", "{ password:: ", ", b: 1 }\n", jsEscaped},
	{"a.pkl", "password: String = ", "\n", escaped('"')},
	{"a.go", "token := os.Getenv(\"DB_PASSWORD\", ", ")\n", escaped('"')},
	{"a.go", "password := ", "\n", escaped('"')},
	{"a.js", "const password = ", ";\n", jsEscaped},
	{"a.sql", "SET password = ", ";\n", doubled},
	{"r.ron", "(password: Some(", "))\n", escaped('"')},
	{"a.xml", "<password>", "</password>\n", nil},
	{"a.xml", "<add key=\"ApiToken\" value=", "/>\n", xmlQuoted},
	{"a.xml", "<string name=\"api_token\">", "</string>\n", nil},
	{"l.robot", "*** Variables ***\n${PASSWORD}    ", "\n", nil},
	{"a.csv", "name,password\nbob,", ",x\n", csvQuoted},
	{"a.csv", "password,name\n", ",bob\n", nil},
}

func escaped(q byte) func(string) string {
	return func(s string) string { return string(q) + inside(q)(s) + string(q) }
}

func inside(q byte) func(string) string {
	return func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), string(q), `\`+string(q))
	}
}

func jsEscaped(s string) string   { return escaped('\'')(s) }
func doubled(s string) string     { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
func csvQuoted(s string) string   { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
func shellQuoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
func xmlQuoted(s string) string   { return `"` + strings.ReplaceAll(s, `"`, "&quot;") + `"` }
func jsonQuoted(s string) string  { b, _ := json.Marshal(s); return string(b) }

// awkwardSecret is a value made of the characters that end, escape or
// introduce values elsewhere. It starts with a letter: a bare value that
// starts with a quote is a quoted one, and one that is all of a `$name` is a
// reference.
func awkwardSecret(r *rand.Rand) string {
	const plain, awkward = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ0123456789", "\"'\\=:$#"
	n := 8 + r.Intn(40)
	if r.Intn(12) == 0 {
		n = 4000 + r.Intn(6000)
	}
	b := []byte{plain[r.Intn(48)]}
	for len(b) < n {
		if r.Intn(4) == 0 {
			b = append(b, awkward[r.Intn(len(awkward))])
		} else {
			b = append(b, plain[r.Intn(len(plain))])
		}
	}
	return string(append(b, 'x', '7'))
}

// TestRedactHidesAwkwardValues puts such values in every form.
func TestRedactHidesAwkwardValues(t *testing.T) {
	for i, f := range valueForms {
		t.Run(f.path+" "+f.before, func(t *testing.T) {
			r := rand.New(rand.NewSource(int64(i)))
			for n := 0; n < 200 && !t.Failed(); n++ {
				checkForm(t, f.path, f.before, f.after, f.enc, awkwardSecret(r))
			}
		})
	}
}

func checkForm(t *testing.T, path, before, after string, enc func(string) string, secret string) {
	t.Helper()
	written := secret
	if enc != nil {
		written = enc(secret)
	}
	text := before + written + after
	got, _ := RedactFile(path, text)
	// What surrounds the value may have some of its characters by chance.
	hides(t, path, text, got, written)
	if strings.Contains(after, "visible1") && !strings.Contains(got, "visible1") {
		t.Errorf("%s: the next entry went too:\n%s\nfrom\n%s", path, got, text)
	}
	if a, b := strings.Count(text, "\n"), strings.Count(got, "\n"); a != b {
		t.Errorf("%s: line count changed from %d to %d", path, a, b)
	}
}

func FuzzRedactValue(f *testing.F) {
	f.Add(uint8(0), "abc'def\"gh=1:2$x#7")
	f.Fuzz(func(t *testing.T, form uint8, secret string) {
		if len(secret) < 8 || !hasLetterAndDigit(secret) || strings.IndexFunc(secret, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("\"'\\=:$#", r))
		}) >= 0 {
			return
		}
		v := valueForms[int(form)%len(valueForms)]
		checkForm(t, v.path, v.before, v.after, v.enc, "a"+secret+"x7")
	})
}

// TestRedactFinishesAroundAPlaceholder: older rules knew the vendor's token in
// the middle of a value and not the form around it, so what they stored has a
// placeholder with the rest of the value on either side.
func TestRedactFinishesAroundAPlaceholder(t *testing.T) {
	for _, f := range valueForms {
		for _, tc := range [][2]string{{"hunter2-", "-tail9xy"}, {"", "-tail9xy"}, {"hunter2-", ""}} {
			enc := f.enc
			if enc == nil {
				enc = func(s string) string { return s }
			}
			text := f.before + enc(tc[0]+"[REDACTED:aws-access-key]"+tc[1]) + f.after
			got, _ := RedactFile(f.path, text)
			for _, part := range []string{"hunter2", "tail9"} {
				if strings.Contains(got, part) {
					t.Errorf("%s: %q is visible\nin:  %q\nout: %q", f.path, part, text, got)
				}
			}
			if again, _ := RedactFile(f.path, got); again != got {
				t.Errorf("%s: a second pass changed\n%q\nto\n%q", f.path, got, again)
			}
			if a, b := strings.Count(text, "\n"), strings.Count(got, "\n"); a != b {
				t.Errorf("%s: line count changed from %d to %d", f.path, a, b)
			}
		}
	}
}

// TestRedactTakesTheValueAroundAToken: a vendor's token recognised inside a
// longer credential does not leave the rest of it.
func TestRedactTakesTheValueAroundAToken(t *testing.T) {
	key := "AKIA" + "IOSFODNN7EXAMPLE"
	for _, f := range []string{
		"db.password hunter2-%s-tail9\n", "password=hunter2:%s@tail9\n", "password: \"hunter2-%s-tail9\"\n",
	} {
		text := strings.Replace(f, "%s", key, 1)
		for _, path := range []string{"a.properties", "a.txt"} {
			if path == "a.txt" && strings.HasPrefix(f, "db.") {
				continue
			}
			got, _ := RedactFile(path, text)
			if strings.Contains(got, "hunter2") || strings.Contains(got, "tail9") || strings.Contains(got, key) {
				t.Errorf("%s: %q gives %q", path, text, got)
			}
		}
	}
}
