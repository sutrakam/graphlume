package security

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// fake is the n-th made-up credential of a fixture: short, so no vendor
// pattern and no length rule finds it on its own, and built here so that no
// file of this repository holds anything that reads like a credential.
func fake(n int) string { return fmt.Sprintf("Fak3%s%d", "Zq", n) }

// fill replaces @1, @2, ... in a fixture with fake values.
func fill(text string) (string, []string) {
	var vals []string
	for n := 1; strings.Contains(text, fmt.Sprintf("@%d", n)); n++ {
		text = strings.ReplaceAll(text, fmt.Sprintf("@%d", n), fake(n))
		vals = append(vals, fake(n))
	}
	return text, vals
}

// TestRedactFileForms: a credential is redacted however the file's format
// writes it, the names around it stay, and the text keeps its lines.
func TestRedactFileForms(t *testing.T) {
	for _, tc := range []struct {
		name, path, text string
		keep             []string
	}{
		{"http headers", "a.http", "GET https://e.com/a\nAuthorization: Bearer @1\nX-Api-Key: @2\n\n@password = @3\n", []string{"Authorization: Bearer ", "X-Api-Key"}},
		{"http basic pair", "a.http", "GET https://e.com/a\nAuthorization: Basic bob @1\n", []string{"Authorization: Basic "}},
		{"hurl", "l.hurl", "POST https://e.com/a\nAuthorization: Bearer @1\n[BasicAuth]\nbob: @2\n[FormParams]\npassword: @3\nname: visible1\nHTTP 200\n", []string{"bob: ", "name: visible1"}},
		{"hurl basic then request", "l.hurl", "GET https://e.com/a\n[BasicAuth]\nbob: @1\nHTTP 200\n\nGET https://e.com/b\nAccept: text1\n", []string{"https://e.com/b", "Accept: text1"}},
		{"shell header", "d.sh", "curl -H 'Authorization: Bearer @1' http://x\ncurl -H \"authorization: basic @2\" http://x\n", []string{"http://x"}},
		{"header in code", "c.ts", "const h = { 'Authorization': 'Bearer @1' }\n", []string{"const h"}},
		{"nginx header", "n.conf", "proxy_set_header Authorization \"Basic @1\";\n", []string{"proxy_set_header"}},
		{"dockerfile", "docker/Dockerfile", "FROM alpine\nENV DB_PASSWORD @1\nENV API_TOKEN \"@2\"\nENV A=1 API_KEY=@3\nRUN curl -H 'Authorization: Bearer @4' http://x\nRUN app --password @5 --verbose\n", []string{"ENV DB_PASSWORD ", "ENV API_TOKEN ", "--verbose"}},
		{"dockerfile continuation", "Dockerfile.dev", "ENV DB_PASSWORD \\\n  @1\nENV LANG C.UTF-8\n", []string{"ENV LANG C.UTF-8"}},
		{"xml", "s.xml", "<settings><server>\n<username>bobby</username>\n<password>@1</password>\n<password>\n  @2\n</password>\n<ns:token><![CDATA[@3]]></ns:token>\n</server></settings>\n", []string{"<username>bobby</username>", "</password>"}},
		{"android strings", "res/values/strings.xml", "<resources>\n<string name=\"api_token\">@1</string>\n<string name=\"password\">Passwort</string>\n<string name=\"password_hint\">Kennwort1</string>\n</resources>\n", []string{"Passwort", "Kennwort1"}},
		{"xml attributes", "Web.config", "<add key=\"ApiToken\" value=\"@1\"/>\n<add\n  value='@2'\n  key='DbPassword' />\n<add key=\"Theme\" value=\"dark1\"/>\n", []string{"dark1", "DbPassword"}},
		{"xml pairs", "core-site.xml", "<property><name>db.password</name>\n<value>@1</value></property>\n<property name=\"password\"><value>@2</value></property>\n<property><name>size</name><value>visible1</value></property>\n", []string{"visible1"}},
		{"plist", "i.plist", "<dict><key>Password</key><string>@1</string><key>Name</key><string>visible1</string></dict>\n", []string{"visible1"}},
		{"tmux", "tmux.conf", "set-environment -g API_TOKEN @1\nsetenv -g DB_PASSWORD \"@2\"\nset -g mouse on\n", []string{"API_TOKEN", "set -g mouse on"}},
		{"redis", "redis.conf", "requirepass @1\nmasterauth @2\n# requirepass @3\nuser alice on >@4 ~* +@all\nmaxmemory 100mb\n", []string{"requirepass ", "user alice on >", "~* +@all", "maxmemory 100mb"}},
		{"sentinel", "sentinel.conf", "sentinel auth-pass mymaster @1\n", []string{"mymaster"}},
		{"redis flag", "compose.yaml", "services:\n  r:\n    command: redis-server --requirepass @1\n", []string{"--requirepass "}},
		{"properties", "a.properties", "db.password=@1\ndb.password @2\ndb.password : @3\napi.token=abc\\\n  @4\napi.token=\\\n    @5\nname=visible1\n", []string{"db.password ", "name=visible1"}},
		{"ini", "a.ini", "[db]\npassword = @1\npassword @2\npassword \"@3\" ; main\nuser bob12\n", []string{"; main", "user bob12"}},
		{"kdl", "z.kdl", "db {\n  password \"@1\"\n  token=\"@2\"\n}\nauth { password \"@3\"; user \"bob12\"; }\n", []string{"bob12", "password "}},
		{"gradle", "build.gradle", "credentials { username 'bob12'; password '@1' }\n", []string{"bob12"}},
		{"flags", "x.desktop", "[Desktop Entry]\nExec=app --password @1 --token=@2 --name bob12\n", []string{"--name bob12"}},
		{"flags in prose", "README.md", "Run `app --token @1`, then stop.\n", []string{"`, then stop."}},
		{"make", "x.mk", "API_TOKEN ?= @1\nexport DB_PASSWORD ?= @2\nDB_PASSWORD := @3\nDB_PASSWORD += @4\nDB_PASSWORD ::= @5\n", []string{"API_TOKEN ?= ", "export DB_PASSWORD"}},
		{"jsonnet", "m.jsonnet", "{\n password:: '@1',\n password: '@2',\n token+: '@3',\n token+:: '@4',\n}\n", []string{"password:: '", "token+: '"}},
		{"pkl", "a.pkl", "password: String = \"@1\"\ntoken = \"@2\"\n", []string{"password: String = "}},
		{"typed", "a.ts", "let password: string = '@1';\nfunction f(token: string | null = '@2') {}\n", []string{"token: string | null = "}},
		{"typed go", "a.go", "var password string = \"@1\"\nconst token string = \"@2\"\n", []string{"var password string = "}},
		{"typed rust", "a.rs", "const TOKEN: &'static str = \"@1\";\nlet password: Option<String> = Some(\"@2\".to_string());\n", []string{"&'static str"}},
		{"nickel", "n.ncl", "{ password | String = \"@1\", token = \"@2\" }\n", []string{"password | String = "}},
		{"dhall and ron", "d.dhall", "{ password = \"@1\" , token = Some \"@2\" }\n(password: \"@3\", token: Some(\"@4\"))\n", []string{"token = Some \"", "token: Some(\""}},
		{"robot", "l.robot", "*** Variables ***\n${PASSWORD}    @1\n${TOKEN}=    @2\n${NAME}    bob12\n*** Test Cases ***\nLogin\n    ${password}=    Get Password    main1\n    ${token}=    Set Variable    @3\n    VAR    ${db password}    @4\n", []string{"bob12", "Get Password    main1"}},
		{"csv", "u.csv", "user,password,note\nbob12,@1,x1\n\"a,b\",\"@2\",y\r\nc,,z\nd,\"@3\"\n", []string{"bob12", "x1", "\"a,b\""}},
		{"tsv", "u.tsv", "id\tapi_key\n7\t@1\n", nil},
		{"k8s pair", "d.yaml", "kind: Deployment\nspec:\n  env:\n  - name: DB_PASSWORD\n    value: @1\n  - value: \"@2\"\n    name: API_TOKEN\n  - name: HOST\n    value: visible1\n  - {name: DB_PASSWORD, value: @3}\n  - name: DB_PASSWORD\n    value: |\n      @4\n", []string{"value: visible1", "name: API_TOKEN"}},
		{"k8s pair json", "d.json", "{\"env\":[{\"name\":\"DB_PASSWORD\",\"value\":\"@1\"},{\n\"value\": \"@2\",\n\"name\": \"API_TOKEN\"},{\"name\":\"HOST\",\"value\":\"visible1\"}]}\n", []string{"visible1", "API_TOKEN"}},
		{"cloudformation", "p.json", "[{\"ParameterKey\": \"DBPassword\", \"ParameterValue\": \"@1\"}]", []string{"DBPassword"}},
		{"k8s secret", "s.yaml", "apiVersion: v1\nkind: Secret\nmetadata: {name: main1}\nstringData:\n  password: @1\n  other: @2\n  multi: |\n    line @3\n    # @4\n\n  quoted: \"@5\" # why\ndata:\n  foo: @6\ntype: Opaque\n---\nkind: ConfigMap\ndata:\n  foo: visible1\n", []string{"name: main1", "type: Opaque", "foo: visible1", "multi: |", "# why"}},
		{"k8s secret data first", "s.yml", "data:\n  a: @1\n  b: \"x\"\nkind: Secret\n", []string{"kind: Secret"}},
		{"k8s secret in list", "l.yaml", "items:\n- apiVersion: v1\n  data:\n    foo: @1\n  kind: Secret\n- kind: ConfigMap\n  data:\n    foo: visible1\n", []string{"foo: visible1"}},
		{"k8s secret flow", "f.yaml", "kind: Secret\ndata: {foo: @1, bar: \"@2\"}\n", []string{"foo: "}},
		{"k8s secret json", "s.json", "{\"kind\":\"Secret\",\"metadata\":{\"name\":\"main1\"},\"data\":{\"foo\":\"@1\",\"bar\":\"@2\"}}", []string{"main1"}},
		{"k8s secret json list", "s.json", "{\"items\":[{\"data\":{\"foo\":\"@1\"},\"kind\":\"Secret\"},{\"kind\":\"ConfigMap\",\"data\":{\"foo\":\"visible1\"}}]}", []string{"visible1"}},
		{"windows line ends", "w.yaml", "- name: DB_PASSWORD\r\n  value: @1\r\n", []string{"\r\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, vals := fill(tc.text)
			got, findings := RedactFile(tc.path, text)
			for _, v := range vals {
				if strings.Contains(got, v) {
					t.Errorf("%s is still visible in:\n%s", v, got)
				}
			}
			for _, k := range tc.keep {
				if !strings.Contains(got, k) {
					t.Errorf("%q should have stayed visible in:\n%s", k, got)
				}
			}
			if a, b := strings.Count(text, "\n"), strings.Count(got, "\n"); a != b {
				t.Errorf("line count changed from %d to %d:\n%s", a, b, got)
			}
			again, more := RedactFile(tc.path, got)
			if again != got || len(more) != 0 {
				t.Errorf("a second pass changed the text:\n%s\nto:\n%s", got, again)
			}
			for _, f := range findings {
				if strings.Contains(f.String(), "Zq") {
					t.Errorf("a finding quotes the value: %s", f)
				}
			}
		})
	}
}

