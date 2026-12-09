package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// portalExportFixture is a small service with routes, handlers, tables and
// column facts, plus the things an export must not carry: a secrets/ package
// a handler calls, an .env file and a route whose path holds a URL.
func portalExportFixture(t *testing.T) string {
	t.Helper()
	root := writeFixture(t, map[string]string{
		"go.mod": "module example.com/shop\n\ngo 1.22\n",
		"api/routes.go": `package api

import (
	"database/sql"
	"net/http"

	"example.com/shop/secrets"
	"example.com/shop/store"
)

var db *sql.DB

func Register(mux *http.ServeMux) {
	mux.HandleFunc("/orders", CreateOrder)
	mux.HandleFunc("/docs/https://example.com/spec", Spec)
}

func CreateOrder(w http.ResponseWriter, r *http.Request) {
	key := secrets.SigningKey()
	store.SaveOrder(db, key)
	audit(r)
}

func Spec(w http.ResponseWriter, r *http.Request) { audit(r) }

func audit(r *http.Request) { store.LogAccess(db) }
`,
		"store/orders.go": `package store

import "database/sql"

func SaveOrder(db *sql.DB, key string) {
	db.Exec("INSERT INTO orders (id, signature) VALUES (1, ?)", key)
}

func LogAccess(db *sql.DB) {
	db.Query("SELECT id FROM orders")
	db.Exec("INSERT INTO access_log (at) VALUES (now())")
}
`,
		"secrets/keys.go": `package secrets

func SigningKey() string { return loadVault() }

func loadVault() string { return "" }
`,
		"db/schema.sql": "CREATE TABLE orders (\n  id BIGINT PRIMARY KEY,\n  signature TEXT NOT NULL\n);\n" +
			"CREATE TABLE access_log (\n  at TIMESTAMP NOT NULL\n);\n",
		".env": "API_TOKEN=abc\n",
	})
	// The fixture is not a git checkout, so stamp a revision for the header
	// to name.
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var runID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if err := registry.New(db).StampGitRevision(ctx, runID, "4f1c2ab9d0e7"); err != nil {
		t.Fatal(err)
	}
	return root
}

// exportCase is one view, drawn at the place where it has something to draw.
type exportCase struct{ view, at string }

var exportCases = []exportCase{
	{"map", ""}, {"cluster", ""}, {"pipeline", ""}, {"radial", "CreateOrder"},
	{"sequence", "CreateOrder"}, {"tables", ""}, {"pipeline", "CreateOrder"}, {"radial", "api/"},
}

