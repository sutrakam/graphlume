package config

import (
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/internal/security"
)

// ---------------------------------------------------------------- languages

// lang is the set of languages a usage pattern is written for. A pattern runs
// only on a file of one of its languages: PHP's `env('K')` and python-decouple's
// `config('K')` are spelled like ordinary calls in every other language.
type lang uint32

const (
	lGo lang = 1 << iota
	lJava
	lKotlin
	lPython
	lJS
	lRuby
	lERB
	lPHP
	lElixir
	lCSharp
	lRust
	lPrisma
	lYAML
	lProps
	lEnvFile
	lTOML

	lJVM = lJava | lKotlin
	// lSource is every language that reads configuration from code.
	lSource = lGo | lJVM | lPython | lJS | lRuby | lERB | lPHP | lElixir | lCSharp | lRust
	// lConfig is the configuration formats whose values may hold a
	// placeholder. JSON is left out: no placeholder syntax is common in JSON
	// configuration, and the JSON files of a repository are mostly data
	// (OpenAPI documents, fixtures) in which `${x}` is just text.
	lConfig = lYAML | lProps | lEnvFile | lTOML
)

var sourceExts = []struct {
	ext string
	l   lang
}{
	{".go", lGo}, {".java", lJava}, {".kt", lKotlin}, {".kts", lKotlin},
	{".py", lPython},
	{".js", lJS}, {".ts", lJS}, {".tsx", lJS}, {".jsx", lJS}, {".mjs", lJS},
	{".cjs", lJS}, {".mts", lJS}, {".cts", lJS}, {".svelte", lJS}, {".vue", lJS},
	{".rb", lRuby}, {".rake", lRuby}, {".erb", lERB},
	{".php", lPHP}, {".ex", lElixir}, {".exs", lElixir},
	{".cs", lCSharp}, {".cshtml", lCSharp}, {".razor", lCSharp},
	{".rs", lRust}, {".prisma", lPrisma},
}

// langOf says which usage patterns apply to a path; 0 for a file that is
// neither source nor a configuration format with placeholders.
func langOf(path string) lang {
	switch formatOf(path) {
	case formatYAML:
		if ciDefinition(path) {
			return 0
		}
		return lYAML
	case formatProperties:
		return lProps
	case formatEnv:
		return lEnvFile
	case formatTOML:
		return lTOML
	case formatJSON:
		return 0
	}
	for _, e := range sourceExts {
		if strings.HasSuffix(path, e.ext) {
			return e.l
		}
	}
	return 0
}

// ciDefinition reports a CI pipeline file. Its `${VAR}` are shell expansions
// of variables the CI runner provides, not settings of the application, and
// the package comment already leaves CI definitions out.
func ciDefinition(path string) bool {
	p := "/" + path
	return strings.Contains(p, "/.github/") || strings.Contains(p, "/.circleci/") ||
		strings.Contains(p, "/.gitlab-ci") || strings.Contains(p, "/azure-pipelines")
}

// sourceLike reports a path whose code is scanned for configuration reads.
func sourceLike(path string) bool { return langOf(path)&(lSource|lPrisma) != 0 }

// ---------------------------------------------------------------- patterns

// usagePattern is one way a line of code reads a key. The key is capture 1.
type usagePattern struct {
	mechanism string
	langs     lang
	// hint is a literal every match contains. It is tested first, so a line
	// that cannot match never reaches the regular expression.
	hint string
	re   *regexp.Regexp
	// derived marks a key that is not a literal at the call site.
	derived bool
	// colon allows `:` in the key: .NET writes a nested key as `Jwt:SigningKey`.
	colon bool
	// need is something the FILE must contain for the pattern to apply, for a
	// spelling that is only a configuration read under a particular import.
	need *regexp.Regexp
	// fix rewrites the captured text into the key; "" drops the match.
	fix func(string) string
	// skipSet drops a match that is the target of an assignment
	// (`x['K'] = v`): that line sets the key, it does not read it.
	skipSet bool
}

// assignedAfter is the text after a subscript key that makes it an
// assignment target: `] = v`, not `] == v`.
var assignedAfter = rx(`^\s*\]\s*=(?:[^=]|$)`)

func rx(s string) *regexp.Regexp { return regexp.MustCompile(s) }

var (
	needOSImport   = rx(`(?m)^\s*from\s+os\s+import\b`)
	needDjango     = rx(`from\s+django\.conf\s+import\s+[^\n]*\bsettings\b`)
	needFlask      = rx(`(?m)^\s*(?:from|import)\s+(?:flask|quart)\b`)
	needEnviron    = rx(`(?m)^\s*(?:import\s+environs?\b|from\s+environs?\s+import\b)`)
	needDecouple   = rx(`(?m)^\s*from\s+decouple\s+import\b[^\n]*\bconfig\b`)
	needFastifyEnv = rx(`@fastify/env|\bconfig\b[^}\n]*\}\s*=\s*fastify\b|\bfastify\.config\b`)
	needEnvModule  = rx(`import\s*\{[^}]*\benv\b[^}]*\}\s*from\s*["'][^"'\n]*env(?:\.m?[jt]s)?["']`)
	needEnvSchema  = rx(`createEnv\s*\(|[pP]arse\(\s*process\.env\b`)
)