// TestRedactOutputForms: the forms that are unmistakable are read in text
// with no path too, which is how a command's output and an excerpt arrive.
func TestRedactOutputForms(t *testing.T) {
	for name, in := range map[string]string{
		"secret":      "apiVersion: v1\nkind: Secret\ndata:\n  foo: @1\n",
		"secret json": "{\n  \"kind\": \"Secret\",\n  \"data\": {\n    \"foo\": \"@1\"\n  }\n}\n",
		"secret last": "{\n  \"data\": {\n    \"foo\": \"@1\"\n  },\n  \"kind\": \"Secret\"\n}\n",
		"pair":        "    env:\n    - name: DB_PASSWORD\n      value: @1\n",
		"xml":         "<server>\n<password>@1</password>\n<add key=\"ApiToken\" value=\"@2\"/></server>",
		"build log":   "Step 3/9 : ENV DB_PASSWORD @1\n#7 [2/5] ENV API_TOKEN @2\n",
		"redis":       "port 6379\nrequirepass @1\n",
		"header":      "> Authorization: Bearer @1\n",
		"flag":        "+ app --password @1\n",
		"typed":       "password: String = \"@1\"\n",
	} {
		text, vals := fill(in)
		got, _ := Redact(text)
		for _, v := range vals {
			if strings.Contains(got, v) {
				t.Errorf("%s: %s is still visible in:\n%s", name, v, got)
			}
		}
	}
}

