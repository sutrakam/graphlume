package security

import (
	"fmt"
	"regexp"
	"strings"
)

// Category names the kind of credential a Finding describes.
//
// The value is part of the output contract, not an internal label: it is what
// the agent sees inside the placeholder. "[REDACTED:aws-access-key]" tells the
// agent an AWS key lives on this line — which is the useful half of the fact —
// without telling it the key.
type Category string

const (
	CategoryPrivateKey        Category = "private-key"
	CategoryConnectionString  Category = "connection-string"
	CategoryAWSAccessKey      Category = "aws-access-key"
	CategoryAWSSecretKey      Category = "aws-secret-key"
	CategoryGitHubToken       Category = "github-token"
	CategorySlackToken        Category = "slack-token"
	CategorySlackWebhook      Category = "slack-webhook"
	CategoryStripeKey         Category = "stripe-key"
	CategoryGoogleAPIKey      Category = "google-api-key"
	CategoryOpenAIKey         Category = "openai-key"
	CategoryAnthropicKey      Category = "anthropic-key"
	CategoryGitLabToken       Category = "gitlab-token"
	CategoryNPMToken          Category = "npm-token"
	CategoryPyPIToken         Category = "pypi-token"
	CategoryHuggingFaceToken  Category = "huggingface-token"
	CategorySendGridKey       Category = "sendgrid-key"
	CategoryDigitalOceanToken Category = "digitalocean-token"
	CategoryShopifyToken      Category = "shopify-token"
	CategoryAzureStorageKey   Category = "azure-storage-key"
	CategoryTwilioKey         Category = "twilio-key"
	CategoryJWT               Category = "jwt"
	CategoryPassword          Category = "generic-password"
	CategoryAPIKey            Category = "generic-api-key"
	CategoryToken             Category = "generic-token"
	CategorySecret            Category = "generic-secret"
	CategoryHighEntropy       Category = "high-entropy"
	CategorySensitiveFile     Category = "sensitive-file"
)

// signals are the cheap facts about a piece of text, gathered in ONE pass over
// its bytes before any regexp runs. See prescan.
type signals struct {
	assign   bool // contains '=' or ':' — assignment syntax is possible
	at       bool // contains '@' — credentials in a URL are possible
	quote    bool // contains a quote — a literal beside a credential's name is possible
	dashRun  bool // contains "-----" — PEM armour is possible
	upperRun bool // a run of 20+ [A-Z0-9] — an AWS key ID is possible
	b64Run   bool // a run of 40+ [A-Za-z0-9+/=] — an AWS secret key is possible
}

// detector is one credential shape distinctive enough to be recognised with no
// surrounding context, plus the cheap test that decides whether its regexp is
// worth running at all.
//
// INVARIANT: each re contains exactly one capturing group, and that group is
// the secret VALUE — not the assignment, not the quotes, not the URL around it.
// Redaction replaces exactly that group, which is what preserves the structure
// the agent needs: "postgres://app:[REDACTED:connection-string]@db:5432/orders"
// still says who connects to what. init() enforces this rather than trusting
// whoever edits the table next: a stray group would silently shift what gets
// replaced.
//
// EVERY GUARD MUST BE SOUND — true whenever the regexp could match. A guard is
// an optimisation, never a policy: the moment one starts guessing, this package
// acquires exactly the false negatives it exists to prevent. Each is justified
// against its own pattern below.
//
// A NOTE ON PATTERN SHAPE, which is worth more than it looks. Go's regexp
// accelerates a pattern that begins with a plain literal (it can memchr for it)
// and walks every input position for one that does not. Measured on the same
// 4 KB input: "-----BEGIN…" runs at 5700 MB/s, the identical pattern behind a
// leading \b at 30 MB/s. So patterns here start with their literal wherever
// possible, and the leading \b is omitted deliberately — it would cost 190x to
// buy a precision we do not want anyway, since a credential embedded in a
// longer run of text is still a credential.
//
// Where a literal prefix is impossible (an alternation of vendor prefixes), the
// anchor field does the same job by hand: the literal is located with a fast
// substring search and the regexp is applied only there, anchored with ^.
type detector struct {
	cat Category
	re  *regexp.Regexp
	// anchor, when set, is a literal that every match must begin with. The
	// regexp is then applied only at occurrences of it and must start with ^.
	anchor string
	// boundary, for an anchored detector, requires that the byte before the
	// anchor is not a word byte. For a short prefix that also ends ordinary
	// words: "SK" inside "TASK", "sk-" inside "task-".
	boundary bool
	guard    func(text string, sig signals) bool
	// accept, when set, must also approve the captured value. For a pattern
	// whose shape alone is too loose ("Bearer" followed by any word).
	accept func(val string) bool
}

