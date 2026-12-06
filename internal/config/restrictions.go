package config

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// Restrictions, as opposed to settings, only ever narrow what GraphLume may
// do (see security.Restrictions). Four layers say something about them,
// strongest first:
//
//  1. the OS policy file (security.PolicyPath), the administrator's lock;
//  2. the environment: GRAPHLUME_OFFLINE=1 forbids downloads;
//  3. the user config's restrictions: block;
//  4. the repository's .graphlume.yml restrictions: block.
//
// SAFE IN UNTRUSTED CONFIG because a layer can only tighten: a repository
// that writes allow_network_downloads: true where anything above it said
// false is reported and ignored, and a host it names can only narrow the
// allow-list, never add to it. The keys are the same in every layer:
//
//	restrictions:
//	  allow_network_downloads: false
//	  allowed_model_sha256: [<sha256>]
//	  allowed_model_hosts: [mirror.corp.example]
//	  enforce_audit_redaction: true
//	  allow_repo_build: false

// LoadOptions are what LoadWith reads besides the files it finds itself.
type LoadOptions struct {
	// OSPolicy is the machine's policy file, as security.LoadPolicyFile read
	// it. Load reads it from security.PolicyPath().
	OSPolicy security.PolicyFile
}

// restrictionsYAML is a restrictions: block. It refuses a key it does not
// know in either config file: a misspelt restriction that silently
// restricted nothing is worse than an error.
type restrictionsYAML struct {
	security.Layer `yaml:",inline"`
}

var restrictionKeys = []string{
	security.KeyAllowNetworkDownloads, security.KeyAllowedModelSHA256, security.KeyAllowedModelHosts,
	security.KeyEnforceAuditRedaction, security.KeyAllowRepoBuild,
}

// UnmarshalYAML decodes the block after checking every key is a restriction.
func (r *restrictionsYAML) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			known := false
			for _, want := range restrictionKeys {
				known = known || k.Value == want
			}
			if !known {
				return fmt.Errorf("line %d: restrictions: unknown key %q (want one of %s)",
					k.Line, k.Value, strings.Join(restrictionKeys, ", "))
			}
		}
	}
	return n.Decode(&r.Layer)
}

// envLayer is what GRAPHLUME_OFFLINE says: 1 (true, yes, on) forbids
// downloads, 0 (false, no, off) asks to allow them, which a stronger layer
// may refuse. Unset or anything else says nothing.
func envLayer() security.Layer {
	raw := strings.TrimSpace(os.Getenv(security.OfflineEnv))
	l := security.Layer{Name: "environment (" + security.OfflineEnv + "=" + raw + ")", Environment: true}
	switch strings.ToLower(raw) {
	case "1", "true", "yes", "on":
		f := false
		l.AllowNetworkDownloads = &f
	case "0", "false", "no", "off":
		t := true
		l.AllowNetworkDownloads = &t
	}
	return l
}

// applyRestrictions merges the layers into cfg and turns what was refused
// into warnings, which every command prints.
func applyRestrictions(cfg *Config, policy security.PolicyFile, user, repo security.Layer) {
	cfg.OSPolicy = policy
	layers := []security.Layer{}
	if policy.Active() {
		layers = append(layers, policy.Layer)
	} else if policy.Found && policy.Err != nil {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("%v; none of its restrictions are applied "+
			"(run `graphlume doctor` for what an administrator must fix)", policy.Err))
	}
	layers = append(layers, envLayer(), user, repo)
	cfg.Restrictions, cfg.RejectedOverrides = security.Merge(layers...)
	for _, o := range cfg.RejectedOverrides {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("%s: %s: %s was not applied: %s",
			o.Layer, o.Key, o.Value, o.Reason))
	}
}

// Fallback is the configuration a command runs on when the user's or the
// repository's config cannot be read: the defaults, under the restrictions
// that can still be read (the OS policy and the environment). A broken
// config file must not lift the administrator's lock.
func Fallback(repoRoot string, opts LoadOptions) Config {
	cfg := Defaults()
	cfg.RepoRoot = repoRoot
	applyRestrictions(&cfg, opts.OSPolicy, security.Layer{}, security.Layer{})
	return cfg
}

// RestrictionSources lists, for display, each restriction in force and the
// layer that set it, sorted by key.
func (c Config) RestrictionSources() []string {
	r := c.Restrictions
	var out []string
	add := func(key, value, by string) {
		out = append(out, fmt.Sprintf("%s: %s (%s)", key, value, by))
	}
	if r.DownloadsForbidden() {
		add(security.KeyAllowNetworkDownloads, "false", r.DownloadsForbiddenBy)
	}
	if r.RepoBuildForbidden() {
		add(security.KeyAllowRepoBuild, "false", r.RepoBuildForbiddenBy)
	}
	if r.AuditRedactionEnforced() {
		add(security.KeyEnforceAuditRedaction, "true", r.AuditRedactionBy)
	}
	for _, l := range []struct {
		key  string
		list security.AllowList
	}{{security.KeyAllowedModelHosts, r.ModelHosts}, {security.KeyAllowedModelSHA256, r.ModelSHA256}} {
		if l.list.Restricted {
			add(l.key, "["+strings.Join(l.list.Values, ", ")+"]", l.list.By)
		}
	}
	sort.Strings(out)
	return out
}
