package security

import (
	"strings"
	"testing"
)

// TestRedactAroundWhatItKeeps has a pair for each rule of wording.go that
// leaves something visible: what it is for, and the closest text that is a
// credential and has to go. Every word of gone must be hidden.
func TestRedactAroundWhatItKeeps(t *testing.T) {
	for _, tc := range []struct {
		rule       string
		path, kept string // kept is unchanged
		text, gone string
	}{
		{"a label: common words of prose", "a.yaml", "password: Enter the password of your account\n", "password: correct horse battery staple\n", "correct horse battery staple"},
		{"a label: one common word is not enough", "a.yaml", "password: The password\n", "password: horse battery the staple lamp\n", "horse battery staple lamp"},
		{"a label: every word is a word", "a.yaml", "password: Enter your password\n", "password: Enter your hunter2Kx\n", "hunter2Kx"},
		{"a label: short mixed words", "a.yaml", "password: use at least 8 of the characters\n", "password: use the Zq7 at 9Kx\n", "Zq7 9Kx"},
		{"a term of prose: an algorithm", "a.yaml", "token: The OAuth2 token, signed with SHA-256\n", "token: The base64x9 token of sha256Zq\n", "base64x9 sha256Zq"},
		{"a term of prose: a measure", "a.yaml", "password: Must be a 12-character word of 256bit\n", "password: Must be a 12-hunter word of 256Zq7k\n", "12-hunter 256Zq7k"},
		{"a label: numbers", "a.yaml", "password: Must be 8 to 128 characters\n", "password: your pin is 48213377\n", "48213377"},
		{"settings of their own: a credential's", "a.rb", "[\"password\", \"host=h1x port=5432\"]\n", "[\"password\", \"host=h1x password=Zq7hunter2\"]\n", "Zq7hunter2"},
		{"settings of their own", "a.rb", "[\"password\", \"host=h1x port=5432 user=bob1x\"]\n", "[\"password\", \"host=h1x seed=Zq7hunter2\"]\n", "Zq7hunter2"},
		{"a reference and prose", "a.yaml", "password: ${DB_PASSWORD}\n", "password: ${A} Zq7hunter2 Kx9w\n", "Zq7hunter2 Kx9w"},

		{"below: another entry", "a.yaml", "password:\nother: Zq7hunter2\n", "password:\n  Zq7:hunter2\n", "Zq7:hunter2"},
		{"below: a mapping", "a.yaml", "password:\n  type: string1\n", "password:\n  \"Zq7hunter2:x\"\n", "Zq7hunter2:x"},
		{"below: a comment", "a.yaml", "password:\n  # Zq7 note\n", "password:\n\n  # note\n  Zq7hunter2\n", "Zq7hunter2"},
		{"below: a reference", "a.yaml", "password:\n  $DB_PASSWORD\n", "password:\n  $tr0ng-Zq7hunter2\n", "tr0ng-Zq7hunter2"},
		{"below: an alias", "a.yaml", "password:\n  *shared1x\n", "password:\n  &shared Zq7hunter2\n", "Zq7hunter2"},
		{"below: a tag alone", "a.yaml", "password:\n  !vault\n", "password:\n  !!str Zq7hunter2\n", "Zq7hunter2"},
		{"below: a list", "a.yaml", "secrets:\n  - db_password1\n", "password:\n  -Zq7hunter2\n", "Zq7hunter2"},
		{"below: a collection", "a.yaml", "password:\n  {{ .Values.password1 }}\n", "password:\n  (Zq7hunter2\n", "Zq7hunter2"},
		{"below: a member of something", "a.yaml", "password:\n  config.password\n", "password:\n  Zq7.hunter2\n", "Zq7.hunter2"},
		{"below: a statement", "a.py", "if token:\n    \"visible1x\"\n", "{\"token\":\n    \"Zq7hunter2\"}\n", "Zq7hunter2"},
		{"below: a label", "a.json", "{\"password\":\n  \"Password\"}\n", "{\"password\":\n  \"Password1\"}\n", "Password1"},
		{"below: code", "a.js", "const token =\n  getToken1x();\n", "const token =\n  'getToken1x()';\n", "getToken1x()"},
		{"a name about a credential", "a.yaml", "password_file: |\n  Zq7name\n", "file_password: |\n  Zq7name\n", "Zq7name"},

		{"a block: prose", "a.yaml", "password: |\n  Enter your password,\n  then return.\n", "password: |\n  Enter your password,\n  hunter2Kx\n", "hunter2Kx"},
		{"a block: one word of a phrase", "a.yaml", "token: |\n  The token of the\n  account\n", "password: >-\n  correct horse\n  battery\n  staple\n", "correct horse battery staple"},
		{"a block: a reference", "a.yaml", "password: |\n  ${DB_PASSWORD}\n", "password: |\n  ${A}\n  abcd1${B}Zq7h\n", "abcd1 Zq7h"},
		{"a block: an entry", "a.yaml", "credentials: |\n  user=bob1x\n", "credentials: |\n  admin1=Zq7hunter2\n", "Zq7hunter2"},
		{"a block: entries and bare lines", "a.yaml", "secrets: |\n  id=npm,src=.npmrc1\n", "credentials: |\n  user=bob1x\n  Zq7hunter2\n  admin1=Kx9battery\n", "Zq7hunter2 Kx9battery"},
		{"a block: a plain setting", "a.yaml", "credentials: |\n  user=bob1x\n  region: us-east-1\n", "credentials: |\n  user_password=Zq7hunter2\n  user: bob\n", "Zq7hunter2"},
		{"a block: a name that is a credential", "a.yaml", "secrets: |\n  npm_token=${{ secrets.NPM }}\n", "credentials: |\n  Zq7hunter2=Kx9w\n", "Zq7hunter2 Kx9w"},
		{"a block: an address", "a.yaml", "credentials: |\n  https://x.example/a1\n", "credentials: |\n  https://x.example/a1\n  Zq7hunter2\n", "Zq7hunter2"},
		{"a block: a label on a line", "a.yaml", "credentials: |\n  # the account\n", "credentials: |\n  # Zq7 hunter2 Kx9w\n", "Zq7 hunter2 Kx9w"},
		{"a block: a placeholder", "a.yaml", "password: |\n  [REDACTED:jwt] of the account\n", "credentials: |\n  [REDACTED:jwt] Zq7hunter2\n  admin=[REDACTED:jwt] Kx9battery\n", "Zq7hunter2 Kx9battery"},
		{"a block: an encoded name", "a.yaml", "secrets: |\n  \"npm_token=${{ secrets.NPM }}\"\n", "credentials: |\n  Zq7hunter2Kx9w==\n  Kx9battery7=\n", "Zq7hunter2Kx9w Kx9battery7"},
		{"a block: an entry with a colon", "a.yaml", "credentials: |\n  region: us-east-1\n", "credentials: |\n  admin: Zq7hunter2\n", "Zq7hunter2"},
		{"a block: an entry in a password", "a.yaml", "password: |\n  {{ .Values.a1 }}\n", "password: |\n  user=Zq7hunter2\n", "Zq7hunter2"},
		{"a block: a section", "a.yaml", "credentials: |\n  [default]\n", "credentials: |\n  [Zq7hunter2\n", "Zq7hunter2"},
		{"a block: a comment", "a.yaml", "credentials: |\n  # the file of the account\n", "password: |\n  #Zq7hunter2\n", "Zq7hunter2"},
		{"a block: braces", "a.yaml", "credentials: |\n  {\n  }\n", "password: |\n  {Zq7hunter2}\n", "Zq7hunter2"},
		{"a block: another format", "a.md", "token: |\n  the token of the account\n", "password: |\n  Zq7hunter2 Kx9w\n", "Zq7hunter2 Kx9w"},

		{"the line: a YAML comment", "a.yaml", "password: # Zq7 note\n", "password: Zq7#hunter2 Kx9w # note\n", "Zq7#hunter2 Kx9w"},
		{"the line: an ini comment", "a.ini", "password = ; the note1\n", "password = Zq7w #hunter2 ;Kx9w\n", "Zq7w hunter2 Kx9w"},
		{"the line: a YAML indicator", "a.yaml", "password: *shared1x\n", "password: !!str Zq7 hunter2 Kx9w\n", "Zq7 hunter2 Kx9w"},
		{"the line: no indicator in ini", "a.ini", "password = ${PW}\n", "password = @Zq7 hunter2 %Kx9w\n", "Zq7 hunter2 Kx9w"},
		{"the line: another setting", "a.ini", "password_file = a1 b1=c1\n", "password = Zq7w hunter2=Kx9w\n", "Zq7w hunter2 Kx9w"},
		{"the line: a placeholder further on", "a.ini", "password = [REDACTED:generic-password]\n", "password = Zq7w x1 [REDACTED:jwt] hunter2\n", "Zq7w x1 hunter2"},

		{"an index: code", "a.py", "d['token'] = form['token1x']\n", "d['token'] = \"form['token1x']\"\n", "token1x"},
		{"an index: a label", "a.py", "d['password'] = 'Your password'\n", "d['password'] = 'horse battery lamp'\n", "horse battery lamp"},
		{"an argument: a label", "a.java", "p.put(\"password\", \"Enter your password\");\n", "p.put(\"password\", \"horse battery lamp\");\n", "horse battery lamp"},
		{"an argument: a message further on", "a.java", "p.log(\"password\", id, \"was not found\");\n", "p.set(\"password\", id, \"Zq7 hunter2 Kx\");\n", "Zq7 hunter2 Kx"},
		{"an element: a label", "a.xml", "<password>Your password</password>\n", "<password>horse battery lamp</password>\n", "horse battery lamp"},
	} {
		if tc.kept != "" {
			if got, _ := RedactFile(tc.path, tc.kept); got != tc.kept {
				t.Errorf("%s: %s: %q became %q", tc.rule, tc.path, tc.kept, got)
			}
		}
		got, _ := RedactFile(tc.path, tc.text)
		for _, w := range strings.Fields(tc.gone) {
			if strings.Contains(got, w) {
				t.Errorf("%s: %s: %q shows %q: %q", tc.rule, tc.path, tc.text, w, got)
			}
		}
		if again, _ := RedactFile(tc.path, got); again != got {
			t.Errorf("%s: %s: a second pass changed %q to %q", tc.rule, tc.path, got, again)
		}
	}
}