// TestRedactLeavesCodeAlone: text that names a credential and holds none is
// not touched, in the format it is written in and with no format known.
func TestRedactLeavesCodeAlone(t *testing.T) {
	for path, lines := range map[string][]string{
		"a.go": {
			"func token(x string) string", "if password == other {", "if password != confirm {", "token = getToken()",
			"for token := range tokens {", "password string", "token += chunk", "case password: name = \"field1\"",
			"var tokenLimit int = 4096", "func TestPasswordIsRequired(t *testing.T) {",
		},
		"a.ts": {
			"password: String", "password: string;", "token?: string", "<Password>{password}</Password>",
			"{ name: 'password', value: form.password }", "headers.Authorization = `Bearer ${token}`",
			"'Authorization': 'Bearer ' + token", "it('rejects a wrong password', () => {",
		},
		"a.cpp":      {"password::Hasher hasher;", "auto t = token::parse(input);"},
		"a.css":      {".password:hover {", ".password:focus,", "input[type=password] { color: red; }", ".token { color: #ff0011; }"},
		"ci.yml":     {"password: ${{ secrets.X }}", "token: ${{ github.token }}", "- run: app --token \"$API_TOKEN\"", "- run: app --password-file path/to1", "name: Reset password"},
		"d.sh":       {"app --password \"$DB_PASSWORD\"", "app --password-file path/to1", "app --token-ttl 3600s", "docker build --secret id=npm1,src=.npmrc .", "test -z \"$GITHUB_TOKEN\" || header=\"field1 $GITHUB_TOKEN\"", "\"--token=[Token]:secret: \" \\\n\"next\"", "# --password is the login password", "curl -H \"Authorization: Bearer $TOKEN\"", "echo \"  --token TOKEN\""},
		"Dockerfile": {"ENV TOKEN_LIMIT 4096", "ENV DB_PASSWORD $DB_PASSWORD", "ENV DB_PASSWORD ${DB_PASSWORD}", "ENV PATH /usr/local/bin:$PATH", "ENV PASSWORD_FILE /run/secrets/db1"},
		"a.md":       {"the password is required", "Pass --password to log in", "Use --token <token> or --password PASSWORD.", "Send `Authorization: Bearer <token>`.", "Basic authentication with a token"},
		"p.yaml": {
			"- name: DB_PASSWORD\n  valueFrom:\n    secretKeyRef:\n      name: db1\n      key: password", "- name: DB_PASSWORD\n  value: $(OTHER1)",
			"- name: DB_PASSWORD\n  value: {{ .Values.password1 }}", "- name: MAX_TOKENS\n  value: \"4096\"", "- name: TOKEN_URL\n  value: https://e.com/token1",
			"- name: DB_PASSWORD\n- name: OTHER\n  value: visible1", "kind: ExternalSecret\ndata:\n  foo: visible1", "kind: Secret\ndata:\n  foo: {{ .Values.x | b64enc }}",
			"kind: SecretList\nitems: []", "kind: Secret\nmetadata:\n  name: visible1",
		},
		"s.xml":        {"<password>${db.password}</password>", "<label for=\"password\">Password1 please</label>", "<string name=\"password\">Contraseña</string>", "<xs:element name=\"password\" type=\"xs:string\"/>", "<property name=\"passwordEncoder\" ref=\"encoder1\"/>", "<token>Token</token>", "<AuthTokenLastModifiedDate>2000-01-01T00:00:00Z</AuthTokenLastModifiedDate>", "<SecretArn>arn1:x</SecretArn>", "<AuthTokenStatus>SETTING</AuthTokenStatus>", "<AuthToken>__AuthToken1__</AuthToken>"},
		"a.ini":        {"password_encryption scram-sha-256", "PasswordAuthentication yes", "; password is asked for", "password_file /etc/db/pass1", "ServerTokens Full", "SSLPassPhraseDialog builtin", "token_style plain"},
		"m.properties": {"password.required Enter1 a password", "password=${DB_PASSWORD}", "# password hunter22", "token.limit 4096"},
		"l.robot":      {"*** Test Cases ***\nLogin\n    ${password}=    Get Password    main1\n    Input Password    id1    ${PASSWORD}", "*** Variables ***\n${TOKEN}    %{API_TOKEN}"},
		"c.csv":        {"word,token,count\n1,running,42\n2,jumps,7", "id,password_changed_at\n1,2024-01-02", "id,max_tokens\n1,409600"},
		"z.kdl":        {"password-file \"path1\"", "node password=true", "// password \"hunter22\""},
		"a.http":       {"Authorization: Bearer {{token}}", "GET https://e.com/token1"},
		"d.json":       {"{\"name\":\"password\",\"type\":\"string\"}", "{\"name\":\"token\",\"value\":\"{{token1}}\"}", "{\"kind\":\"ConfigMap\",\"data\":{\"foo\":\"visible1\"}}"},
		"x.mk":         {"API_TOKEN ?= $(shell get-token)", "TOKEN_FILE ?= path1"},
	} {
		for _, in := range lines {
			if got, _ := RedactFile(path, in); got != in {
				t.Errorf("%s: %q became %q", path, in, got)
			}
			if path == "c.csv" || path == "a.css" {
				continue
			}
			if got, _ := Redact(in); got != in {
				t.Errorf("no path: %q became %q", in, got)
			}
		}
	}
}

