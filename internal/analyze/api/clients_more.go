package api

import (
	"regexp"
	"strings"
)

// Outbound HTTP calls in Python, Java, Kotlin, C#, Ruby, PHP and Rust.
//
// The same trade as the Go and JavaScript scans above, and the same gate that
// makes it safe: a method name alone (`get`, `post`, `delete`) is an ordinary
// word, so a call is reported only when BOTH the receiver says it is an HTTP
// thing (`requests`, `httpx`, `client`, `restTemplate`, `Http::`) AND the URL
// argument reads like a URL — a path, an absolute URL, or a template whose
// base is an expression and whose remainder is a path
// (f"{settings.USER_SERVICE_URL}/api/users/{uid}"). `session.get(User, 1)` on a
// SQLAlchemy session fails the second test and is not reported.
//
// A template's base is dropped and its other placeholders become route
// parameters, so f"{BASE}/api/users/{uid}/role" is reported as
// /api/users/{p}/role — what the binding pass needs to find the route that
// answers it. Calls in test files are not reported for these languages: a
// test client calling the service under test is not a dependency between
// services, and large repositories have hundreds of them.

const (
	ClientPythonHTTP Client = "python-http" // requests, httpx, aiohttp
	ClientJavaHTTP   Client = "java-http"   // RestTemplate, WebClient, Feign, OkHttp, Ktor
	ClientDotnetHTTP Client = "dotnet-http" // HttpClient
	ClientRubyHTTP   Client = "ruby-http"   // HTTParty, Faraday, Net::HTTP, RestClient
	ClientPHPHTTP    Client = "php-http"    // Guzzle, Laravel Http
	ClientRustHTTP   Client = "rust-http"   // reqwest, ureq, http
	ClientNodeHTTP   Client = "node-http"   // http/https, got, ky, superagent, needle, undici
)

// clientRule is one calling convention. re must end at the opening parenthesis
// of the call whose arguments carry the URL; its `verb` group, when present,
// names the HTTP method; its `recv` group, when present, must pass the
// receiver gate.
type clientRule struct {
	re     *regexp.Regexp
	client Client
	// verbs maps the method name the API uses to the HTTP verb.
	verbs map[string]string
	// methodArg: the first argument is the HTTP method, the URL is second.
	methodArg bool
	// urlArg is the argument index holding the URL when methodArg is false.
	urlArg int
	// ahead: the verb is stated on this or one of the next few lines
	// (`.POST(body)`, `setRequestMethod("PUT")`, `CURLOPT_CUSTOMREQUEST`);
	// defaultVerb is the API's documented default when none is (GET for
	// urlopen and HttpURLConnection), or "" when the API has none.
	ahead       bool
	defaultVerb string
	// absoluteOnly: only an absolute http(s) URL counts — file_get_contents
	// of a path reads a file, not a URL.
	absoluteOnly bool
}

var plainVerbs = map[string]string{"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE"}