func exportView(t *testing.T, root string, c exportCase, svg bool) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "view.html")
	args := []string{"ui", "export", "--view", c.view, "--out", out}
	if c.at != "" {
		args = append(args, "--at", c.at)
	}
	if svg {
		args = append(args, "--svg")
	}
	if msg, err := run(t, root, args...); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sha256Source(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// TestPortalExportSelfContained: every view, as a page and as an SVG, is one
// file that names no address, loads nothing, runs only its own hashed script,
// and parses as what it claims to be. Its header names the revision and the
// confidence legend.
func TestPortalExportSelfContained(t *testing.T) {
	parallelTest(t)
	root := portalExportFixture(t)
	for _, c := range exportCases {
		page := exportView(t, root, c, false)
		name := c.view + "@" + c.at
		for _, scheme := range []string{"http://", "https://", "HTTP://", "HTTPS://"} {
			if bytes.Contains(page, []byte(scheme)) {
				t.Errorf("%s: the page contains %q", name, scheme)
			}
		}
		for _, bad := range []string{"@import", "fetch(", "XMLHttpRequest", "WebSocket", "EventSource", "sendBeacon", "import(", "eval("} {
			if bytes.Contains(page, []byte(bad)) {
				t.Errorf("%s: the page contains %q", name, bad)
			}
		}
		if n, fragments := bytes.Count(page, []byte("url(")), bytes.Count(page, []byte("url(#")); n != fragments {
			t.Errorf("%s: %d url() references, only %d of them to the page itself", name, n, fragments)
		}
		text := checkExportPage(t, name, page)
		// The route whose path holds a URL is still shown, as text a browser
		// reads back exactly; only its bytes stop looking like an address.
		if c.view == "pipeline" && c.at == "" && !strings.Contains(text, "/docs/https://example.com/spec") {
			t.Errorf("%s: the route named with a URL is missing from the page's text", name)
		}

		svg := exportView(t, root, c, true)
		const ns = `xmlns="http://www.w3.org/2000/svg"`
		if bytes.Count(svg, []byte(ns)) != 1 {
			t.Errorf("%s: the SVG does not declare its namespace once", name)
		}
		rest := bytes.Replace(svg, []byte(ns), nil, 1)
		for _, scheme := range []string{"http://", "https://", "<script", "href=\"h", "@import"} {
			if bytes.Contains(rest, []byte(scheme)) {
				t.Errorf("%s: the SVG contains %q outside its namespace", name, scheme)
			}
		}
		checkExportSVG(t, name, svg)
	}
}

// checkExportPage parses the page as a browser would and checks what it can
// load and run.
func checkExportPage(t *testing.T, name string, page []byte) string {
	t.Helper()
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		t.Fatalf("%s: the page does not parse: %v", name, err)
	}
	var scripts, styles []string
	var policy, text string
	loaders := map[string]bool{"link": true, "iframe": true, "frame": true, "img": true, "image": true, "object": true,
		"embed": true, "base": true, "form": true, "audio": true, "video": true, "source": true, "track": true, "use": true}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			text += n.Data + " "
		}
		if n.Type == html.ElementNode {
			if loaders[n.Data] {
				t.Errorf("%s: the page has a <%s> element", name, n.Data)
			}
			for _, a := range n.Attr {
				key := strings.ToLower(a.Key)
				switch {
				case strings.HasPrefix(key, "on"):
					t.Errorf("%s: <%s> has an inline handler %s, which the policy would refuse", name, n.Data, a.Key)
				case key == "style":
					t.Errorf("%s: <%s> has an inline style, which the policy would refuse", name, n.Data)
				case key == "src" || key == "href" || key == "action" || key == "formaction" || key == "poster" ||
					key == "srcset" || key == "data" || key == "xlink:href" || a.Namespace == "xlink":
					if !strings.HasPrefix(a.Val, "#") {
						t.Errorf("%s: <%s %s=%q> points outside the page", name, n.Data, a.Key, a.Val)
					}
				}
				if n.Data == "meta" && strings.EqualFold(a.Key, "http-equiv") && strings.EqualFold(a.Val, "Content-Security-Policy") {
					for _, c := range n.Attr {
						if c.Key == "content" {
							policy = c.Val
						}
					}
				}
			}
			switch n.Data {
			case "script":
				var b strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					b.WriteString(c.Data)
				}
				scripts = append(scripts, b.String())
			case "style":
				var b strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					b.WriteString(c.Data)
				}
				styles = append(styles, b.String())
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if len(scripts) != 1 || len(styles) != 1 {
		t.Fatalf("%s: want one script and one style block, got %d and %d", name, len(scripts), len(styles))
	}
	for _, want := range []string{
		"default-src 'none'", "connect-src 'none'", "img-src 'none'", "form-action 'none'", "base-uri 'none'",
		"script-src " + sha256Source(scripts[0]), "style-src " + sha256Source(styles[0]),
	} {
		if !strings.Contains(policy, want) {
			t.Errorf("%s: the Content-Security-Policy lacks %q: %q", name, want, policy)
		}
	}
	if strings.Contains(policy, "unsafe-") {
		t.Errorf("%s: the policy allows something unsafe: %q", name, policy)
	}
	for _, want := range []string{"Index revision", "4f1c2ab9d0e7", "exact", "a compiler proved it", "high", "medium", "low"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s: the header does not say %q", name, want)
		}
	}
	return text
}

// checkExportSVG parses the SVG as XML: one stray character from the index
// would stop a viewer drawing it.
func checkExportSVG(t *testing.T, name string, svg []byte) {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(svg))
	root := ""
	text := ""
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%s: the SVG is not well-formed XML: %v", name, err)
		}
		switch v := tok.(type) {
		case xml.StartElement:
			if root == "" {
				root = v.Name.Local
			}
			for _, a := range v.Attr {
				if a.Name.Local == "href" && !strings.HasPrefix(a.Value, "#") {
					t.Errorf("%s: the SVG links to %q", name, a.Value)
				}
			}
		case xml.CharData:
			text += string(v)
		}
	}
	if root != "svg" {
		t.Errorf("%s: the SVG's root element is %q", name, root)
	}
	for _, want := range []string{"Index revision 4f1c2ab9d0e7", "a compiler proved it"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s: the SVG header does not say %q", name, want)
		}
	}
}