// TestRedactFinishesOlderRedaction: text stored under earlier rules may hold
// a placeholder that took only the first part of a value, and with it what
// showed that the rest is one.
func TestRedactFinishesOlderRedaction(t *testing.T) {
	for _, tc := range []struct{ path, text, want string }{
		{"d.dhall", "{ token = [REDACTED:generic-token] \"@1\" }\n", "{ token = [REDACTED:generic-token] \"[REDACTED:generic-token]\" }\n"},
		{"r.ron", "token: [REDACTED:generic-token] '@1'\n", "token: [REDACTED:generic-token] '[REDACTED:generic-token]'\n"},
		{"a.properties", "api.token=[REDACTED:generic-token]\n  @1\\\n  @2\nname=visible1\n",
			"api.token=[REDACTED:generic-token]\n  [REDACTED:generic-token]\\\n  [REDACTED:generic-token]\nname=visible1\n"},
		{"a.properties", "api.token=[REDACTED:generic-token]\n  name=visible1\n", "api.token=[REDACTED:generic-token]\n  name=visible1\n"},
		{"d.sh", "DB_PASSWORD=[REDACTED:generic-password] \"$BIN\" \"/usr/bin/app1\"\n", "DB_PASSWORD=[REDACTED:generic-password] \"$BIN\" \"/usr/bin/app1\"\n"},
		{"a.md", "It reads [REDACTED:generic-token] \"visible1\" there.\n", "It reads [REDACTED:generic-token] \"visible1\" there.\n"},
	} {
		text, _ := fill(tc.text)
		got, _ := RedactFile(tc.path, text)
		if got != tc.want {
			t.Errorf("%s:\n%s\ngot\n%s\nwant\n%s", tc.path, text, got, tc.want)
		}
		if again, _ := RedactFile(tc.path, got); again != got {
			t.Errorf("a second pass changed\n%s\nto\n%s", got, again)
		}
	}
}

