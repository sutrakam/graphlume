package api

import (
	"sort"
	"strings"
	"testing"
)

func sigs(calls []Call) []string {
	var out []string
	for _, c := range calls {
		m := c.Method
		if m == "" {
			m = "ANY"
		}
		p := c.Path
		if c.Dynamic {
			p += "<dyn>"
		}
		out = append(out, m+" "+p)
	}
	sort.Strings(out)
	return out
}

func expectCalls(t *testing.T, path, src string, want ...string) {
	t.Helper()
	got := sigs(ExtractCalls(path, []byte(src)))
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got %q\nwant %q", path, got, want)
	}
}

func TestPythonClientCalls(t *testing.T) {
	expectCalls(t, "app/clients/users.py", `
import httpx, requests

async def fetch_user(uid):
    async with httpx.AsyncClient() as client:
        r = await client.get(f"{settings.USER_SERVICE_URL}/api/users/{uid}")
    return r

def create(payload):
    return requests.post(USERS_URL + "/api/users", json=payload)

def remove(uid):
    return self._client.request("DELETE", f"/api/users/{uid}/sessions")

def raw(url):
    return http_client.get(url)

def notify():
    return requests.post(
        f"{BASE}/api/notifications/send?x=1",
        json={})

async def orm(session, User):
    return await session.get(User, 1)   # SQLAlchemy, not HTTP

def cache():
    return redis_client.get("session-key")   # not a URL
`,
		"GET /api/users/{p}",
		"POST /api/users",
		"DELETE /api/users/{p}/sessions",
		"GET <dyn>",
		"POST /api/notifications/send",
	)
}

func TestPythonCallsInTestsAreNotDependencies(t *testing.T) {
	expectCalls(t, "app/tests/test_users.py", `
def test_get(client):
    client.get("/api/users/1")
`)
}

func TestJavaAndKotlinClientCalls(t *testing.T) {
	expectCalls(t, "src/main/java/a/UserClient.java", `
class UserClient {
  User get(long id) { return restTemplate.getForObject(baseUrl + "/api/users/" + id, User.class); }
  void make(User u) { restTemplate.postForEntity("http://user-service/api/users", u, Void.class); }
  void move(long id) { restTemplate.exchange(usersUrl + "/api/users/move", HttpMethod.PUT, req, Void.class); }
  Mono<User> w(long id) { return webClient.get().uri("/api/users/{id}", id).retrieve().bodyToMono(User.class); }
  Object cached() { return cache.get("key"); }
}
`,
		"GET /api/users/{p}",
		"POST /api/users",
		"PUT /api/users/move",
		"GET /api/users/{p}",
	)
	expectCalls(t, "src/main/java/a/Feign.java", `
@FeignClient(name = "user-service", path = "/api/users")
public interface UsersApi {
  @GetMapping("/{id}") User get(@PathVariable long id);
  @PostMapping User create(User u);
  @DeleteMapping(value = "/{id}") void delete(@PathVariable long id);
}
`,
		"GET /api/users/{id}",
		"DELETE /api/users/{id}",
	)
	expectCalls(t, "src/main/kotlin/a/Client.kt", `
suspend fun load(id: Long) = httpClient.get("$base/api/users/$id")
`, "GET /api/users/{p}")
}

func TestDotnetRubyPhpRustClientCalls(t *testing.T) {
	expectCalls(t, "Services/UserClient.cs", `
public async Task<User> Get(int id) => await _httpClient.GetFromJsonAsync<User>($"{_base}/api/users/{id}");
public Task Create(User u) => _httpClient.PostAsJsonAsync("/api/users", u);
var req = new HttpRequestMessage(HttpMethod.Delete, "/api/users/1");
var v = _cache.GetAsync("k");
`,
		"GET /api/users/{p}",
		"POST /api/users",
		"DELETE /api/users/1",
	)
	expectCalls(t, "app/services/user_client.rb", `
def get(id)
  HTTParty.get("#{BASE}/api/users/#{id}")
end
def make
  conn.post("/api/users")
end
`, "GET /api/users/{p}", "POST /api/users")
	expectCalls(t, "app/Services/UserClient.php", `
$r = Http::withToken($t)->post('/api/users', $data);
$r = $this->client->request('GET', "/api/users/{$id}");
$r = $this->cache->get('key');
`, "POST /api/users", "GET /api/users/{p}")
	expectCalls(t, "src/client.rs", `
let r = client.get(format!("{}/api/users/{}", base, id)).send().await?;
let r = reqwest::get("https://users.internal/api/users").await?;
`, "GET /api/users", "GET /api/users/{p}")
}

func TestCoreLibraryClientCalls(t *testing.T) {
	expectCalls(t, "src/main/java/a/Core.java", `
HttpRequest req = HttpRequest.newBuilder(URI.create(base + "/api/orders"))
    .header("Content-Type", "application/json")
    .POST(BodyPublishers.ofString(json))
    .build();
HttpURLConnection c = (HttpURLConnection) new URL("http://users/api/users/1").openConnection();
c.setRequestMethod("DELETE");
URL plain = new URL("http://users/api/health");
`, "POST /api/orders", "DELETE /api/users/1", "GET /api/health")
	expectCalls(t, "app/legacy.py", `
from urllib.request import urlopen, Request
def a():
    return urlopen(f"{BASE}/api/reports/daily")
def b():
    req = Request(BASE_URL + "/api/reports", data=b, method="POST")
def c():
    conn = http.client.HTTPConnection("users")
    conn.request("PATCH", "/api/users/7")
`, "GET /api/reports/daily", "POST /api/reports", "PATCH /api/users/7")
	expectCalls(t, "src/core.js", `
https.get("https://api.example.com/v1/rates", (res) => {});
const req = http.request("http://users/api/users", { method: 'POST' });
got.post("/api/events", { json });
forgot.get("password");
`, "GET /v1/rates", "POST /api/users", "POST /api/events")
	expectCalls(t, "Legacy/Client.cs", `
var s = webClient.DownloadString("http://users/api/users");
webClient.UploadString(baseUrl + "/api/users", "POST", body);
var r = WebRequest.Create("http://users/api/users/1");
r.Method = "DELETE";
`, "GET /api/users", "POST /api/users", "DELETE /api/users/1")
	expectCalls(t, "lib/legacy.rb", `
res = Net::HTTP.get(URI("#{BASE}/api/users"))
req = Net::HTTP::Post.new("/api/users")
`, "GET /api/users", "POST /api/users")
	expectCalls(t, "src/Legacy.php", `
$ch = curl_init("http://users/api/users");
curl_setopt($ch, CURLOPT_CUSTOMREQUEST, "PUT");
$cfg = file_get_contents("/etc/app.json");
$x = file_get_contents("https://users/api/users/1");
`, "PUT /api/users", "GET /api/users/1")
	expectCalls(t, "src/legacy.rs", `
let r = ureq::post("http://users/api/users").send_json(body)?;
`, "POST /api/users")
}