var usagePatterns = []usagePattern{
	// ---- Go
	{mechanism: "env", langs: lGo, hint: "os.", re: rx(`os\.(?:Getenv|LookupEnv)\(\s*"([^"]+)"`)},
	{mechanism: "viper", langs: lGo, hint: "viper.", re: rx(`viper\.\w+\(\s*"([^"]+)"`)},
	// A flag is declared by flag.Bool("name", ...) and read where the value
	// it returns is used: goFlagUsages, and CodeDeclarations for the key.
	{mechanism: "env-tag", langs: lGo, hint: `:"`, re: rx(`\b(?:env|envconfig):"([^",]+)`)},

	// ---- Java / Kotlin / Spring. `\\?` is Kotlin's escaped `\${`.
	{mechanism: "spring-value", langs: lJVM, hint: "@Value", re: rx(`@Value\s*\(\s*"\\?\$\{([^:}]+)`)},
	{mechanism: "env", langs: lJVM, hint: "System.getenv", re: rx(`System\.getenv\(\s*"([^"]+)"`)},
	{mechanism: "spring-property", langs: lJVM, hint: "roperty(",
		re: rx(`(?:getProperty|getRequiredProperty)\(\s*"([^"]+)"`)},
	{mechanism: "spring-configuration-properties", langs: lJVM, hint: "@ConfigurationProperties",
		re: rx(`@ConfigurationProperties\s*\(\s*(?:(?:prefix|value)\s*=\s*)?"([^"]+)"`)},
	{mechanism: "spring-property", langs: lJVM, hint: "@ConditionalOnProperty",
		re: rx(`@ConditionalOnProperty\s*\(\s*(?:(?:name|value)\s*=\s*)?"([^"]+)"`)},
	{mechanism: "ktor-config", langs: lKotlin, hint: "config.",
		re: rx(`\bconfig\.(?:property|propertyOrNull|tryGetString)\(\s*"([^"]+)"`)},

	// ---- Python
	{mechanism: "env", langs: lPython, hint: "os.environ", re: rx(`os\.environ(?:\.get)?\s*[\[(]\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lPython, hint: "os.getenv", re: rx(`os\.getenv\(\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lPython, hint: "environ", need: needOSImport,
		re: rx(`(?:^|[^\w.])environ(?:\.get)?\s*[\[(]\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lPython, hint: "getenv(", need: needOSImport,
		re: rx(`(?:^|[^\w.])getenv\(\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lPython, hint: "from_envvar", re: rx(`\.from_envvar\(\s*["']([^"']+)["']`)},
	{mechanism: "django-settings", langs: lPython, hint: "settings.", need: needDjango,
		re: rx(`(?:^|[^\w.])settings\.([A-Z][A-Z0-9_]*)\b`)},
	{mechanism: "django-settings", langs: lPython, hint: "getattr(", need: needDjango,
		re: rx(`getattr\(\s*settings\s*,\s*["']([A-Z][A-Z0-9_]*)["']`)},
	// `app.config['K'] = v` sets K, which CodeDeclarations records as a
	// declaration; skipSet keeps that line out of the reads.
	{mechanism: "flask-config", langs: lPython, hint: ".config", need: needFlask, skipSet: true,
		re: rx(`\.config(?:\[|\.get\()\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lPython, hint: "env", need: needEnviron,
		re: rx(`(?:^|[^\w.])env(?:\.[a-z_]+)?\(\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lPython, hint: "config(", need: needDecouple,
		re: rx(`(?:^|[^\w.])config\(\s*["']([^"']+)["']`)},

	// ---- JavaScript / TypeScript
	{mechanism: "env", langs: lJS, hint: "process.env", re: rx(`process\.env\.([A-Za-z_][A-Za-z0-9_]*)`)},
	{mechanism: "env", langs: lJS, hint: "process.env", re: rx(`process\.env\[\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lJS, hint: "import.meta.env", fix: notViteBuiltin,
		re: rx(`import\.meta\.env\.([A-Za-z_][A-Za-z0-9_]*)`)},
	{mechanism: "env", langs: lJS, hint: "Deno.env", re: rx(`Deno\.env\.get\(\s*["']([^"']+)["']`)},
	{mechanism: "env", langs: lJS, hint: "Bun.env", re: rx(`Bun\.env\.([A-Za-z_][A-Za-z0-9_]*)`)},
	{mechanism: "config", langs: lJS, hint: "onfigService.",
		re: rx(`[cC]onfigService\.(?:get|getOrThrow)(?:<[^>()]*>)?\(\s*["']([^"']+)["']`)},
	{mechanism: "fastify-env", langs: lJS, hint: "config.", derived: true, need: needFastifyEnv,
		re: rx(`\bconfig\.([A-Z][A-Z0-9_]+)\b`)},
	{mechanism: "env-schema", langs: lJS, hint: "z", derived: true, need: needEnvSchema,
		re: rx(`^\s*([A-Z][A-Z0-9_]*)\s*:\s*z\s*\.`)},
	{mechanism: "env-module", langs: lJS, hint: "env.", derived: true, need: needEnvModule,
		re: rx(`(?:^|[^\w.$])env\.([A-Z][A-Z0-9_]+)\b`)},

	// ---- Ruby
	{mechanism: "env", langs: lRuby | lERB, hint: "ENV", re: rx(`\bENV\[\s*["']([^"']+)["']\s*\]`)},
	{mechanism: "env", langs: lRuby | lERB, hint: "ENV", re: rx(`\bENV\.fetch\(\s*["']([^"']+)["']`)},
	{mechanism: "rails-secrets", langs: lRuby | lERB, hint: ".secrets.", derived: true, fix: notRubyMethod,
		re: rx(`Rails\.application\.secrets\.([a-z_][a-z0-9_]*)`)},
	{mechanism: "rails-secrets", langs: lRuby | lERB, hint: "secrets[", derived: true,
		re: rx(`Rails\.application\.secrets\[\s*:([a-z_][a-z0-9_]*)\s*\]`)},
	{mechanism: "rails-credentials", langs: lRuby | lERB, hint: "credentials.", derived: true, fix: notRubyMethod,
		re: rx(`Rails\.application\.credentials\.([a-z_][a-z0-9_]*)`)},
	{mechanism: "rails-credentials", langs: lRuby | lERB, hint: "credentials.dig", derived: true,
		re: rx(`\bcredentials\.dig\((?:\s*:\w+\s*,)*\s*:(\w+)\s*\)`)},
	{mechanism: "rails-credentials", langs: lRuby | lERB, hint: "credentials[", derived: true,
		re: rx(`\bcredentials\[\s*:(\w+)\s*\]`)},

	// ---- PHP
	{mechanism: "env", langs: lPHP, hint: "env(", re: rx(`(?:^|[^\w>:$])env\(\s*['"]([^'"]+)['"]`)},
	{mechanism: "env", langs: lPHP, hint: "getenv(", re: rx(`\bgetenv\(\s*['"]([^'"]+)['"]`)},
	{mechanism: "env", langs: lPHP, hint: "$_ENV", re: rx(`\$_ENV\[\s*['"]([^'"]+)['"]`)},
	{mechanism: "env", langs: lPHP, hint: "$_SERVER", fix: notRequestVariable,
		re: rx(`\$_SERVER\[\s*['"]([A-Z][A-Z0-9_]*)['"]`)},
	{mechanism: "env", langs: lPHP, hint: "Autowire", fix: lastColonSegment,
		re: rx(`Autowire\(\s*env:\s*['"]([^'"]+)['"]`)},
	{mechanism: "env", langs: lPHP, hint: "%env(", fix: lastColonSegment, re: rx(`%env\(([^)%\s]+)\)%`)},
	{mechanism: "symfony-parameter", langs: lPHP, hint: "Autowire",
		re: rx(`Autowire\(\s*(?:(?:value|param):\s*)?['"]%?([A-Za-z_][\w.\-]*)%?['"]`)},
	{mechanism: "symfony-parameter", langs: lPHP, hint: "getParameter(",
		re: rx(`getParameter\(\s*['"]([^'"]+)['"]`)},
	{mechanism: "config", langs: lPHP, hint: "config(", re: rx(`(?:^|[^\w>:$])config\(\s*['"]([^'"]+)['"]`)},
	{mechanism: "config", langs: lPHP, hint: "Config::", re: rx(`\bConfig::get\(\s*['"]([^'"]+)['"]`)},

	// ---- Elixir
	{mechanism: "env", langs: lElixir, hint: "System.",
		re: rx(`System\.(?:get_env|fetch_env!?)\(\s*"([^"]+)"`)},
	{mechanism: "app-env", langs: lElixir, hint: "Application.", derived: true,
		re: rx(`Application\.(?:get_env|fetch_env!?|compile_env!?)\(\s*:\w+\s*,\s*:?([A-Za-z_][A-Za-z0-9_.]*)`)},

	// ---- C#
	{mechanism: "env", langs: lCSharp, hint: "GetEnvironmentVariable",
		re: rx(`GetEnvironmentVariable\(\s*"([^"]+)"`)},
	{mechanism: "dotnet-config", langs: lCSharp, hint: "GetConnectionString", colon: true,
		fix: func(s string) string { return "ConnectionStrings:" + s },
		re:  rx(`GetConnectionString\(\s*"([^"]+)"`)},
	{mechanism: "dotnet-config", langs: lCSharp, hint: "onfig", colon: true,
		re: rx(`\b\w*[cC]onfig(?:uration)?\s*\[\s*"([^"]+)"\s*\]`)},
	{mechanism: "dotnet-config", langs: lCSharp, hint: "GetValue", colon: true,
		re: rx(`\bGetValue(?:<[^>()]*>)?\(\s*"([^"]+)"`)},
	{mechanism: "dotnet-config", langs: lCSharp, hint: "Section(", colon: true,
		re: rx(`\bGet(?:Required)?Section\(\s*"([^"]+)"`)},
	{mechanism: "dotnet-config", langs: lCSharp, hint: "Bind", colon: true,
		re: rx(`(?:\.Bind|\bBindConfiguration)\(\s*"([^"]+)"`)},

	// ---- Rust (clap attributes and constant keys are read by rustUsages)
	{mechanism: "env", langs: lRust, hint: "env::var", re: rx(`\benv::var(?:_os)?\(\s*"([^"]+)"`)},
	{mechanism: "env", langs: lRust, hint: "env!(", re: rx(`\b(?:option_)?env!\(\s*"([^"]+)"`)},
	{mechanism: "env", langs: lRust, hint: "::var", re: rx(`\bdotenvy?::var\(\s*"([^"]+)"`)},

	// ---- Prisma schema
	{mechanism: "env", langs: lPrisma, hint: "env(", re: rx(`\benv\(\s*"([^"]+)"\s*\)`)},

	// ---- Placeholders inside configuration values
	{mechanism: "placeholder", langs: lConfig, hint: "${", fix: shellDefault,
		// The name must run to the `}`, or to the `:` or `?` that opens a
		// default: `${two words}` is not a placeholder, and its first word is
		// a piece of a value.
		re: rx(`\$\{([A-Za-z_][A-Za-z0-9_.\-]*)[}:?]`)},
	{mechanism: "placeholder", langs: lYAML, hint: "%env(", fix: lastColonSegment, re: rx(`%env\(([^)%\s]+)\)%`)},
	{mechanism: "placeholder", langs: lYAML, hint: "%", fix: notKernelParameter,
		re: rx(`['"]%([A-Za-z_][\w.\-]*)%['"]`)},
	{mechanism: "placeholder", langs: lYAML, hint: "<%", re: rx(`\bENV\[\s*["']([^"']+)["']\s*\]`)},
	{mechanism: "placeholder", langs: lYAML, hint: "<%", re: rx(`\bENV\.fetch\(\s*["']([^"']+)["']`)},

	// Generic application config lookup, deliberately last so a more specific
	// mechanism claims the line first. `<T>` is a TypeScript type argument.
	{mechanism: "config", langs: lSource, hint: "config.",
		re: rx(`(?:^|[^\w.])config\.(?:Get\w*|get)(?:<[^>()]*>)?\(\s*["']([^"']+)["']`)},
}

// lastColonSegment turns Symfony's `resolve:DATABASE_URL` into the variable.
func lastColonSegment(s string) string {
	if i := strings.LastIndex(s, ":"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// shellDefault cuts `VAR-default`, the Compose and shell form without a colon,
// back to the variable. A Spring key may hold a dash; an upper-case variable
// name may not.
func shellDefault(s string) string {
	i := strings.IndexByte(s, '-')
	if i <= 0 {
		return s
	}
	for _, r := range s[:i] {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return s
		}
	}
	return s[:i]
}

// notKernelParameter drops the parameters Symfony itself provides.
func notKernelParameter(s string) string {
	if strings.HasPrefix(s, "kernel.") || strings.HasPrefix(s, "container.") {
		return ""
	}
	return s
}

// notViteBuiltin drops the fields Vite puts on import.meta.env itself.
func notViteBuiltin(s string) string {
	switch s {
	case "MODE", "DEV", "PROD", "SSR", "BASE_URL":
		return ""
	}
	return s
}

// notRubyMethod drops a method of the secrets/credentials object that is not
// a key: `credentials.dig(...)` is read by its own pattern.
func notRubyMethod(s string) string {
	switch s {
	case "dig", "fetch", "config", "read", "key", "to_h", "present", "blank", "nil", "respond_to":
		return ""
	}
	return s
}

// notRequestVariable keeps $_SERVER entries that are environment variables
// and drops those the web server sets per request.
func notRequestVariable(s string) string {
	for _, p := range []string{"HTTP_", "REQUEST_", "SERVER_", "REMOTE_", "REDIRECT_", "PHP_", "SCRIPT_", "CONTENT_", "PATH_"} {
		if strings.HasPrefix(s, p) {
			return ""
		}
	}
	switch s {
	case "HTTPS", "QUERY_STRING", "DOCUMENT_ROOT", "GATEWAY_INTERFACE", "AUTH_TYPE", "ORIG_PATH_INFO":
		return ""
	}
	return s
}

// plausibleUsageKey is plausibleKey for a key written at a read site, where
// .NET's `Section:Key` is also a name.
func plausibleUsageKey(name string, colon bool) bool {
	if colon && strings.Contains(name, ":") {
		if strings.HasPrefix(name, ":") || strings.HasSuffix(name, ":") {
			return false
		}
		return plausibleKey(strings.ReplaceAll(name, ":", "."))
	}
	return plausibleKey(name)
}

// PlausibleUsageKey reports whether name can be a key a Usage carries: a
// declarable key name, or one with .NET's `:` between its segments.
func PlausibleUsageKey(name string) bool { return plausibleUsageKey(name, true) }

// DeclaredInCode reports a mechanism whose keys are declared by code rather
// than by a configuration file: a command-line flag is defined where it is
// read, a Django setting in settings.py, a Phoenix application setting in
// config.exs. A read of one that matches no declared key is ordinary, not a
// setting missing from the deployment.
func DeclaredInCode(mechanism string) bool {
	switch mechanism {
	case "flag", "django-settings", "flask-config", "app-env", "symfony-parameter",
		"fastify-env", "spring-configuration-properties", "rails-credentials":
		return true
	}
	return false
}

// ---------------------------------------------------------------- scan

// usageScan collects the reads of one file.
type usageScan struct {
	out  []Usage
	seen map[string]struct{}
	// config is true for a configuration file, whose names get the stricter
	// treatment the package comment promises.
	config bool
}

func (u *usageScan) add(name string, line int, mechanism string, derived, colon bool) {
	name = strings.TrimSpace(name)
	if name == "" || !plausibleUsageKey(name, colon) {
		return
	}
	if u.config && len(security.Detect(name)) > 0 {
		return
	}
	key := name + "\x00" + itoa(line)
	if _, dup := u.seen[key]; dup {
		return
	}
	u.seen[key] = struct{}{}
	u.out = append(u.out, Usage{Name: name, Line: line, Mechanism: mechanism, Derived: derived})
}

// Usages finds configuration reads in one file: lookups in source, and
// placeholders in the values of a configuration file.
func Usages(path string, src []byte) []Usage {
	if len(src) == 0 || len(src) > maxConfigBytes*4 {
		return nil
	}
	l := langOf(path)
	if l == 0 {
		return nil
	}
	text := string(src)
	lines := strings.Split(text, "\n")
	scan := &usageScan{seen: make(map[string]struct{}), config: l&lConfig != 0}

	// Which patterns apply to this file, decided once.
	active := make([]*usagePattern, 0, 16)
	for i := range usagePatterns {
		p := &usagePatterns[i]
		if p.langs&l == 0 || !strings.Contains(text, p.hint) {
			continue
		}
		if p.need != nil && !p.need.MatchString(text) {
			continue
		}
		active = append(active, p)
	}

	for i := range lines {
		lines[i] = stripComment(lines[i], l)
	}
	for i, line := range lines {
		if scan.config {
			var own string
			own, line = configValue(line)
			scanLine(scan, active, line, i+1, own)
			continue
		}
		scanLine(scan, active, line, i+1, "")
	}

	switch {
	case l&lGo != 0:
		goFlagUsages(scan, lines, text)
	case l&lRust != 0:
		rustUsages(scan, lines, text)
	case l&lPython != 0:
		pydanticUsages(scan, lines, text)
	case l&lJS != 0:
		jsDestructuredEnv(scan, lines, text)
	}
	if l&(lGo|lPython|lJS|lCSharp|lRuby|lJVM) != 0 {
		wrapperUsages(scan, lines, text, l)
	}
	return scan.out
}

func scanLine(scan *usageScan, active []*usagePattern, line string, lineNo int, own string) {
	if line == "" {
		return
	}
	for _, p := range active {
		if !strings.Contains(line, p.hint) {
			continue
		}
		for _, ix := range p.re.FindAllStringSubmatchIndex(line, -1) {
			if p.skipSet && assignedAfter.MatchString(line[ix[1]:]) {
				continue
			}
			m := []string{line[ix[0]:ix[1]], line[ix[2]:ix[3]]}
			name := strings.TrimSpace(m[1])
			if p.fix != nil {
				name = p.fix(name)
			}
			if own != "" && name == own {
				// `a.b=${a.b}`: a key is not its own reader.
				continue
			}
			scan.add(name, lineNo, p.mechanism, p.derived, p.colon)
		}
	}
}

// configValue splits one line of a configuration file into the key it
// declares and the text after the delimiter, which is all a placeholder
// pattern is run over. A line with no delimiter (a YAML sequence item) is
// value throughout.
func configValue(line string) (own, value string) {
	trimmed := strings.TrimSpace(line)
	idx := strings.IndexAny(trimmed, "=:")
	if idx <= 0 {
		return "", trimmed
	}
	own = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed[:idx], "export ")), `"'`)
	return own, trimmed[idx+1:]
}

// stripComment removes a trailing line comment in the comment syntax of the
// file's language.
func stripComment(line string, l lang) string {
	if l&lProps != 0 {
		// In .properties a comment is a whole line; `#` inside a value is text.
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "!") {
			return ""
		}
		return line
	}
	// `#` opens an attribute in Rust and PHP 8 (`#[...]`), a directive in C#
	// and a private field in JavaScript; `//` is floor division in Python and
	// has no meaning in Ruby, Elixir or a configuration file.
	hash := l&(lRust|lCSharp|lJS|lPrisma) == 0
	slashes := l&(lPython|lRuby|lERB|lElixir|lConfig) == 0
	return stripLineComment(line, hash, slashes, l&lPHP != 0)
}

// stripLineComment removes a trailing line comment, tracking quotes so that a
// marker inside a string literal is left alone.
//
// A comment is documentation, not a call site. The scanner is line-based and
// regex-driven, so without this it reads code that is explicitly not running:
// on a real Go service, a comment describing `os.Getenv("...", "10000")-style`
// defaulting was reported as a configuration read, attributed to a line that
// executes nothing.
//
// Only the unambiguous markers are handled — `//` and `#`, each only where the
// caller says the language uses it. A `--` comment is SQL's, and this scanner
// only ever sees source files.
func stripLineComment(line string, hash, slashes, phpAttr bool) string {
	var inSingle, inDouble, inBack bool
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case inSingle:
			if c == '\'' && (i == 0 || line[i-1] != '\\') {
				inSingle = false
			}
		case inDouble:
			if c == '"' && (i == 0 || line[i-1] != '\\') {
				inDouble = false
			}
		case inBack:
			if c == '`' {
				inBack = false
			}
		case c == '\'':
			inSingle = true
		case c == '"':
			inDouble = true
		case c == '`':
			inBack = true
		case c == '#' && hash:
			if phpAttr && i+1 < len(line) && line[i+1] == '[' {
				continue
			}
			return line[:i]
		case c == '/' && slashes && i+1 < len(line) && line[i+1] == '/':
			return line[:i]
		}
	}
	return line
}

// ---------------------------------------------------------------- Rust

var (
	rustAttr      = rx(`#\[\s*(?:clap|arg|structopt)\s*\((.*)\)\s*\]`)
	rustAttrEnvEq = rx(`\benv\s*=\s*"([^"]+)"`)
	rustAttrEnv   = rx(`(?:^|[\s,(])env\s*(?:,|$)`)
	rustField     = rx(`^\s*(?:pub(?:\([^)]*\))?\s+)?([a-z_][a-z0-9_]*)\s*:`)
	rustConstKey  = rx(`\benv::var(?:_os)?\(\s*(?:\w+::)*([A-Z][A-Z0-9_]*)\s*\)`)
	rustConstDecl = rx(`\bconst\s+([A-Z][A-Z0-9_]*)\s*:\s*&\s*(?:'static\s+)?str\s*=\s*"([^"]+)"`)
)

// rustUsages reads what one line cannot show: a clap field whose `env`
// attribute takes its variable name from the field below it, and
// `env::var(CONSTANT)`.
func rustUsages(scan *usageScan, lines []string, text string) {
	clap := strings.Contains(text, "env")
	constKey := strings.Contains(text, "env::var")
	var consts map[string]string
	for i, line := range lines {
		if clap && strings.Contains(line, "#[") {
			if m := rustAttr.FindStringSubmatch(line); m != nil {
				if lit := rustAttrEnvEq.FindStringSubmatch(m[1]); lit != nil {
					scan.add(lit[1], i+1, "env", false, false)
				} else if rustAttrEnv.MatchString(m[1]) {
					// The variable is the field's name in upper case. The
					// field follows its attributes and doc comments.
					for j := i + 1; j < len(lines) && j <= i+8; j++ {
						t := strings.TrimSpace(lines[j])
						if t == "" || strings.HasPrefix(t, "#[") {
							continue
						}
						if f := rustField.FindStringSubmatch(lines[j]); f != nil {
							scan.add(strings.ToUpper(f[1]), i+1, "env", true, false)
						}
						break
					}
				}
			}
		}
		if constKey && strings.Contains(line, "env::var") {
			for _, m := range rustConstKey.FindAllStringSubmatch(line, -1) {
				if consts == nil {
					consts = map[string]string{}
					for _, d := range rustConstDecl.FindAllStringSubmatch(text, 256) {
						consts[d[1]] = d[2]
					}
				}
				// A constant declared in this file gives the key; one declared
				// elsewhere is read by its own name, which by convention is
				// the variable's. Either way the key is not written here.
				name := m[1]
				if v, ok := consts[name]; ok {
					name = v
				}
				scan.add(name, i+1, "env", true, false)
			}
		}
	}
}

// ---------------------------------------------------------------- pydantic

var (
	pyClass     = rx(`^(\s*)class\s+(\w+)\s*\(([^)]*)\)\s*:`)
	pyField     = rx(`^(\s+)([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*[^=]`)
	pyEnvPrefix = rx(`\benv_prefix\s*=\s*["']([^"']*)["']`)
	pyFieldEnv  = rx(`\b(?:env|validation_alias|alias)\s*=\s*["']([^"']+)["']`)
)

// pydanticUsages reads the fields of a pydantic settings class: each is filled
// from the environment variable named after it, with the class's env_prefix.
func pydanticUsages(scan *usageScan, lines []string, text string) {
	if !strings.Contains(text, "BaseSettings") {
		return
	}
	type field struct {
		name    string
		line    int
		literal bool
	}
	var (
		in          bool
		classIndent int
		bodyIndent  = -1
		prefix      string
		fields      []field
		settings    = map[string]bool{"BaseSettings": true}
	)
	flush := func() {
		for _, f := range fields {
			if f.literal {
				scan.add(f.name, f.line, "pydantic-settings", false, false)
			} else {
				scan.add(strings.ToUpper(prefix+f.name), f.line, "pydantic-settings", true, false)
			}
		}
		in, fields, prefix, bodyIndent = false, nil, "", -1
	}
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if in && indent <= classIndent {
			flush()
		}
		if m := pyClass.FindStringSubmatch(line); m != nil && !in {
			for _, base := range strings.Split(m[3], ",") {
				base = strings.TrimSpace(base)
				if j := strings.LastIndexByte(base, '.'); j >= 0 {
					base = base[j+1:]
				}
				if settings[base] {
					in, classIndent = true, len(m[1])
					settings[m[2]] = true
					break
				}
			}
			continue
		}
		if !in {
			continue
		}
		if m := pyEnvPrefix.FindStringSubmatch(line); m != nil {
			prefix = m[1]
			continue
		}
		if bodyIndent < 0 {
			bodyIndent = indent
		}
		if indent != bodyIndent {
			continue
		}
		m := pyField.FindStringSubmatch(line)
		if m == nil || m[2] == "model_config" || strings.HasPrefix(m[2], "_") {
			continue
		}
		if lit := pyFieldEnv.FindStringSubmatch(line); lit != nil {
			fields = append(fields, field{lit[1], i + 1, true})
			continue
		}
		fields = append(fields, field{m[2], i + 1, false})
	}
	if in {
		flush()
	}
}

// ---------------------------------------------------------------- JS destructuring

var (
	jsDestructEnd = rx(`\}\s*=\s*process\.env\b`)
	jsIdent       = rx(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
)

// jsDestructuredEnv reads `const { A, B: b } = process.env`, on one line or
// with the names on the lines above the closing brace.
func jsDestructuredEnv(scan *usageScan, lines []string, text string) {
	if !strings.Contains(text, "process.env") {
		return
	}
	names := func(s string, lineNo int) {
		for _, part := range strings.Split(s, ",") {
			if j := strings.IndexAny(part, ":="); j >= 0 {
				part = part[:j]
			}
			part = strings.TrimSpace(part)
			if jsIdent.MatchString(part) {
				scan.add(part, lineNo, "env", false, false)
			}
		}
	}
	for i, line := range lines {
		loc := jsDestructEnd.FindStringIndex(line)
		if loc == nil {
			continue
		}
		head := line[:loc[0]]
		if j := strings.LastIndexByte(head, '{'); j >= 0 {
			names(head[j+1:], i+1)
			continue
		}
		names(head, i+1)
		for k := i - 1; k >= 0 && k >= i-40; k-- {
			if j := strings.LastIndexByte(lines[k], '{'); j >= 0 {
				names(lines[k][j+1:], k+1)
				break
			}
			names(lines[k], k+1)
		}
	}
}

// ---------------------------------------------------------------- wrappers

// wrapperLang is how one language spells a function header and an environment
// read whose key is a variable.
type wrapperLang struct {
	langs  lang
	hint   string
	read   *regexp.Regexp // capture 1 (or 2): the identifier used as the key
	header *regexp.Regexp // capture 1: function name, capture 2: parameters
	// param extracts a parameter's name from one entry of the list.
	param func(string) string
}

func firstWord(s string) string {
	s = strings.TrimLeft(strings.TrimSpace(s), "*&.")
	for i, r := range s {
		if !(r == '_' || r == '$' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return s[:i]
		}
	}
	return s
}

// lastWord is the name in a `Type name` or `Type name = default` parameter.
func lastWord(s string) string {
	if i := strings.IndexByte(s, '='); i >= 0 {
		s = s[:i]
	}
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return firstWord(f[len(f)-1])
}

func kotlinParam(s string) string {
	s = strings.TrimSpace(s)
	for _, mod := range []string{"vararg ", "val ", "var ", "private ", "crossinline ", "noinline "} {
		s = strings.TrimPrefix(s, mod)
	}
	return firstWord(s)
}

var wrapperLangs = []wrapperLang{
	{lGo, "os.", rx(`os\.(?:Getenv|LookupEnv)\(\s*([A-Za-z_]\w*)\s*\)`),
		rx(`^func\s+(?:\([^)]*\)\s*)?(\w+)\s*(?:\[[^\]]*\])?\(([^)]*)\)`), firstWord},
	{lPython, "os.", rx(`os\.(?:environ(?:\.get)?\s*[\[(]|getenv\()\s*([A-Za-z_]\w*)\s*[\],)]`),
		rx(`^\s*(?:async\s+)?def\s+(\w+)\s*\(([^)]*)\)`), firstWord},
	{lJS, "process.env[", rx(`process\.env\[\s*([A-Za-z_$][\w$]*)\s*\]`),
		rx(`(?:function\s+([A-Za-z_$][\w$]*)\s*(?:<[^>()]*>)?\(([^)]*)\))|(?:(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?(?:<[^>()]*>)?\(([^)]*)\)\s*(?::[^=]+)?=>)`), firstWord},
	{lCSharp, "GetEnvironmentVariable", rx(`GetEnvironmentVariable\(\s*([A-Za-z_]\w*)\s*[,)]`),
		rx(`^\s*(?:(?:public|private|protected|internal|static|async|sealed|virtual|override)\s+)+[\w<>\[\],.?]+\s+(\w+)\s*\(([^)]*)\)`), lastWord},
	{lRuby, "ENV", rx(`\bENV(?:\[|\.fetch\()\s*([a-z_]\w*)\s*[\],)]`),
		rx(`^\s*def\s+(?:self\.)?(\w+[?!]?)\s*\(([^)]*)\)`), firstWord},
	{lJava, "System.getenv", rx(`System\.getenv\(\s*([A-Za-z_]\w*)\s*\)`),
		rx(`^\s*(?:(?:public|private|protected|static|final|synchronized)\s+)+[\w<>\[\],.?]+\s+(\w+)\s*\(([^)]*)\)`), lastWord},
	{lKotlin, "System.getenv", rx(`System\.getenv\(\s*([A-Za-z_]\w*)\s*\)`),
		rx(`\bfun\s+(?:<[^>]*>\s*)?(?:[\w.]+\.)?(\w+)\s*\(([^)]*)\)`), kotlinParam},
}

// Bounds on the wrapper pass: how far above a read its function header is
// looked for, how many wrappers one file may define, and how many lines a
// call's arguments may run over.
const (
	maxWrapperBody  = 60
	maxWrappers     = 16
	maxWrapperLines = 4
	maxWrapperArgs  = 2048
)

func clip(s string) string {
	if len(s) > maxWrapperArgs {
		return s[:maxWrapperArgs]
	}
	return s
}

// wrapperUsages finds, in one file, a function that reads the environment
// variable named by one of its own parameters, and reports each call of it
// that passes a string literal there as a read of that variable at the call.
//
// One hop, same file. A wrapper defined in another file is not followed: this
// scan sees one file at a time.
func wrapperUsages(scan *usageScan, lines []string, text string, l lang) {
	var wl *wrapperLang
	for i := range wrapperLangs {
		if wrapperLangs[i].langs&l != 0 {
			wl = &wrapperLangs[i]
			break
		}
	}
	if wl == nil || !strings.Contains(text, wl.hint) {
		return
	}

	wrappers := map[string]int{} // function name → index of the key parameter
	defLine := map[int]bool{}
	for i, line := range lines {
		if !strings.Contains(line, wl.hint) || len(wrappers) >= maxWrappers {
			continue
		}
		m := wl.read.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ident := m[1]
		for k := i; k >= 0 && k >= i-maxWrapperBody; k-- {
			h := wl.header.FindStringSubmatch(lines[k])
			if h == nil {
				continue
			}
			name, params := h[1], h[2]
			if name == "" && len(h) > 4 {
				name, params = h[3], h[4]
			}
			idx := 0
			for _, p := range splitArgs(params) {
				pn := wl.param(p)
				if l&lPython != 0 && (pn == "self" || pn == "cls") {
					continue
				}
				if pn == ident {
					if _, dup := wrappers[name]; !dup && name != "" {
						wrappers[name] = idx
						defLine[k] = true
					}
					break
				}
				idx++
			}
			break // the nearest header above the read is its function
		}
	}
	if len(wrappers) == 0 {
		return
	}

	names := make([]string, 0, len(wrappers))
	for n := range wrappers {
		names = append(names, regexp.QuoteMeta(n))
	}
	call, err := regexp.Compile(`(?:^|[^\w$])(` + strings.Join(names, "|") + `)\s*\(`)
	if err != nil {
		return
	}
	for i, line := range lines {
		if defLine[i] {
			continue
		}
		for _, loc := range call.FindAllStringSubmatchIndex(line, -1) {
			name := line[loc[2]:loc[3]]
			// The arguments, to the closing parenthesis, over a few lines.
			// Bounded, so a long line of calls is not re-read once per call.
			rest := clip(line[loc[1]:])
			for k := 1; k < maxWrapperLines && i+k < len(lines) && !closesCall(rest); k++ {
				rest = clip(rest + " " + lines[i+k])
			}
			args := splitArgs(callBody(rest))
			idx := wrappers[name]
			if idx >= len(args) {
				continue
			}
			if lit, ok := stringLiteral(args[idx]); ok {
				scan.add(lit, i+1, "env-wrapper", true, false)
			}
		}
	}
}

// callBody returns the text up to the parenthesis that closes a call whose
// opening one has just been consumed.
func callBody(s string) string {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth == 0 {
				return s[:i]
			}
			depth--
		}
	}
	return s
}

func closesCall(s string) bool { return len(callBody(s)) < len(s) }

// splitArgs splits a parameter or argument list on its top-level commas.
func splitArgs(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var (
		out   []string
		depth int
		quote byte
		start int
	)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{' || c == '<':
			depth++
		case c == ')' || c == ']' || c == '}' || c == '>':
			if depth > 0 {
				depth--
			}
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// stringLiteral reports the content of an argument that is exactly one quoted
// string.
func stringLiteral(arg string) (string, bool) {
	arg = strings.TrimSpace(arg)
	if len(arg) < 3 {
		return "", false
	}
	q := arg[0]
	if (q != '"' && q != '\'') || arg[len(arg)-1] != q {
		return "", false
	}
	inner := arg[1 : len(arg)-1]
	if strings.IndexByte(inner, q) >= 0 {
		return "", false
	}
	return inner, true
}

// ---------------------------------------------------------------- declarations in code

var pySettingDecl = rx(`^\s*([A-Z][A-Z0-9_]+)\s*(?::[^=]+)?=(?:[^=]|$)`)

// CodeDeclarations reads the settings a Python settings module declares: the
// upper-case constants of settings.py, settings_*.py or a file under a
// settings/ directory, which are what `settings.NAME` and Flask's
// `app.config["NAME"]` read. As everywhere in this package, the name is taken
// and the text after the `=` is never looked at.
func CodeDeclarations(path string, src []byte) []Key {
	if len(src) == 0 || len(src) > maxConfigBytes {
		return nil
	}
	if strings.HasSuffix(path, ".go") {
		return goFlagDeclarations(string(src))
	}
	if !strings.HasSuffix(path, ".py") {
		return nil
	}
	base := path[strings.LastIndex(path, "/")+1:]
	if !strings.HasPrefix(base, "settings") && !strings.Contains("/"+path, "/settings/") {
		return flaskConfigSets(string(src))
	}
	var out []Key
	seen := map[string]bool{}
	for i, line := range strings.Split(string(src), "\n") {
		m := pySettingDecl.FindStringSubmatch(line)
		if m == nil || seen[m[1]] || len(out) >= maxKeys {
			continue
		}
		name, ok := cleanKey(m[1])
		if !ok {
			continue
		}
		seen[m[1]] = true
		out = append(out, Key{Name: name, Line: i + 1, Secret: IsSecretName(name)})
	}
	return out
}

// ---------------------------------------------------------------- Go flags

var (
	// goFlagValue is `routes := flag.Bool("routes", ...)` or, in a var block,
	// `routes = flag.Bool(...)`: the flag's value is *routes.
	goFlagValue = rx(`^\s*(?:var\s+)?(\w+)\s*(?::=|=)\s*p?flag\.(?:String|Bool|Int|Int64|Uint|Uint64|Float64|Duration)P?\(\s*"([^"]+)"`)
	// goFlagDecl is any flag.T("name", ...) call, assigned or not.
	goFlagDecl = rx(`\bp?flag\.(?:String|Bool|Int|Int64|Uint|Uint64|Float64|Duration)P?\(\s*"([^"]+)"`)
	// goFlagVar is flag.TVar(&target, "name", ...): the value is target.
	goFlagVar = rx(`\bp?flag\.\w+VarP?\(\s*&?\s*([\w.]+)\s*,\s*"([^"]+)"`)
)

// goFlagDeclarations lists the flags a Go file defines: flag.Bool("routes",
// ...) declares the key routes, with its default, where it is written.
func goFlagDeclarations(text string) []Key {
	if !strings.Contains(text, "flag.") {
		return nil
	}
	var out []Key
	seen := map[string]bool{}
	for i, line := range strings.Split(text, "\n") {
		line = stripComment(line, lGo)
		if !strings.Contains(line, "flag.") {
			continue
		}
		var names []string
		for _, m := range goFlagDecl.FindAllStringSubmatch(line, -1) {
			names = append(names, m[1])
		}
		for _, m := range goFlagVar.FindAllStringSubmatch(line, -1) {
			names = append(names, m[2])
		}
		for _, n := range names {
			name, ok := cleanKey(n)
			if !ok || seen[name] || len(out) >= maxKeys || !plausibleUsageKey(name, false) {
				continue
			}
			seen[name] = true
			out = append(out, Key{Name: name, Line: i + 1, Secret: IsSecretName(name)})
		}
	}
	return out
}

// goFlagUsages records where a flag's value is read: `if *routes {` for a
// flag whose pointer a variable holds, a use of the target of
// flag.BoolVar(&verbose, ...). The flag.Bool line itself declares the key; it
// reads nothing. One file at a time, as everywhere in this package.
func goFlagUsages(scan *usageScan, lines []string, text string) {
	if !strings.Contains(text, "flag.") {
		return
	}
	type target struct {
		key  string
		re   *regexp.Regexp
		decl int
	}
	var targets []target
	for i, line := range lines {
		if !strings.Contains(line, "flag.") {
			continue
		}
		if m := goFlagValue.FindStringSubmatch(line); m != nil && m[1] != "_" {
			targets = append(targets, target{key: m[2], re: rx(`\*\s*` + regexp.QuoteMeta(m[1]) + `\b`), decl: i})
		}
		for _, m := range goFlagVar.FindAllStringSubmatch(line, -1) {
			targets = append(targets, target{key: m[2], re: rx(`(?:^|[^\w.&])` + regexp.QuoteMeta(m[1]) + `\b`), decl: i})
		}
	}
	for _, t := range targets {
		for i, line := range lines {
			if i == t.decl || strings.Contains(line, "flag.") && strings.Contains(line, `"`+t.key+`"`) {
				continue
			}
			if t.re.MatchString(line) {
				scan.add(t.key, i+1, "flag", false, false)
			}
		}
	}
}

// flaskConfigSet is `app.config['K'] = v`: the application sets K in code.
var flaskConfigSet = rx(`\.config\[\s*["']([^"']+)["']\s*\]\s*=(?:[^=]|$)`)

// flaskConfigSets lists the keys a Flask module sets on its application's
// config, where it sets them; the value is never looked at.
func flaskConfigSets(text string) []Key {
	if !strings.Contains(text, ".config[") || !needFlask.MatchString(text) {
		return nil
	}
	var out []Key
	seen := map[string]bool{}
	for i, line := range strings.Split(text, "\n") {
		line = stripComment(line, lPython)
		if !strings.Contains(line, ".config[") {
			continue
		}
		for _, m := range flaskConfigSet.FindAllStringSubmatch(line, -1) {
			name, ok := cleanKey(m[1])
			if !ok || seen[name] || len(out) >= maxKeys || !plausibleUsageKey(name, false) {
				continue
			}
			seen[name] = true
			out = append(out, Key{Name: name, Line: i + 1, Secret: IsSecretName(name)})
		}
	}
	return out
}
