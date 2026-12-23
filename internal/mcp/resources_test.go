package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/policy"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/slice"
	"github.com/sutrakam/graphlume/internal/store"
)

func withPolicy(p policy.Policy) fullOption { return func(d *Deps) { d.Config.Policy = p } }

func readResource(t *testing.T, sess *sdk.ClientSession, uri string) (*sdk.ReadResourceResult, []byte) {
	t.Helper()
	res, err := sess.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if len(res.Contents) != 1 || res.Contents[0].URI != uri || res.Contents[0].MIMEType != "application/json" {
		t.Fatalf("read %s: contents %+v", uri, res.Contents)
	}
	return res, []byte(res.Contents[0].Text)
}

// TestResourcesListTheDenyListAndThePolicy: every profile lists the three
// resources, compact included, and adds no tool for them.
func TestResourcesListTheDenyListAndThePolicy(t *testing.T) {
	parallelTest(t)
	for _, p := range []config.MCPProfile{config.MCPCompact, config.MCPMinimal, config.MCPFull} {
		fs := newFullServer(t, seedChain, withProfile(p))
		res, err := fs.sess.ListResources(context.Background(), nil)
		if err != nil {
			t.Fatalf("%s: list resources: %v", p, err)
		}
		var uris []string
		for _, r := range res.Resources {
			uris = append(uris, r.URI)
			if r.Description == "" || r.MIMEType != "application/json" {
				t.Errorf("%s: %s has no description or is not JSON: %+v", p, r.URI, r)
			}
		}
		if want := []string{resourceDenyList, resourcePolicy, resourceStatus}; !reflect.DeepEqual(uris, want) {
			t.Errorf("%s: resources %v, want %v", p, uris, want)
		}
	}
	compact := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	if tools := compact.srv.Tools(); len(tools) != 1 || tools[0] != "graphlume" {
		t.Errorf("resources added a tool to compact: %v", tools)
	}
}

// TestDenyListResourceServesTheClassifiers: the deny list is the
// secret-bearing rules of internal/security and the do_not_read rules of the
// generated-file classifier, as the code holds them, with the index's files
// not to read: the same list, by the same function, context's stable block
// carries.
func TestDenyListResourceServesTheClassifiers(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedScope)
	res, raw := readResource(t, fs.sess, resourceDenyList)
	var got DenyList
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	if !reflect.DeepEqual(got.SecretBearing, security.SecretBearingRules()) {
		t.Errorf("secret_bearing is not the classifier's rules:\n%+v", got.SecretBearing)
	}
	if !reflect.DeepEqual(got.DoNotRead.Rules, slice.DoNotReadRules()) {
		t.Errorf("do_not_read rules are not the classifier's rules:\n%+v", got.DoNotRead.Rules)
	}
	want := []string{"api/billing.pb.go (ext:.pb.go)", "data/huge.json (size:>250KB)", "web/package-lock.json (lockfile:package-lock.json)"}
	if !reflect.DeepEqual(got.DoNotRead.Files, want) || got.DoNotRead.FilesTotal != 3 || got.DoNotRead.Unresolved != "" {
		t.Errorf("do_not_read files = %v (total %d, unresolved %q), want %v", got.DoNotRead.Files, got.DoNotRead.FilesTotal, got.DoNotRead.Unresolved, want)
	}
	if got.IndexRevision == 0 {
		t.Error("the deny list does not say which index its files come from")
	}
	// The files change with every re-index, which serve runs on each edit,
	// and they describe one private repository.
	if res.TTLMs != 0 || res.CacheScope != "private" {
		t.Errorf("cache fields = ttlMs %d, cacheScope %q; want 0 and private", res.TTLMs, res.CacheScope)
	}

	_, again := readResource(t, fs.sess, resourceDenyList)
	if string(again) != string(raw) {
		t.Errorf("two reads of one index differ:\n%s\n%s", raw, again)
	}
}

// TestDenyListWithoutAnIndexIsUnresolved: with no index the rules are still
// served, and the files are unresolved, not an empty list that reads as
// "nothing to avoid".
func TestDenyListWithoutAnIndexIsUnresolved(t *testing.T) {
	parallelTest(t)
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv, err := New(Deps{Registry: registry.New(db), Config: config.Defaults()})
	if err != nil {
		t.Fatal(err)
	}
	_, raw := readResource(t, connectTo(t, srv), resourceDenyList)
	var got DenyList
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.SecretBearing.Names) == 0 || got.DoNotRead.Unresolved == "" || got.DoNotRead.Files != nil {
		t.Fatalf("deny list without an index:\n%s", raw)
	}
}

// TestPolicyResourceServesTheActiveRules: the policy resource is the policy:
// block the server runs with, each configured rule with its SARIF id, in the
// catalogue's order.
func TestPolicyResourceServesTheActiveRules(t *testing.T) {
	parallelTest(t)
	limit := policy.MaxOutDegree{Scope: "svc", Limit: 40}
	active := policy.Policy{
		ForbidEdge:   []policy.ForbidEdge{{Name: "no store from api", From: "api/**", To: "svc/**"}},
		MaxOutDegree: &limit,
	}
	fs := newFullServer(t, seedChain, withPolicy(active))
	res, raw := readResource(t, fs.sess, resourcePolicy)
	var got PolicyRules
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	var names, ids []string
	for _, r := range got.Rules {
		names = append(names, r.Name)
		ids = append(ids, r.ID)
		if r.Summary == "" {
			t.Errorf("rule %s has no summary", r.Name)
		}
	}
	if !reflect.DeepEqual(names, []string{policy.RuleMaxOutDegree, policy.RuleForbidEdge}) ||
		!reflect.DeepEqual(ids, []string{policy.RuleID(policy.RuleMaxOutDegree), policy.RuleID(policy.RuleForbidEdge)}) {
		t.Errorf("rules %v %v", names, ids)
	}
	if !reflect.DeepEqual(got.Policy, active) {
		t.Errorf("policy block = %+v, want %+v", got.Policy, active)
	}
	if res.CacheScope != "private" || res.TTLMs != policyResourceTTLMs {
		t.Errorf("cache fields = ttlMs %d, cacheScope %q", res.TTLMs, res.CacheScope)
	}

	empty := newFullServer(t, seedChain)
	_, raw = readResource(t, empty.sess, resourcePolicy)
	var none PolicyRules
	if err := json.Unmarshal(raw, &none); err != nil {
		t.Fatal(err)
	}
	if none.Rules == nil || len(none.Rules) != 0 || !strings.Contains(none.Note, "no policy: block") {
		t.Errorf("no policy:\n%s", raw)
	}
}