var detectors = []detector{
	// PEM first: it is the longest match and must win any overlap with a
	// pattern that fires inside the base64 body.
	//
	// The alternation is deliberate. The first branch is a properly terminated
	// block; the second, preferred only when no END armour exists, runs to the
	// end of the text. An excerpt truncated mid-key is exactly the case where
	// the tidy pattern fails open, and failing open here means serving the key
	// material itself.
	//
	// Guard: the armour is five dashes. Sound.
	{
		cat: CategoryPrivateKey,
		re:  regexp.MustCompile(`(-----BEGIN[A-Z0-9 ]* PRIVATE KEY(?: BLOCK)?-----(?s:.*?-----END[^-\r\n]*-----|.*))`),
		guard: func(t string, s signals) bool {
			return s.dashRun && strings.Contains(t, "-----BEGIN")
		},
	},

	// Credentials embedded in a connection string. Only the password is
	// captured: scheme, user and host are architecture, and letting an agent
	// see architecture is the entire point of the index.
	//
	// Anchored on "://" because this guard is the one most likely to fire on an
	// innocent file — any source file with a URL in a comment and an email
	// address somewhere passes both halves of it. Scanning from each "://"
	// instead of from every byte takes that case from 167 us per 4 KB to noise.
	// The scheme itself is not checked: what identifies a credential here is the
	// "user:secret@" shape, not the four letters in front of it.
	{
		cat:    CategoryConnectionString,
		re:     regexp.MustCompile(`^://[^:@/\s"']*:([^@/\s"']+)@`),
		anchor: "://",
		guard: func(t string, s signals) bool {
			return s.at && strings.Contains(t, "://")
		},
	},

	// The same "user:secret@host" shape with no scheme in front, as in an SQL
	// seed ('admin:Sup3rS3cretPassw0rd@x') or a DSN written without one (E2E
	// D14). Without "://" the shape alone is loose ("npm:lodash@4",
	// "Contact:alice@example.com"), so the value must read as a password: 8 to
	// 128 bytes holding both a letter and a digit. The literal ':' leads the
	// pattern so the scan can jump between colons.
	//
	// Guard: a match contains '@'. Sound.
	{
		cat:    CategoryConnectionString,
		re:     regexp.MustCompile(`:([^:@/\s"'<>()\[\]{},;=]{8,128})@[A-Za-z0-9]`),
		guard:  func(t string, s signals) bool { return s.at },
		accept: hasLetterAndDigit,
	},

	// Guard: every AWS key ID is a four-character prefix plus sixteen more
	// [A-Z0-9], so any match implies a 20-byte run of upper-case alphanumerics.
	// That run is rare in ordinary code (underscores and lower case break it),
	// so the eleven substring searches behind it are almost never paid.
	{
		cat: CategoryAWSAccessKey,
		re:  regexp.MustCompile(`((?:A3T[A-Z0-9]|AKIA|ASIA|ABIA|ACCA|AGPA|AIDA|AIPA|ANPA|ANVA|AROA)[A-Z0-9]{16})`),
		guard: func(t string, s signals) bool {
			return s.upperRun && containsAny(t,
				"AKIA", "ASIA", "AROA", "AIDA", "AGPA", "AIPA", "ANPA", "ANVA", "ABIA", "ACCA", "A3T")
		},
	},

	// An AWS secret access key is 40 base64-ish characters with no prefix — it
	// is shape-identical to a git SHA, a base64 hash, or half the constants in
	// a crypto library. It is therefore matched ONLY next to a name that says
	// "aws … secret/key". Matching bare 40-character strings would redact most
	// real source files; see the note on entropy in redact.go.
	//
	// Guard: a 40-byte base64 run plus the literal "aws" in some case. Sound.
	{
		cat: CategoryAWSSecretKey,
		re:  regexp.MustCompile(`(?i:aws)[A-Za-z0-9_.\-]*(?i:secret|key)[A-Za-z0-9_.\-]*["']?[ \t]*[:=][ \t]*["']?([A-Za-z0-9/+=]{40})`),
		guard: func(t string, s signals) bool {
			return s.b64Run && containsFold(t, "aws")
		},
	},

	{
		cat: CategoryGitHubToken,
		re:  regexp.MustCompile(`(gh[posur]_[A-Za-z0-9]{36,})\b`),
		guard: func(t string, s signals) bool {
			return containsAny(t, "ghp_", "gho_", "ghs_", "ghu_", "ghr_")
		},
	},
	{
		cat:   CategoryGitHubToken,
		re:    regexp.MustCompile(`(github_pat_[A-Za-z0-9_]{22,})\b`),
		guard: func(t string, s signals) bool { return strings.Contains(t, "github_pat_") },
	},
	{
		cat:   CategorySlackToken,
		re:    regexp.MustCompile(`(xox[abeoprs]-[A-Za-z0-9\-]{10,})\b`),
		guard: func(t string, s signals) bool { return strings.Contains(t, "xox") },
	},
	{
		cat:   CategorySlackWebhook,
		re:    regexp.MustCompile(`(https://hooks\.slack\.com/services/[A-Za-z0-9_/+\-]{10,})`),
		guard: func(t string, s signals) bool { return strings.Contains(t, "hooks.slack.com") },
	},

	// Stripe SECRET and restricted keys only. pk_live_/pk_test_ publishable
	// keys are designed to be shipped in browser bundles; redacting them would
	// be theatre, and theatre costs the same agent context as a real finding.
	{
		cat:   CategoryStripeKey,
		re:    regexp.MustCompile(`([sr]k_(?:live|test)_[A-Za-z0-9]{10,})\b`),
		guard: func(t string, s signals) bool { return containsAny(t, "k_live_", "k_test_") },
	},
	// No trailing \b on this one or on the AWS key ID above, and that is a
	// correctness fix rather than a shortcut: both are FIXED-LENGTH patterns, so
	// inside a longer run of alphanumerics only the tail-aligned occurrence
	// satisfies a trailing boundary. Redacting it then creates a new boundary,
	// the next pass matches the twenty characters before it, and redaction stops
	// being idempotent. FuzzRedact found this with strings.Repeat("AKIA", 400).
	{
		cat:   CategoryGoogleAPIKey,
		re:    regexp.MustCompile(`(AIza[A-Za-z0-9_\-]{35})`),
		guard: func(t string, s signals) bool { return strings.Contains(t, "AIza") },
	},

	// Vendor tokens with a published literal prefix. Each is anchored on its
	// prefix, so the guard (the prefix itself) is sound by construction and the
	// regexp runs only where the prefix occurs. Every capture includes the
	// prefix: the placeholder names the vendor, so the prefix adds nothing.
	//
	// The Anthropic pattern comes before the OpenAI one, which would otherwise
	// match the same span under the wrong name (see the OpenAI accept).
	{
		cat:      CategoryAnthropicKey,
		re:       regexp.MustCompile(`^(sk-ant-[A-Za-z0-9_\-]{80,})`),
		anchor:   "sk-ant-",
		boundary: true,
		guard:    func(t string, s signals) bool { return strings.Contains(t, "sk-ant-") },
		accept:   hasLetterAndDigit,
	},
	// "sk-" alone is a common CSS and kebab-case prefix, so the body must be
	// forty characters mixing letters and digits, and "sk-" must start a word.
	{
		cat:      CategoryOpenAIKey,
		re:       regexp.MustCompile(`^(sk-[A-Za-z0-9_\-]{40,})`),
		anchor:   "sk-",
		boundary: true,
		guard:    func(t string, s signals) bool { return strings.Contains(t, "sk-") },
		// A long enough "sk-ant-" key is the Anthropic detector's, which matches
		// the same span; a shorter one is still redacted, under this name.
		accept: func(v string) bool {
			return hasLetterAndDigit(v) && (!strings.HasPrefix(v, "sk-ant-") || len(v) < len("sk-ant-")+80)
		},
	},
	{
		cat:    CategoryGitLabToken,
		re:     regexp.MustCompile(`^(glpat-[A-Za-z0-9_\-]{20,})`),
		anchor: "glpat-",
		guard:  func(t string, s signals) bool { return strings.Contains(t, "glpat-") },
	},
	{
		cat:      CategoryNPMToken,
		re:       regexp.MustCompile(`^(npm_[A-Za-z0-9]{36,})`),
		anchor:   "npm_",
		boundary: true,
		guard:    func(t string, s signals) bool { return strings.Contains(t, "npm_") },
		accept:   hasLetterAndDigit,
	},
	// "AgEIcHlwaS5vcmc" is the fixed base64 header every PyPI upload token
	// carries, which is what makes the prefix distinctive.
	{
		cat:    CategoryPyPIToken,
		re:     regexp.MustCompile(`^(pypi-AgEIcHlwaS5vcmc[A-Za-z0-9_\-]{50,})`),
		anchor: "pypi-AgEIcHlwaS5vcmc",
		guard:  func(t string, s signals) bool { return strings.Contains(t, "pypi-AgEIcHlwaS5vcmc") },
	},
	// The trailing \b keeps a long identifier that continues past the run with
	// an underscore ("hf_someLongName_x") out; the body is variable length, so
	// the boundary costs no idempotence.
	{
		cat:      CategoryHuggingFaceToken,
		re:       regexp.MustCompile(`^(hf_[A-Za-z0-9]{34,})\b`),
		anchor:   "hf_",
		boundary: true,
		guard:    func(t string, s signals) bool { return strings.Contains(t, "hf_") },
	},
	{
		cat:    CategorySendGridKey,
		re:     regexp.MustCompile(`^(SG\.[\w\-]{22}\.[\w\-]{43})`),
		anchor: "SG.",
		guard:  func(t string, s signals) bool { return strings.Contains(t, "SG.") },
	},
	{
		cat:    CategoryDigitalOceanToken,
		re:     regexp.MustCompile(`^(dop_v1_[a-f0-9]{64})`),
		anchor: "dop_v1_",
		guard:  func(t string, s signals) bool { return strings.Contains(t, "dop_v1_") },
	},
	{
		cat:    CategoryShopifyToken,
		re:     regexp.MustCompile(`^(shpat_[a-fA-F0-9]{32})`),
		anchor: "shpat_",
		guard:  func(t string, s signals) bool { return strings.Contains(t, "shpat_") },
	},
	// Only the key is captured: the rest of the connection string (protocol,
	// account name, endpoint suffix) is architecture, as with the URL
	// credentials above.
	{
		cat:    CategoryAzureStorageKey,
		re:     regexp.MustCompile(`^AccountKey=([A-Za-z0-9+/]{80,}={0,2})`),
		anchor: "AccountKey=",
		guard:  func(t string, s signals) bool { return strings.Contains(t, "AccountKey=") },
	},
	// A Twilio API key SID. "SK" ends many upper-case words, so it must start
	// one, and the fixed-length body must end one: with both boundaries only a
	// whole word can match, which keeps redaction idempotent inside a longer
	// hex run.
	{
		cat:      CategoryTwilioKey,
		re:       regexp.MustCompile(`^(SK[a-f0-9]{32})\b`),
		anchor:   "SK",
		boundary: true,
		guard:    func(t string, s signals) bool { return strings.Contains(t, "SK") },
	},

	// A bearer or basic credential in an Authorization value or a curl line:
	// "Authorization: Bearer <token>", `-H "Authorization: Basic <b64>"`. The
	// header name is a weak key ("auth"), so the assignment scanner needs
	// entropy and stops at the space after "Bearer"; this pattern reads past
	// it. Sixteen characters keeps "Bearer token" and "Basic auth" prose out.
	//
	// Guard: the scheme word in some case. Sound.
	{
		cat:   CategoryToken,
		re:    regexp.MustCompile(`(?i:bearer|basic)[ \t]+([A-Za-z0-9._~+/\-]{16,}=*)`),
		guard: func(t string, s signals) bool { return containsFold(t, "bearer") || containsFold(t, "basic") },
		// "Basic configuration_options" is prose; a JWT is left to its own,
		// more specific pattern below, which names it.
		accept: func(v string) bool { return hasLetterAndDigit(v) && !strings.HasPrefix(v, "eyJ") },
	},

	// A JWT. The signature segment may legitimately be empty (alg=none), and
	// such a token is if anything more interesting, so it is not required.
	// "eyJ" is base64 for the '{"' that opens every JWT header.
	{
		cat:   CategoryJWT,
		re:    regexp.MustCompile(`(eyJ[A-Za-z0-9_=\-]{8,}\.[A-Za-z0-9_=\-]{8,}\.[A-Za-z0-9_=\-]*)`),
		guard: func(t string, s signals) bool { return strings.Contains(t, "eyJ") },
	},
}