// TestPortalExportDeterministic: the same index and flags write the same
// bytes, every time and in every view.
func TestPortalExportDeterministic(t *testing.T) {
	parallelTest(t)
	root := portalExportFixture(t)
	for _, c := range exportCases {
		for _, svg := range []bool{false, true} {
			first := exportView(t, root, c, svg)
			for range 2 {
				if again := exportView(t, root, c, svg); !bytes.Equal(first, again) {
					t.Errorf("%s@%s (svg %v): two exports of one index differ", c.view, c.at, svg)
				}
			}
		}
	}
}

// TestPortalExportExcludesSecretPaths: nothing defined in, read from or
// named after a secret-bearing path reaches the file, the header counts what
// was left out, and --at cannot name one.
func TestPortalExportExcludesSecretPaths(t *testing.T) {
	parallelTest(t)
	root := portalExportFixture(t)

	// The fixture really does reach the secret: the handler calls into it.
	if out, err := run(t, root, "callees", "CreateOrder"); err != nil || !strings.Contains(out, "SigningKey") {
		t.Fatalf("the fixture no longer calls into secrets/: %v\n%s", err, out)
	}

	withheldBy := map[string]bool{}
	for _, c := range exportCases {
		for _, svg := range []bool{false, true} {
			data := string(exportView(t, root, c, svg))
			for _, leak := range []string{"secrets/", "SigningKey", "loadVault", ".env", "API_TOKEN"} {
				if strings.Contains(data, leak) {
					t.Errorf("%s@%s (svg %v): the export carries %q", c.view, c.at, svg, leak)
				}
			}
			if strings.Contains(data, "left out of this export") {
				withheldBy[c.view] = true
			}
		}
	}
	for _, view := range []string{"map", "cluster", "pipeline", "radial", "sequence"} {
		if !withheldBy[view] {
			t.Errorf("the %s view reaches a secret-bearing path and does not say it left something out", view)
		}
	}

	for _, at := range []string{"secrets/", "secrets/keys.go", ".env", "SigningKey"} {
		out := filepath.Join(t.TempDir(), "x.html")
		msg, err := run(t, root, "ui", "export", "--view", "radial", "--at", at, "--out", out)
		if err == nil || !strings.Contains(err.Error(), "secret-bearing") {
			t.Errorf("--at %s: want a refusal naming secret-bearing paths, got %v\n%s", at, err, msg)
		}
		if _, statErr := os.Stat(out); statErr == nil {
			t.Errorf("--at %s: a file was written anyway", at)
		}
	}
}

func TestPortalExportRefusesBadInput(t *testing.T) {
	parallelTest(t)
	root := portalExportFixture(t)
	out := filepath.Join(t.TempDir(), "x.html")
	for _, args := range [][]string{
		{"--view", "nope", "--out", out},
		{"--view", "map", "--at", "CreateOrder", "--out", out},
		{"--view", "map", "--at", "api/routes.go", "--out", out},
		{"--view", "map", "--min-confidence", "certain", "--out", out},
		{"--view", "sequence", "--depth", "0", "--out", out},
		{"--view", "map", "--at", "no/such/dir/", "--out", out},
		{"--view", "map"},
	} {
		if msg, err := run(t, root, append([]string{"ui", "export"}, args...)...); err == nil {
			t.Errorf("%v was accepted:\n%s", args, msg)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a refused export wrote a file")
	}

	// The file is written for its owner alone: it carries the code's structure.
	if msg, err := run(t, root, "ui", "export", "--view", "map", "--out", out); err != nil {
		t.Fatalf("%v\n%s", err, msg)
	}
	if info, err := os.Stat(out); err != nil {
		t.Fatal(err)
	} else if mode := info.Mode().Perm(); mode&0o077 != 0 && runtime.GOOS != "windows" {
		t.Errorf("the export is readable by others: %v", mode)
	}
}
