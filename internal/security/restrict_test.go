package security

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func boolp(b bool) *bool { return &b }

// atLeastAsStrict reports whether a restricts everything b does.
func atLeastAsStrict(a, b Restrictions) bool {
	if b.DownloadsForbidden() && !a.DownloadsForbidden() {
		return false
	}
	if b.RepoBuildForbidden() && !a.RepoBuildForbidden() {
		return false
	}
	if b.AuditRedactionEnforced() && !a.AuditRedactionEnforced() {
		return false
	}
	for _, pair := range [][2]AllowList{{a.ModelSHA256, b.ModelSHA256}, {a.ModelHosts, b.ModelHosts}} {
		strict, loose := pair[0], pair[1]
		if loose.Restricted && !strict.Restricted {
			return false
		}
		if strict.Restricted {
			for _, v := range strict.Values {
				if !loose.Allows(v) {
					return false
				}
			}
		}
	}
	return true
}

// TestOSPolicyMonotonicPrecedence walks every combination of the four
// layers (policy, environment, user config, repository config), each saying
// nothing, allow or forbid for each switch and naming one of a few
// allow-lists, and checks that adding a layer below never relaxes what the
// layers above it set, and that the result is the AND of every forbid.
func TestOSPolicyMonotonicPrecedence(t *testing.T) {
	states := []*bool{nil, boolp(true), boolp(false)}
	lists := [][]string{nil, {"a.example"}, {"a.example", "b.example"}, {"c.example"}}
	names := []string{"policy", "environment", "user config", "repo config"}

	var layersFor func(i int, acc []Layer, visit func([]Layer))
	layersFor = func(i int, acc []Layer, visit func([]Layer)) {
		if i == len(names) {
			visit(acc)
			return
		}
		for si, s := range states {
			for _, l := range lists {
				lay := Layer{
					Name:                  names[i],
					AllowNetworkDownloads: s,
					AllowRepoBuild:        states[(si+1)%len(states)],
					EnforceAuditRedaction: states[(si+2)%len(states)],
					AllowedModelHosts:     l,
				}
				layersFor(i+1, append(append([]Layer(nil), acc...), lay), visit)
			}
		}
	}

	combos := 0
	layersFor(0, nil, func(layers []Layer) {
		combos++
		var prev Restrictions
		for k := range layers {
			got, _ := Merge(layers[:k+1]...)
			if !atLeastAsStrict(got, prev) {
				t.Fatalf("adding layer %q relaxed the restrictions:\nbefore %+v\nafter  %+v\nlayers %+v", layers[k].Name, prev, got, layers[:k+1])
			}
			prev = got
		}

		wantForbid, firstForbid := false, ""
		for _, l := range layers {
			if l.AllowNetworkDownloads != nil && !*l.AllowNetworkDownloads {
				if !wantForbid {
					firstForbid = l.Name
				}
				wantForbid = true
			}
		}
		if prev.DownloadsForbidden() != wantForbid || prev.DownloadsForbiddenBy != firstForbid {
			t.Fatalf("downloads forbidden = %v by %q, want %v by %q (the strongest layer that forbids)",
				prev.DownloadsForbidden(), prev.DownloadsForbiddenBy, wantForbid, firstForbid)
		}

		// The host allow-list is the intersection of every list named.
		var want map[string]bool
		for _, l := range layers {
			if len(l.AllowedModelHosts) == 0 {
				continue
			}
			next := map[string]bool{}
			for _, h := range l.AllowedModelHosts {
				if want == nil || want[h] {
					next[h] = true
				}
			}
			want = next
		}
		if want == nil {
			if prev.ModelHosts.Restricted {
				t.Fatalf("no layer named hosts, yet the list is restricted: %+v", prev.ModelHosts)
			}
			return
		}
		got := map[string]bool{}
		for _, h := range prev.ModelHosts.Values {
			got[h] = true
		}
		if !prev.ModelHosts.Restricted || !reflect.DeepEqual(got, want) {
			t.Fatalf("hosts = %+v, want exactly %v", prev.ModelHosts, want)
		}
	})
	if want := 12 * 12 * 12 * 12; combos != want {
		t.Fatalf("walked %d combinations, want %d", combos, want)
	}
}

