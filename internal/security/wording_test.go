package security

import (
	"math/rand"
	"strings"
	"testing"
)

// credentialKeys are the ways the name of a credential is written.
var credentialKeys = []string{
	"password", "Password", "PASSWORD", "db_password", "dbPassword", "DB_PASSWORD", "db-password", "db.password", "user_password", "passwd",
	"passphrase", "secret", "secrets", "client_secret", "clientSecret", "token", "tokens2x", "api_token", "accessToken", "apiKey", "API_KEY", "api-key",
	"credential", "credentials", "secret_key",
}

// valueShapes are the places of a whole value in a format that marks its end.
// KEY is the name, V all of the value, and A and B its two halves.
var valueShapes = []struct{ path, text string }{
	{"a.yaml", "KEY: V\nport: 1\n"},
	{"a.yaml", "db:\n  - KEY: V # note\n    port: 1\n"},
	{"a.yaml", "\"KEY\": V\n"},
	{"a.yaml", "KEY: !!str V\n"},
	{"a.yaml", "KEY: A\n  B\nport: 1\n"},
	{"a.yaml", "KEY:\n  V\nport: 1\n"},
	{"a.yaml", "KEY:\n\n  # a note\n  A\n  B\nport: 1\n"},
	{"a.yaml", "KEY: !!str\n  V\n"},
	{"a.yaml", "KEY: !vault\n  V\n"},
	{"a.yaml", "KEY: &a1 V\n"},
	{"a.yaml", "KEY: |\n  V\nport: 1\n"},
	{"a.yaml", "KEY: >-\n  A\n\n  B\nport: 1\n"},
	{"a.yaml", "KEY: |2-  # note\n  A\n    B\n"},
	{"a.yaml", "KEY: !!binary |\n  V\n"},
	{"", "KEY: |\n  V\n"},
	{"a.md", "```yaml\nKEY: |\n  V\n```\n"},
	// entries among the lines
	{"a.yaml", "KEY: |\n  user=bob\n  V\n"},
	{"a.yaml", "KEY: |\n  V\n  user: bob\n  region: us-east-1\n"},
	{"a.yaml", "KEY: |\n  admin=A\n  B\n"},
	{"a.yaml", "KEY: |\n  host=h1x password=A\n  B\n"},
	{"a.yaml", "KEY: |\n  id=A,src=x\n  user: B\n"},
	{"a.yaml", "KEY: |\n  [default]\n  # A\n  - B\n"},
	{"a.yaml", "KEY: |\n  https://x.example/a\n  V\n"},
	// beside a placeholder
	{"a.yaml", "KEY: [REDACTED:jwt] V\n"},
	{"a.yaml", "KEY: A [REDACTED:jwt] B\n"},
	{"a.yaml", "KEY: |\n  [REDACTED:jwt] A\n  B [REDACTED:jwt]\n"},
	{"a.yaml", "KEY:\n  [REDACTED:jwt]\n  V\n"},
	{"a.ini", "KEY = [REDACTED:jwt] V\n"},
	{"a.ini", "KEY = A [REDACTED:jwt] B\n"},
	// beside a reference
	{"a.yaml", "KEY: ${DB_PASSWORD} V\n"},
	{"a.yaml", "KEY: |\n  {{ .Values.a }}\n  V\n"},
	// under and over prose
	{"a.yaml", "KEY: |\n  Enter your password\n  V\n"},
	{"a.yaml", "KEY: >-\n  The secret of the account is\n  A\n  B\n"},
	{"a.yaml", "KEY: |\n  V\n  Your password\n"},
	{"a.yaml", "KEY: Enter your password V\n"},
	// other formats
	{"a.ini", "[db]\nKEY = V\nport = 1\n"},
	{"a.ini", "KEY = A ; B\n"},
	{"a.ini", "KEY = A # B\n"},
	{"a.json", "{\n  \"KEY\": \"V\"\n}\n"},
	{"a.json", "{\n  \"KEY\":\n    \"V\"\n}\n"},
	{"a.rb", "{ 'KEY' =>\n    'V' }\n"},
	{"a.php", "$c = ['KEY' =>\n    \"V\",\n];\n"},
	{"a.xml", "<KEY>V</KEY>\n"},
	{"a.xml", "<add key=\"KEY\" value=\"V\"/>\n"},
	{"a.xml", "<property name=\"KEY\">V</property>\n"},
	{"a.py", "d['KEY'] = 'V'\n"},
	{"a.java", "p.setProperty(\"KEY\", \"V\");\n"},
	{"a.java", "f(\"token\", \"KEY\" , \"V\");\n"},
}

// randomSecret is of one of four kinds. Its words are never those of a label.
func randomSecret(r *rand.Rand, kind int) string {
	const letters, digits = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ", "0123456789"
	word := func(set string, n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = set[r.Intn(len(set))]
		}
		return string(b)
	}
	switch kind {
	case 0:
		return word(letters, 8+r.Intn(12))
	case 1:
		return word("123456789", 1) + word(digits, 7+r.Intn(12))
	case 2:
		w := make([]string, 2+r.Intn(4))
		for i := range w {
			w[i] = word(letters[:25], 4+r.Intn(5))
		}
		return strings.Join(w, " ")
	}
	return word(letters, 2) + word(letters+digits+"+-_.!@%^~=", 6+r.Intn(12)) + word(digits, 2)
}