// TestRedactedOverlapIsWhole: two rules that see different ends of one value
// leave none of it.
func TestRedactedOverlapIsWhole(t *testing.T) {
	key := "AKIA" + strings.Repeat("Q7", 8)
	got, _ := RedactFile("a.properties", "db.password "+key+"-"+fake(1)+"\n")
	if strings.Contains(got, fake(1)) || strings.Contains(got, key) {
		t.Fatalf("part of the value is visible: %s", got)
	}
}

// TestRedactFormsAreLinear: input built to make a scanner look back or ahead
// from every byte is read in time that grows with its length.
func TestRedactFormsAreLinear(t *testing.T) {
	const n = 1 << 18
	for name, c := range map[string]struct{ path, unit string }{
		"flags on a line":   {"", "--password a "},
		"headers on a line": {"", "authorization "},
		"open quotes":       {"d.sh", "--password \"a --password 'b "},
		"nested quotes":     {"a.go", "password: \"a password: 'b "},
		"yaml quotes":       {"a.yaml", "password: 'a''"},
		"header in quotes":  {"d.sh", "authorization: bearer \"none "},
		"unclosed tags":     {"a.xml", "<a b=\"<c d='"},
		"tags":              {"a.xml", "<a b=c "},
		"closing tags":      {"a.xml", "</password"},
		"cdata":             {"a.xml", "<password>]]></password>"},
		"references":        {"d.sh", "password=${a "},
		"joined lines":      {"a.properties", "password=a\\\n[REDACTED:generic-token]\\\n"},
		"markers":           {"", "[REDACTED:"},
		"defaults":          {"", "${password:-a "},
		"nested defaults":   {"", "${password:-${password:-a"},
		"cdata text":        {"a.xml", "<![CDATA[ ]]></password>"},
		"leftovers":         {"", "token = [REDACTED:generic-token] \"a "},
		"leftover lines":    {"a.properties", "token=[REDACTED:generic-token]\n a\\\n"},
		"open tags":         {"a.xml", "<a \"'"},
		"nested tags":       {"a.xml", "<password name=\"token\">"},
		"names":             {"a.yaml", "name: password\n"},
		"secrets":           {"a.yaml", "kind: Secret\n"},
		"secret data":       {"a.yaml", "kind: Secret\ndata:\n  a: b\n"},
		"braces":            {"a.json", "{\"value\":[\"Secret\","},
		"quotes":            {"a.json", "\"value\":\"Secret\\"},
		"csv quotes":        {"a.csv", "password,\"\n"},
		"continuations":     {"a.properties", "password=a\\\n"},
		"types":             {"a.ts", ": a = \"b"},
		"docker":            {"Dockerfile", "ENV TOKEN \\\n"},
		"nodes":             {"a.kdl", "password \"a\";"},
	} {
		text := strings.Repeat(c.unit, n/len(c.unit))
		start := time.Now()
		if c.path == "" {
			Redact(text)
		} else {
			RedactFile(c.path, text)
		}
		// Generous for a loaded machine; a scan that is quadratic in the
		// length of the text takes minutes.
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("%s: %d bytes took %s", name, len(text), took)
		} else {
			t.Logf("%s: %s", name, took)
		}
	}
}