// TestLowerLayersOnlyTighten: a lower layer adds restrictions freely, and
// every attempt to relax one is rejected, reported, and not applied.
func TestLowerLayersOnlyTighten(t *testing.T) {
	sha := func(c byte) string { return strings.Repeat(string(c), 64) }
	policy := Layer{
		Name:                  "policy /etc/graphlume/policy.json",
		AllowNetworkDownloads: boolp(true),
		AllowRepoBuild:        boolp(false),
		AllowedModelSHA256:    []string{sha('a'), sha('b')},
		AllowedModelHosts:     []string{"mirror.corp.example"},
	}
	user := Layer{
		Name:                  "user config",
		AllowNetworkDownloads: boolp(false), // tightens
		AllowRepoBuild:        boolp(true),  // relaxes: rejected
		EnforceAuditRedaction: boolp(true),  // tightens
		AllowedModelSHA256:    []string{sha('B'), sha('c')},
		AllowedModelHosts:     []string{"MIRROR.corp.example", "evil.example"},
	}
	repo := Layer{
		Name:                  "repo config",
		AllowNetworkDownloads: boolp(true),  // relaxes: rejected
		EnforceAuditRedaction: boolp(false), // relaxes: rejected
	}
	r, rejected := Merge(policy, user, repo)

	if !r.DownloadsForbidden() || r.DownloadsForbiddenBy != "user config" {
		t.Errorf("downloads: forbidden=%v by %q; the user config may forbid what the policy allows", r.DownloadsForbidden(), r.DownloadsForbiddenBy)
	}
	if !r.RepoBuildForbidden() || r.RepoBuildForbiddenBy != policy.Name {
		t.Errorf("repo build: forbidden=%v by %q, want forbidden by the policy", r.RepoBuildForbidden(), r.RepoBuildForbiddenBy)
	}
	if !r.AuditRedactionEnforced() {
		t.Error("enforce_audit_redaction from the user config was not applied")
	}
	if !reflect.DeepEqual(r.ModelSHA256.Values, []string{sha('b')}) || !r.ModelSHA256.Restricted {
		t.Errorf("sha allow-list = %+v, want only the digest both layers name (case-insensitively)", r.ModelSHA256)
	}
	if !reflect.DeepEqual(r.ModelHosts.Values, []string{"mirror.corp.example"}) {
		t.Errorf("host allow-list = %+v, want the policy's host only", r.ModelHosts)
	}

	var got []string
	for _, o := range rejected {
		got = append(got, fmt.Sprintf("%s|%s|%s", o.Layer, o.Key, o.Value))
	}
	want := []string{
		"user config|allowed_model_sha256|" + sha('c'),
		"user config|allowed_model_hosts|evil.example",
		"user config|allow_repo_build|true",
		"repo config|allow_network_downloads|true",
		"repo config|enforce_audit_redaction|false",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rejected overrides:\n got %q\nwant %q", got, want)
	}
	for _, o := range rejected {
		if o.Reason == "" {
			t.Errorf("override %+v carries no reason", o)
		}
	}

	// Lists that do not meet leave nothing allowed, never everything.
	r, _ = Merge(Layer{Name: "policy", AllowedModelHosts: []string{"a.example"}}, Layer{Name: "user", AllowedModelHosts: []string{"b.example"}})
	if !r.ModelHosts.Restricted || len(r.ModelHosts.Values) != 0 || r.ModelHostAllowed("https://a.example/m") || r.ModelHostAllowed("https://b.example/m") {
		t.Errorf("disjoint lists = %+v, want an empty restricted list that allows nothing", r.ModelHosts)
	}

	// With no layer above, any layer may restrict.
	r, rejected = Merge(Layer{Name: "repo config", AllowNetworkDownloads: boolp(false), AllowRepoBuild: boolp(false)})
	if !r.DownloadsForbidden() || !r.RepoBuildForbidden() || len(rejected) != 0 {
		t.Errorf("a lone repository layer must be able to tighten: %+v %+v", r, rejected)
	}

	// The zero value restricts nothing.
	var zero Restrictions
	if zero.DownloadsForbidden() || zero.RepoBuildForbidden() || zero.AuditRedactionEnforced() ||
		!zero.ModelSHA256.Allows(sha('z')) || !zero.ModelHostAllowed("https://anything.example/x") {
		t.Errorf("zero Restrictions restricts something: %+v", zero)
	}
	if !zero.PermitRepoBuild(true) || zero.PermitRepoBuild(false) {
		t.Error("PermitRepoBuild must follow the request when nothing forbids it")
	}
}

func TestModelHostAllowed(t *testing.T) {
	r, _ := Merge(Layer{Name: "policy", AllowedModelHosts: []string{"mirror.corp.example", "files.example:8443"}})
	for u, want := range map[string]bool{
		"https://mirror.corp.example/m.bin":        true,
		"https://MIRROR.corp.example:443/m.bin":    true,
		"https://files.example:8443/m.bin":         true,
		"https://files.example/m.bin":              false,
		"https://evil.example/m.bin":               false,
		"https://mirror.corp.example.evil.x/m":     false,
		"https://user:pw@mirror.corp.example/m":    true,
		"not a url":                                false,
		"https://evil.example/mirror.corp.example": false,
	} {
		if got := r.ModelHostAllowed(u); got != want {
			t.Errorf("ModelHostAllowed(%q) = %v, want %v", u, got, want)
		}
	}
}

func TestLayerValidate(t *testing.T) {
	good := Layer{AllowedModelSHA256: []string{strings.Repeat("A", 64)}, AllowedModelHosts: []string{"h.example", "h.example:8443"}}
	if err := good.Validate(); err != nil {
		t.Errorf("valid layer refused: %v", err)
	}
	for _, bad := range []Layer{
		{AllowedModelSHA256: []string{"abc"}},
		{AllowedModelSHA256: []string{strings.Repeat("g", 64)}},
		{AllowedModelHosts: []string{"https://h.example"}},
		{AllowedModelHosts: []string{"h.example/path"}},
		{AllowedModelHosts: []string{"*.example"}},
		{AllowedModelHosts: []string{""}},
		{AllowedModelHosts: []string{"h example"}},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("Validate(%+v) = nil, want an error", bad)
		}
	}
}