func TestUnknownResourceIsNotFound(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	if _, err := fs.sess.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: "graphlume://conventions"}); err == nil {
		t.Fatal("an unknown resource was read")
	}
}

// TestResourceDocumentsAreReachableThroughOverview: a client without
// resource support reads the same two documents through a tool. overview,
// which every profile exposes (compact as action: overview), carries them
// in its structured result and names them in its notes.
func TestResourceDocumentsAreReachableThroughOverview(t *testing.T) {
	parallelTest(t)
	limit := policy.MaxOutDegree{Scope: "svc", Limit: 40}
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPCompact} {
		fs := newFullServer(t, seedScope, withProfile(p), withPolicy(policy.Policy{MaxOutDegree: &limit}))
		tool, args := "overview", map[string]any{}
		if p == config.MCPCompact {
			tool, args = "graphlume", map[string]any{"action": "overview"}
		}
		res := callTool(t, fs.sess, tool, args)
		if res.IsError {
			t.Fatalf("%s: overview failed:\n%s", p, resultText(res))
		}
		var r struct {
			Rules struct {
				DenyList json.RawMessage `json:"deny_list"`
				Policy   json.RawMessage `json:"policy"`
			} `json:"rules"`
		}
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		for uri, inTool := range map[string]json.RawMessage{resourceDenyList: r.Rules.DenyList, resourcePolicy: r.Rules.Policy} {
			_, inResource := readResource(t, fs.sess, uri)
			var a, b any
			if err := json.Unmarshal(inTool, &a); err != nil {
				t.Fatalf("%s: overview carries no %s: %v", p, uri, err)
			}
			if err := json.Unmarshal(inResource, &b); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(a, b) {
				t.Errorf("%s: overview's copy of %s differs:\n%s\n%s", p, uri, inTool, inResource)
			}
		}
		text := resultText(res)
		for _, want := range []string{resourceDenyList, resourcePolicy, "3 indexed file(s) not to read", "max_out_degree"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: overview's text does not say %q:\n%s", p, want, text)
			}
		}
	}
}

// TestResourceTemplatesListed: symbol and outline are templates, read through
// the same handlers as the tools, and status is a plain resource.
func TestResourceTemplatesListed(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "svc"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package svc\n\nfunc entry() {}\n"
	if err := os.WriteFile(filepath.Join(root, "svc", "flow.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := newFullServer(t, seedChain, func(d *Deps) { d.Config.RepoRoot = root })
	res, err := fs.sess.ListResourceTemplates(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res.ResourceTemplates {
		got = append(got, r.URITemplate)
	}
	want := []string{resourceOutlineTemplate, resourceSymbolTemplate}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("templates %v, want %v", got, want)
	}
	for uri, needle := range map[string]string{
		"graphlume://symbol/entry":        "entry",
		"graphlume://outline/svc/flow.go": "entry",
		resourceStatus:                    "testproj",
	} {
		r, err := fs.sess.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("read %s: %v", uri, err)
		}
		if len(r.Contents) != 1 || !strings.Contains(r.Contents[0].Text, needle) {
			t.Errorf("read %s: %+v lacks %q", uri, r.Contents, needle)
		}
	}
}

type changedRefresher struct{}

func (changedRefresher) Refresh(context.Context) RefreshOutcome {
	return RefreshOutcome{Refreshed: []string{"svc/flow.go"}}
}

// TestResourcesUpdatedAfterRefresh: a client subscribed to status and to a
// file's outline is told when a refresh re-indexed that file.
func TestResourcesUpdatedAfterRefresh(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, func(d *Deps) { d.Refresher = changedRefresher{} })
	got := make(chan string, 8)
	client := sdk.NewClient(&sdk.Implementation{Name: "sub", Version: "1"}, &sdk.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, r *sdk.ResourceUpdatedNotificationRequest) {
			got <- r.Params.URI
		},
	})
	ct, st := sdk.NewInMemoryTransports()
	go func() { _ = fs.srv.Run(context.Background(), st) }()
	sess, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	for _, u := range []string{resourceStatus, "graphlume://outline/svc/flow.go"} {
		if err := sess.Subscribe(context.Background(), &sdk.SubscribeParams{URI: u}); err != nil {
			t.Fatalf("subscribe %s: %v", u, err)
		}
	}
	// The server may still be processing the client's initialized
	// notification when the first call arrives and drop what it sends then,
	// so ask again until the notifications come.
	seen := map[string]bool{}
	deadline := time.After(5 * time.Second)
	for len(seen) < 2 {
		if _, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "overview"}); err != nil {
			t.Fatal(err)
		}
		select {
		case u := <-got:
			seen[u] = true
		case <-time.After(200 * time.Millisecond):
		case <-deadline:
			t.Fatalf("notified %v, want status and outline", seen)
		}
	}
}