func fillShape(shape, key, secret string) (text string, words []string) {
	a, b := secret[:len(secret)/2], secret[len(secret)/2:]
	if i := strings.IndexByte(secret, ' '); i >= 0 {
		a, b = secret[:i], secret[i+1:]
	}
	words = strings.Fields(secret)
	if !strings.Contains(shape, "V") {
		words = append(strings.Fields(a), strings.Fields(b)...)
	}
	var out strings.Builder
	for i := 0; i < len(shape); i++ {
		alone := (i == 0 || !isWordByte(shape[i-1])) && (i+1 == len(shape) || !isWordByte(shape[i+1]))
		switch {
		case strings.HasPrefix(shape[i:], "KEY"):
			out.WriteString(key)
			i += 2
		case alone && shape[i] == 'V':
			out.WriteString(secret)
		case alone && shape[i] == 'A':
			out.WriteString(a)
		case alone && shape[i] == 'B':
			out.WriteString(b)
		default:
			out.WriteByte(shape[i])
		}
	}
	return out.String(), words
}

func checkShape(t *testing.T, path, shape, key, secret string) {
	t.Helper()
	if path == "a.java" && isLetters(secret) {
		return // a word after a word in a list, which code is full of
	}
	text, words := fillShape(shape, key, secret)
	got, _ := RedactFile(path, text)
	for _, w := range words {
		if strings.Contains(got, w) {
			t.Errorf("%s: %q of %q is visible: %q", path, w, text, got)
			return
		}
	}
	if strings.Count(got, "\n") != strings.Count(text, "\n") {
		t.Errorf("%s: the line count of %q changed: %q", path, text, got)
	}
	if again, _ := RedactFile(path, got); again != got {
		t.Errorf("%s: a second pass over %q changed %q to %q", path, text, got, again)
	}
}

// TestRedactHidesAllOfAValue: under each name, in each shape, no piece of a
// value of any kind is left.
func TestRedactHidesAllOfAValue(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for _, s := range valueShapes {
		for _, key := range credentialKeys {
			for kind := range 4 {
				for range 6 {
					checkShape(t, s.path, s.text, key, randomSecret(r, kind))
				}
			}
		}
	}
}

func FuzzRedactShape(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(0), int64(1))
	f.Fuzz(func(t *testing.T, shape, key, kind uint8, seed int64) {
		s := valueShapes[int(shape)%len(valueShapes)]
		checkShape(t, s.path, s.text, credentialKeys[int(key)%len(credentialKeys)], randomSecret(rand.New(rand.NewSource(seed)), int(kind%4)))
	})
}

// TestRedactKeepsALabel: the one kind of text that stays, and what is no text.
func TestRedactKeepsALabel(t *testing.T) {
	for _, tc := range []struct{ path, text string }{
		{"a.yaml", "password: Enter your password\n"},
		{"a.yaml", "password: Please enter your new password:\n"},
		{"a.yaml", "db_password: DB password\n"},
		{"a.yaml", "api_key: |\n  Your API key\n"},
		{"a.yaml", "client_secret:\n  The client secret\n"},
		{"a.json", "{\"password\":\n  \"Password\"}\n"},
		{"a.xml", "<password>Your password</password>\n"},
		{"a.py", "d['password'] = 'Your password'\n"},
		{"a.java", "p.put(\"password\", \"Enter your password\");\n"},
		{"a.go", "c := T{Key: \"SECRET\", AccountID: \"012345678901\"}\n"},
		{"a.py", "names = ('ASToken', " + strings.Repeat("'ARView', ", maxLiteralScan) + "'GKAgent3D')\n"},
		{"a.go", "flag.String(\"token\", \"\", \"the text of the help, 2 lines\")\n"},
		{"a.yaml", "password: |\n  ${DB_PASSWORD}\n"},
		{"a.yaml", "password:\n  {{ .Values.password1 }}\n"},
		{"a.yaml", "password: # a note\n"},
		{"a.yaml", "secrets:\n  - db_password1\n"},
		{"a.yaml", "password:\n  type: string1\n"},
		{"a.yaml", "password_file: |\n  Zq7name\n"},
	} {
		if got, _ := RedactFile(tc.path, tc.text); got != tc.text {
			t.Errorf("%s: %q became %q", tc.path, tc.text, got)
		}
	}
}

// TestRedactReadsWhatItLeaves: a label, a reference and a collection under a
// name are read by the other rules.
func TestRedactReadsWhatItLeaves(t *testing.T) {
	for _, tc := range []struct{ path, text string }{
		{"a.yaml", "credentials:\n  - password: Zq7hunter2\n"},
		{"a.yaml", "credentials:\n  host: h1x\n  password: Zq7hunter2\n"},
		{"a.yaml", "password: Your password\ntoken: Zq7hunter2\n"},
		{"a.yaml", "credentials: {password: Zq7hunter2}\n"},
		{"a.yaml", "credentials: |\n  host=h1x password=Zq7hunter2\n  bare\n"},
	} {
		if got, _ := RedactFile(tc.path, tc.text); strings.Contains(got, "Zq7hunter2") {
			t.Errorf("%s: %q became %q", tc.path, tc.text, got)
		}
	}
}

// TestRedactReadsPastALongBlank: how far away the comment after a value is
// makes no difference.
func TestRedactReadsPastALongBlank(t *testing.T) {
	for _, mark := range []string{"#", "//", "/*", "--", "<!--", "\n"} {
		for n := 250; n < 262; n++ {
			text := "password: Zq7hunter2" + strings.Repeat(" ", n) + mark + " note\n"
			if got, _ := RedactFile("a.md", text); strings.Contains(got, "Zq7hunter2") {
				t.Fatalf("visible with %d blanks before %q", n, mark)
			}
		}
	}
}