var (
	pyRules = []clientRule{
		// urllib.request.urlopen("...") / urlopen(Request("...", method="POST"))
		{re: regexp.MustCompile(`\burlopen\s*\(`), client: ClientPythonHTTP, ahead: true, defaultVerb: "GET"},
		{re: regexp.MustCompile(`\b(?:urllib\.request\.)?Request\s*\(`), client: ClientPythonHTTP, ahead: true, defaultVerb: "GET"},
		// requests.get(url) / httpx.post(url) / aiohttp-style session.get(url)
		// / client.get(url) / self._client.delete(url)
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w.]*)\s*\.\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientPythonHTTP, verbs: plainVerbs},
		// client.request("POST", url) / requests.request(method, url)
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w.]*)\s*\.\s*request\s*\(`), client: ClientPythonHTTP, methodArg: true},
	}
	javaRules = []clientRule{
		// java.net.http: HttpRequest.newBuilder(URI.create("...")) / .uri(URI.create("...")) ... .POST(...)
		{re: regexp.MustCompile(`URI\s*\.\s*create\s*\(`), client: ClientJavaHTTP, ahead: true},
		// HttpURLConnection: new URL("...").openConnection(), setRequestMethod("POST")
		{re: regexp.MustCompile(`new\s+URL\s*\(`), client: ClientJavaHTTP, ahead: true, defaultVerb: "GET"},
		// RestTemplate.
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w.]*)\s*\.\s*(?P<verb>getForObject|getForEntity|postForObject|postForEntity|postForLocation|patchForObject|put|delete)\s*\(`), client: ClientJavaHTTP,
			verbs: map[string]string{"getForObject": "GET", "getForEntity": "GET", "postForObject": "POST", "postForEntity": "POST", "postForLocation": "POST", "patchForObject": "PATCH", "put": "PUT", "delete": "DELETE"}},
		// restTemplate.exchange(url, HttpMethod.POST, ...)
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w.]*)\s*\.\s*exchange\s*\(`), client: ClientJavaHTTP},
		// WebClient: webClient.get().uri("/x") — and the uri( on the next line.
		{re: regexp.MustCompile(`\.\s*(?P<verb>get|post|put|patch|delete)\s*\(\s*\)\s*\.\s*uri\s*\(`), client: ClientJavaHTTP, verbs: plainVerbs},
		// Ktor / OkHttp-style client.get("...") in Kotlin and Java.
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w.]*)\s*\.\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientJavaHTTP, verbs: plainVerbs},
	}
	dotnetRules = []clientRule{
		// WebClient: client.DownloadString("..."), UploadString(url, "POST", data)
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w.]*)\s*\.\s*(?P<verb>DownloadString|DownloadData|DownloadFile|UploadString|UploadData|UploadValues)(?:TaskAsync|Async)?\s*\(`), client: ClientDotnetHTTP,
			verbs: map[string]string{"DownloadString": "GET", "DownloadData": "GET", "DownloadFile": "GET", "UploadString": "POST", "UploadData": "POST", "UploadValues": "POST"}},
		// WebRequest.Create("...") / HttpWebRequest.Create(...), .Method = "POST"
		{re: regexp.MustCompile(`\b(?:Http)?WebRequest\s*\.\s*Create(?:Http)?\s*\(`), client: ClientDotnetHTTP, ahead: true, defaultVerb: "GET"},
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w.]*)\s*\.\s*(?P<verb>GetAsync|GetStringAsync|GetStreamAsync|GetByteArrayAsync|GetFromJsonAsync|PostAsync|PostAsJsonAsync|PutAsync|PutAsJsonAsync|PatchAsync|PatchAsJsonAsync|DeleteAsync|DeleteFromJsonAsync)\s*(?:<[^>()]*>)?\s*\(`), client: ClientDotnetHTTP,
			verbs: map[string]string{"GetAsync": "GET", "GetStringAsync": "GET", "GetStreamAsync": "GET", "GetByteArrayAsync": "GET", "GetFromJsonAsync": "GET", "PostAsync": "POST", "PostAsJsonAsync": "POST", "PutAsync": "PUT", "PutAsJsonAsync": "PUT", "PatchAsync": "PATCH", "PatchAsJsonAsync": "PATCH", "DeleteAsync": "DELETE", "DeleteFromJsonAsync": "DELETE"}},
		// new HttpRequestMessage(HttpMethod.Post, "/x")
		{re: regexp.MustCompile(`new\s+HttpRequestMessage\s*\(`), client: ClientDotnetHTTP, methodArg: true},
	}
	rubyRules = []clientRule{
		// Net::HTTP::Post.new("/path") / Net::HTTP::Get.new(uri)
		{re: regexp.MustCompile(`Net::HTTP::(?P<verb>Get|Post|Put|Patch|Delete)\s*\.\s*new\s*\(`), client: ClientRubyHTTP,
			verbs: map[string]string{"Get": "GET", "Post": "POST", "Put": "PUT", "Patch": "PATCH", "Delete": "DELETE"}},
		// HTTParty.get / Faraday.post / RestClient.put / conn.get / client.delete
		{re: regexp.MustCompile(`(?P<recv>[A-Za-z_][\w:.]*)\s*\.\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientRubyHTTP, verbs: plainVerbs},
	}
	phpRules = []clientRule{
		// curl_init("..."); curl_setopt($ch, CURLOPT_CUSTOMREQUEST, "PUT") / CURLOPT_POST
		{re: regexp.MustCompile(`\bcurl_init\s*\(`), client: ClientPHPHTTP, ahead: true, defaultVerb: "GET"},
		{re: regexp.MustCompile(`\bfile_get_contents\s*\(`), client: ClientPHPHTTP, defaultVerb: "GET", absoluteOnly: true},
		// Laravel: Http::get('...'), Http::withToken(..)->post('...')
		{re: regexp.MustCompile(`(?P<recv>Http(?:::\w+\([^()]*\)(?:->\w+\([^()]*\))*)?)(?:::|->)(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientPHPHTTP, verbs: plainVerbs},
		// Guzzle: $client->get('/x'), $this->http->request('POST', '/x')
		{re: regexp.MustCompile(`(?P<recv>\$[\w]+(?:->\w+)*)\s*->\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientPHPHTTP, verbs: plainVerbs},
		{re: regexp.MustCompile(`(?P<recv>\$[\w]+(?:->\w+)*)\s*->\s*request\s*\(`), client: ClientPHPHTTP, methodArg: true},
	}
	rustRules = []clientRule{
		// ureq::post(url) and the http crate's Request::get(url)
		{re: regexp.MustCompile(`\b(?:ureq|Request)\s*::\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientRustHTTP, verbs: plainVerbs},
		// reqwest::get(url) / client.post(url)
		{re: regexp.MustCompile(`(?P<recv>reqwest|[A-Za-z_][\w.]*)\s*(?:::|\.)\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientRustHTTP, verbs: plainVerbs},
		// reqwest::Client::new().post(url), the client built and used at once.
		{re: regexp.MustCompile(`\bClient\s*::\s*new\s*\(\s*\)\s*\.\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientRustHTTP, verbs: plainVerbs},
	}
)

// jsCoreRules are Node's own http/https modules and the common small clients
// (got, ky, superagent, needle, undici). fetch and axios are read above.
var jsCoreRules = []clientRule{
	{re: regexp.MustCompile(`(?:^|[^\w$.])(?P<recv>https?|got|ky|superagent|needle|undici)\s*\.\s*(?P<verb>get|post|put|patch|delete)\s*\(`), client: ClientNodeHTTP, verbs: plainVerbs},
	{re: regexp.MustCompile(`(?:^|[^\w$.])(?P<recv>https?|undici)\s*\.\s*request\s*\(`), client: ClientNodeHTTP, ahead: true},
}

// callLanguage is languageOf extended with the languages that have clients
// but no route extractor here.
func callLanguage(path string) string {
	switch {
	case strings.HasSuffix(path, ".kt"), strings.HasSuffix(path, ".kts"):
		return "java"
	case strings.HasSuffix(path, ".rb"):
		return "ruby"
	case strings.HasSuffix(path, ".php"):
		return "php"
	}
	return languageOf(path)
}

func rulesFor(lang string) []clientRule {
	switch lang {
	case "jscore":
		return jsCoreRules
	case "python":
		return pyRules
	case "java":
		return javaRules
	case "csharp":
		return dotnetRules
	case "ruby":
		return rubyRules
	case "php":
		return phpRules
	case "rust":
		return rustRules
	}
	return nil
}

// httpReceiver is the receiver gate for these languages: the last part of the
// receiver must say it is an HTTP client.
var httpReceiverWords = []string{"http", "client", "requests", "session", "rest", "api", "conn", "faraday", "httparty", "restclient", "webclient", "reqwest", "guzzle", "ureq"}

// shortClients are client libraries whose whole name is short enough that a
// substring test would misfire ("forgot"): matched exactly.
var shortClients = map[string]bool{"got": true, "ky": true, "superagent": true, "needle": true, "undici": true, "https": true}

// boundName is the variable a receiver names: its last segment, without a
// PHP sigil (`$this->c` is c, `self.s` is s).
func boundName(recv string) string {
	r := recv
	if i := strings.LastIndexAny(r, ".:>"); i >= 0 {
		r = r[i+1:]
	}
	return strings.TrimLeft(r, "$")
}

func httpReceiver(recv string) bool {
	r := strings.ToLower(recv)
	// Laravel's facade, whatever is chained on it: Http::withToken($t)->post.
	if strings.HasPrefix(r, "http::") || r == "http" {
		return true
	}
	if i := strings.LastIndexAny(r, ".:>"); i >= 0 {
		r = r[i+1:]
	}
	r = strings.TrimLeft(r, "$_")
	if shortClients[r] {
		return true
	}
	for _, w := range httpReceiverWords {
		if strings.Contains(r, w) {
			return true
		}
	}
	return false
}

// clientBindings find variables bound to an HTTP client instance, so a call
// on one counts whatever the variable is named: `s = requests.Session()`,
// `async with aiohttp.ClientSession() as s`, `let c = reqwest::Client::new()`,
// `$g = new \GuzzleHttp\Client()`. Recognising the receiver by its name
// alone missed every client held in a short variable.
var clientBindings = map[string][]*regexp.Regexp{
	"python": {
		regexp.MustCompile(`\b(\w+)\s*=\s*(?:requests\.Session|requests\.session|httpx\.(?:Async)?Client|aiohttp\.ClientSession|ClientSession|AsyncClient)\s*\(`),
		regexp.MustCompile(`\bwith\s+(?:requests\.Session|httpx\.(?:Async)?Client|aiohttp\.ClientSession|ClientSession|AsyncClient)\s*\([^)]*\)\s+as\s+(\w+)`),
	},
	"rust": {
		regexp.MustCompile(`\blet\s+(?:mut\s+)?(\w+)\s*(?::\s*[\w:]+\s*)?=\s*reqwest::(?:blocking::)?Client(?:Builder)?::(?:new|builder)\b`),
	},
	"php": {
		regexp.MustCompile(`(\$\w+)\s*=\s*new\s+\\?(?:GuzzleHttp\\)?Client\s*\(`),
	},
	"java": {
		regexp.MustCompile(`\b(\w+)\s*=\s*(?:new\s+RestTemplate\s*\(|WebClient\s*\.\s*(?:create|builder)\s*\(|HttpClient\s*\(|new\s+OkHttpClient\s*\()`),
	},
	"ruby": {
		regexp.MustCompile(`\b(\w+)\s*=\s*(?:Faraday\.new|Net::HTTP\.new|HTTPClient\.new)\b`),
	},
}

// boundClients returns the variables of the file bound to an HTTP client.
func boundClients(lang string, lines []string) map[string]bool {
	res := clientBindings[lang]
	if len(res) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, l := range lines {
		for _, re := range res {
			for _, m := range re.FindAllStringSubmatch(l, -1) {
				out[strings.TrimLeft(m[1], "$")] = true
			}
		}
	}
	return out
}

func extractRuleClients(lang string, lines []string) []Call {
	rules := rulesFor(lang)
	if len(rules) == 0 {
		return nil
	}
	bound := boundClients(lang, lines)
	var out []Call
	seen := map[int]bool{} // one call per line: the first rule that matches wins
	for i, line := range lines {
		if isComment(line) || isHashComment(lang, line) {
			continue
		}
		for _, r := range rules {
			if seen[i] {
				break
			}
			for _, m := range r.re.FindAllStringSubmatchIndex(line, -1) {
				if inString(line, m[0]) {
					continue
				}
				recv, verbName := "", ""
				for gi, name := range r.re.SubexpNames() {
					if m[2*gi] < 0 {
						continue
					}
					switch name {
					case "recv":
						recv = line[m[2*gi]:m[2*gi+1]]
					case "verb":
						verbName = line[m[2*gi]:m[2*gi+1]]
					}
				}
				if r.re.SubexpIndex("recv") >= 0 && !httpReceiver(recv) && !bound[boundName(recv)] {
					continue
				}
				rest := line[m[1]:]
				if strings.TrimSpace(rest) == "" && i+1 < len(lines) {
					// The arguments start on the next line: `client.post(\n  f"..."`.
					rest = lines[i+1]
				}
				args := splitArgs(rest)
				method, urlArg := "", r.urlArg
				switch {
				case r.methodArg:
					if len(args) > 0 {
						method = methodFromArg(args[0])
					}
					urlArg = 1
				case r.verbs != nil:
					method = r.verbs[verbName]
				case r.ahead:
					method = verbAhead(lines, i, r.defaultVerb)
				case r.defaultVerb != "":
					method = r.defaultVerb
				default: // exchange(url, HttpMethod.X, ...)
					if len(args) > 1 {
						method = methodFromArg(args[1])
					}
				}
				if len(args) <= urlArg {
					continue
				}
				if r.absoluteOnly && !strings.Contains(args[urlArg], "http://") && !strings.Contains(args[urlArg], "https://") {
					continue
				}
				path, dynamic, ok := templateURL(args[urlArg])
				if lang == "php" {
					if p, pok := concatPath(args[urlArg], true); pok {
						path, dynamic, ok = p, false, true
					}
				}
				if !ok {
					continue
				}
				out = append(out, newCall(method, path, dynamic, r.client, i+1))
				seen[i] = true
				break
			}
		}
	}
	return out
}

// feignMapping reads the request a Spring Cloud OpenFeign client method makes:
// in an interface annotated @FeignClient, a mapping annotation is an outbound
// call, not a route this service serves.
var (
	feignClientAnno = regexp.MustCompile(`@FeignClient\b`)
	feignMapping    = regexp.MustCompile(`@(Get|Post|Put|Patch|Delete|Request)Mapping\s*\(\s*(?:(?:value|path)\s*=\s*)?"([^"]*)"`)
	feignTypePath   = regexp.MustCompile(`@FeignClient\s*\([^)]*\bpath\s*=\s*"([^"]*)"`)
)

func extractFeign(src string, lines []string) []Call {
	if !feignClientAnno.MatchString(src) {
		return nil
	}
	base := ""
	if m := feignTypePath.FindStringSubmatch(src); m != nil {
		base = strings.TrimRight(m[1], "/")
	}
	var out []Call
	for i, line := range lines {
		m := feignMapping.FindStringSubmatch(line)
		if m == nil || isComment(line) {
			continue
		}
		verb := strings.ToUpper(m[1])
		if verb == "REQUEST" {
			verb = ""
		}
		p := base + "/" + strings.TrimLeft(m[2], "/")
		out = append(out, newCall(verb, p, false, ClientJavaHTTP, i+1))
	}
	return out
}

// methodFromArg reads an HTTP verb from an argument: "POST", 'post',
// HttpMethod.POST, HttpMethod.Post, :post.
func methodFromArg(arg string) string {
	a := strings.TrimSpace(arg)
	if lit, dyn := literalArg(a); !dyn && lit != "" {
		return verbOrEmpty(lit)
	}
	a = strings.TrimPrefix(a, ":")
	if i := strings.LastIndexByte(a, '.'); i >= 0 {
		a = a[i+1:]
	}
	return verbOrEmpty(a)
}

func isHashComment(lang, line string) bool {
	if lang != "python" && lang != "ruby" && lang != "php" {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(line), "#")
}

var (
	// {expr}, ${expr}, #{expr} inside a template.
	tmplPlaceholder = regexp.MustCompile(`\$?#?\{[^{}]*\}`)
	// PHP's "$var" and "{$var}" interpolation.
	phpVar = regexp.MustCompile(`\$[A-Za-z_]\w*(?:->\w+)*`)
)

// concatPath reads a URL built by concatenation — "/api/users/" + id,
// baseUrl + "/api/x/" + id + "/items", `/api/users/${id}`, or PHP's
// "/api/users/" . $id — into the path a route declares, each operand that is
// not a literal becoming {p}, the same form an f-string's placeholder takes.
// A leading operand that is not a literal is the base URL and is dropped.
// ok is false unless the whole argument is literals and operands joined by
// the operator and the result is a path.
func concatPath(arg string, phpDot bool) (string, bool) {
	ops := splitConcat(strings.TrimSpace(arg), phpDot)
	if len(ops) == 0 {
		return "", false
	}
	var b strings.Builder
	literals := 0
	for i, op := range ops {
		op = strings.TrimSpace(op)
		if op == "" {
			return "", false
		}
		if lit, ok := concatLiteral(op); ok {
			b.WriteString(lit)
			literals++
			continue
		}
		if i == 0 {
			continue // the base URL
		}
		if !strings.HasSuffix(b.String(), "{p}") {
			b.WriteString("{p}")
		}
	}
	if literals == 0 {
		return "", false
	}
	body := b.String()
	if i := strings.Index(body, "://"); i >= 0 {
		rest := body[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			body = rest[j:]
		} else {
			body = "/"
		}
	}
	p, _, ok := normalisePath(body)
	return p, ok
}

// concatLiteral reads one quoted operand: '...' or "..." whole, or a JS
// template with each ${...} as {p}.
func concatLiteral(op string) (string, bool) {
	if len(op) < 2 {
		return "", false
	}
	q := op[0]
	if (q != '"' && q != '\'' && q != '`') || op[len(op)-1] != q {
		return "", false
	}
	body := op[1 : len(op)-1]
	if strings.IndexByte(body, q) >= 0 && !strings.Contains(body, "\\") {
		return "", false // two literals glued, not one
	}
	if q == '`' {
		body = tmplPlaceholder.ReplaceAllString(body, "{p}")
	}
	return body, true
}

// splitConcat splits s at its top-level concatenation operators: '+', or
// PHP's '.', outside quotes and brackets. nil when s holds none and is not
// a lone template literal.
func splitConcat(s string, phpDot bool) []string {
	var parts []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '+', '.':
			if depth != 0 || (c == '.' && !phpDot) {
				continue
			}
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	if len(parts) == 1 && (!strings.HasPrefix(s, "`") || !strings.Contains(s, "${")) {
		return nil
	}
	return parts
}

// templateURL reduces a URL argument to the path a route would declare.
//
// ok is false when the argument cannot be a URL — `session.get(User, 1)` — so
// the call is not reported at all. dynamic is true when part of the target is
// unknown beyond its host: a bare variable (`client.get(url)`), or a
// concatenation that continues past the last literal.
func templateURL(arg string) (path string, dynamic, ok bool) {
	a := strings.TrimSpace(arg)
	// A URL wrapped in its type's constructor: URI("..."), URI.parse(...),
	// URI.create(...), new URL(...), new Uri(...), Rust's format!("{}/x", base).
	for _, w := range []string{"format!(", "URI.create(", "URI.parse(", "URI(", "new URL(", "URL(", "new Uri(", "Uri(", "URI::parse(", "Url::parse("} {
		if strings.HasPrefix(a, w) {
			if inner := splitArgs(a[len(w):]); len(inner) > 0 {
				a = strings.TrimSpace(inner[0])
			}
			break
		}
	}
	// Keyword arguments: url="...", uri = "..."
	if i := strings.IndexByte(a, '='); i > 0 && !strings.ContainsAny(a[:i], "\"'`(") && i+1 < len(a) && a[i+1] != '=' {
		key := strings.ToLower(strings.TrimSpace(a[:i]))
		if key != "url" && key != "uri" && key != "path" && key != "endpoint" {
			return "", false, false
		}
		a = strings.TrimSpace(a[i+1:])
	}
	// "/api/users/" + id, baseUrl + "/api/x/" + id: every operand that is
	// not a literal is a {p}, wherever it sits. Reading only up to the first
	// literal gave "/api/users/" for the first, which then bound to the list
	// route GET /api/users at high confidence.
	if p, ok := concatPath(a, false); ok {
		return p, false, true
	}
	// `BASE_URL + "/api/x"` / `baseUrl + "/api/x/" + id`: the base is a host.
	if j := strings.IndexByte(a, '+'); j > 0 && !strings.ContainsAny(a[:j], "\"'`") {
		lit, dyn := literalArg(a[j+1:])
		if lit == "" {
			return "", true, isURLish(a[:j])
		}
		if dyn {
			lit = strings.TrimRight(lit, "/") + "/{p}"
		}
		return normalisePath(lit)
	}
	// Template prefixes: f"..." (Python), $"..." and $@"..." (C#), r"..."
	// (Python raw), b"..." never names a URL.
	body, quoted := "", false
	for _, p := range []string{"f\"", "f'", "F\"", "F'", "rf\"", "fr\"", "$\"", "$@\"", "@$\"", "@\"", "r\"", "r'", "\"", "'", "`"} {
		if strings.HasPrefix(a, p) {
			q := p[len(p)-1]
			rest := a[len(p):]
			end := strings.IndexByte(rest, q)
			if end < 0 {
				body = rest
			} else {
				body = rest[:end]
			}
			quoted = true
			break
		}
	}
	if !quoted {
		// A variable or an expression: a call, but to a target this scan
		// cannot read. Reported only when the name says it holds a URL.
		return "", true, isURLish(a)
	}
	// Drop a leading placeholder (the base URL) and an absolute URL's host.
	if loc := tmplPlaceholder.FindStringIndex(body); loc != nil && loc[0] == 0 {
		body = body[loc[1]:]
	} else if strings.HasPrefix(body, "$") {
		if loc := phpVar.FindStringIndex(body); loc != nil && loc[0] == 0 {
			body = body[loc[1]:]
		}
	}
	if i := strings.Index(body, "://"); i >= 0 {
		rest := body[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			body = rest[j:]
		} else {
			body = "/"
		}
	}
	body = tmplPlaceholder.ReplaceAllString(body, "{p}")
	body = phpVar.ReplaceAllString(body, "{p}")
	if !strings.HasPrefix(body, "/") {
		return "", false, false
	}
	return normalisePath(body)
}

func normalisePath(p string) (string, bool, bool) {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if !strings.HasPrefix(p, "/") {
		return "", false, false
	}
	return p, false, true
}

// isURLish: a variable whose name says it holds a URL or path.
func isURLish(expr string) bool {
	e := strings.ToLower(strings.TrimSpace(expr))
	if i := strings.LastIndexAny(e, ".>"); i >= 0 {
		e = e[i+1:]
	}
	return strings.Contains(e, "url") || strings.Contains(e, "uri") || strings.Contains(e, "endpoint")
}

// verbAhead reads the verb a request states on its own line or the next few:
// java.net.http's .POST(...)/.method("PUT", ...), HttpURLConnection's
// setRequestMethod, .NET's .Method = "POST", urllib's method="POST", curl's
// CURLOPT_CUSTOMREQUEST/CURLOPT_POST, Node's method: 'POST'.
var verbAheadRe = regexp.MustCompile(`\.(GET|POST|PUT|DELETE|PATCH)\s*\(|\.method\s*\(\s*"(\w+)"|setRequestMethod\s*\(\s*"(\w+)"|\.Method\s*=\s*(?:"(\w+)"|HttpMethod\.(\w+)|WebRequestMethods\.Http\.(\w+))|\bmethod\s*[=:]\s*["'](\w+)["']|CURLOPT_CUSTOMREQUEST\s*,\s*["'](\w+)["']|(CURLOPT_POST)\b`)

const verbAheadLines = 6

func verbAhead(lines []string, at int, fallback string) string {
	for i := at; i < len(lines) && i <= at+verbAheadLines; i++ {
		// A request's verb is stated within its own statement or builder
		// chain; a blank line or the next definition ends the search, so a
		// method="POST" in the function below is not read as this call's.
		if i > at && endsLookahead(lines[i]) {
			break
		}
		m := verbAheadRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		for _, g := range m[1:] {
			if g == "" {
				continue
			}
			if g == "CURLOPT_POST" {
				return "POST"
			}
			if v := verbOrEmpty(g); v != "" {
				return v
			}
		}
	}
	return fallback
}

var nextDefinition = regexp.MustCompile(`^\s*(?:async\s+def|def|class|function|func|fn|sub|public|private|protected|internal|static|export)\b`)

func endsLookahead(line string) bool {
	return strings.TrimSpace(line) == "" || nextDefinition.MatchString(line)
}