func init() {
	for _, d := range detectors {
		if n := d.re.NumSubexp(); n != 1 {
			panic(fmt.Sprintf("security: detector %s must have exactly one capturing group (the value), got %d", d.cat, n))
		}
	}
}

// dottedIdentRE recognises a value that is a reference rather than a literal:
// PropTypes.string, os.Getenv, cfg.Password, process.env.DB_PASSWORD. Redacting
// these produces pure noise — the name of a variable is not a credential, and
// hiding it destroys exactly the wiring an agent is trying to follow.
var dottedIdentRE = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)+$`)

// schemeRE spots a bare URL. A URL with no "@" carries no credential, and
// endpoints are architecture worth showing; the credential-bearing form is
// handled by CategoryConnectionString above.
var schemeRE = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.\-]{0,14}://`)

// upperAlnum and b64Byte back the run-length signals in prescan.
var upperAlnum, b64Byte = func() (u, b [256]bool) {
	for c := 0; c < 256; c++ {
		switch {
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			u[c], b[c] = true, true
		case c >= 'a' && c <= 'z', c == '+', c == '/', c == '=':
			b[c] = true
		}
	}
	return u, b
}()

// prescan is the fast path, and the reason redaction is affordable at all.
//
// Go's regexp is RE2: linear and un-exploitable, but only around 4 MB/s on
// patterns this shape. Running eleven of them plus a generic assignment scanner
// over every byte GraphLume serves costs milliseconds per file. Running a single
// byte-classification pass and a handful of SIMD substring searches costs
// microseconds, and answers "could anything here match?" for the overwhelmingly
// common case: a source file with no credentials in it.
//
// The output is only ever used to SKIP work, so every flag is a necessary
// condition of some pattern, never a sufficient one. See the guard comments in
// the detector table for the per-pattern argument.
func prescan(text string) signals {
	var sig signals
	var dash, upper, b64 int
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch c {
		case '=', ':':
			sig.assign = true
		case '@':
			sig.at = true
		case '"', '\'', '`':
			sig.quote = true
		}
		if c == '-' {
			if dash++; dash >= 5 {
				sig.dashRun = true
			}
		} else {
			dash = 0
		}
		if upperAlnum[c] {
			if upper++; upper >= 20 {
				sig.upperRun = true
			}
		} else {
			upper = 0
		}
		if b64Byte[c] {
			if b64++; b64 >= 40 {
				sig.b64Run = true
			}
		} else {
			b64 = 0
		}
	}
	return sig
}

// hasLetterAndDigit reports whether val mixes both classes, the cheapest
// reliable difference between a machine-made credential and a word.
func hasLetterAndDigit(val string) bool {
	var letter, digit bool
	for i := 0; i < len(val); i++ {
		c := val[i]
		switch {
		case c >= '0' && c <= '9':
			digit = true
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			letter = true
		}
	}
	return letter && digit
}

func containsAny(text string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(text, n) {
			return true
		}
	}
	return false
}

// containsFold is an ASCII case-insensitive substring search that allocates
// nothing. strings.Contains(strings.ToLower(text), needle) would copy every
// byte GraphLume serves, on the hot path, to answer a question we ask once.
// needle must be lower-case.
func containsFold(text, needle string) bool {
	if len(needle) == 0 || len(text) < len(needle) {
		return len(needle) == 0
	}
	last := len(text) - len(needle)
	for i := 0; i <= last; i++ {
		if lowerASCII(text[i]) != needle[0] {
			continue
		}
		j := 1
		for ; j < len(needle); j++ {
			if lowerASCII(text[i+j]) != needle[j] {
				break
			}
		}
		if j == len(needle) {
			return true
		}
	}
	return false
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
