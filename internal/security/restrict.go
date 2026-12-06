package security

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// OfflineEnv names the variable that forbids every download: the
// environment's layer of the restrictions. It is defined here, not in the
// download package, so the configuration can read it without depending on the
// package that dials (which no MCP path may reach).
const OfflineEnv = "GRAPHLUME_OFFLINE"

// ErrRestricted means a restriction forbids what was asked: a download, a
// model, or a repository build. The error that wraps it names the layer.
var ErrRestricted = errors.New("forbidden by a restriction")

// Restrictions are the limits on what GraphLume may fetch and run on this
// machine. They come from four layers, strongest first:
//
//  1. the OS policy file an administrator installs (PolicyPath);
//  2. the environment (GRAPHLUME_OFFLINE);
//  3. the user config's restrictions: block;
//  4. the repository's .graphlume.yml restrictions: block.
//
// TIGHTEN ONLY. A layer may add a restriction and never remove one a
// stronger layer set: a value that would relax it is an Override, reported
// and not applied. So a cloned repository can make GraphLume more careful
// on this machine and never less, and nothing a user, a shell or a
// repository says can undo the administrator's lock.
//
// Restrictions are not settings. A setting (prompt grounding, the
// provisioning policy) resolves environment > flag > user config > default
// and may go either way; a restriction only narrows, and is resolved here,
// by different code, so neither rule can leak into the other.
//
// The zero value restricts nothing.
type Restrictions struct {
	// DownloadsForbiddenBy names the strongest layer that set
	// allow_network_downloads: false, or is empty when downloads are
	// allowed (each one still needs the user's consent). It covers indexer
	// provisioning, the semantic model and every other fetch.
	DownloadsForbiddenBy string `json:"downloads_forbidden_by,omitempty"`
	// DownloadsLockedBy names the strongest layer other than the
	// environment that set allow_network_downloads: false. Only the
	// strongest layer is named above, so when GRAPHLUME_OFFLINE forbids
	// downloads a user or repository lock under it is recorded here: what
	// the environment alone lets through (a toolchain pack already on disk)
	// a policy, user or repository lock still refuses.
	DownloadsLockedBy string `json:"-"`
	// RepoBuildForbiddenBy names the layer that set allow_repo_build:
	// false. It beats --allow-repo-build and any consent in the user config.
	RepoBuildForbiddenBy string `json:"repo_build_forbidden_by,omitempty"`
	// AuditRedactionBy names the layer that set enforce_audit_redaction.
	AuditRedactionBy string `json:"audit_redaction_enforced_by,omitempty"`
	// ModelSHA256 is allowed_model_sha256: the semantic model assets that
	// may be downloaded or loaded.
	ModelSHA256 AllowList `json:"allowed_model_sha256"`
	// ModelHosts is allowed_model_hosts: the hosts a model may be
	// downloaded from, the mirror and the release host alike.
	ModelHosts AllowList `json:"allowed_model_hosts"`
}

// DownloadsForbidden reports whether any layer forbids network downloads.
func (r Restrictions) DownloadsForbidden() bool { return r.DownloadsForbiddenBy != "" }

// RepoBuildForbidden reports whether any layer forbids running a
// repository's own build.
func (r Restrictions) RepoBuildForbidden() bool { return r.RepoBuildForbiddenBy != "" }

// AuditRedactionEnforced reports whether any layer requires the audit log to
// be redacted.
func (r Restrictions) AuditRedactionEnforced() bool { return r.AuditRedactionBy != "" }

// PermitRepoBuild is requested (--allow-repo-build, or the user's recorded
// consent) unless a layer forbids repository builds.
func (r Restrictions) PermitRepoBuild(requested bool) bool {
	return requested && !r.RepoBuildForbidden()
}

// ModelHostAllowed reports whether a model may be fetched from rawURL: true
// when no layer restricts the hosts, otherwise only when the URL's host (or
// host:port) is on the list. A URL that does not parse is never allowed.
func (r Restrictions) ModelHostAllowed(rawURL string) bool {
	if !r.ModelHosts.Restricted {
		return true
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	return r.ModelHosts.Allows(u.Host) || r.ModelHosts.Allows(u.Hostname())
}

// AllowList is one allow-list restriction. When Restricted is false it
// allows everything; when it is true it allows Values only, and an empty
// Values allows nothing (two layers whose lists do not meet).
type AllowList struct {
	Restricted bool     `json:"restricted"`
	Values     []string `json:"values,omitempty"`
	// By names the strongest layer that restricted the list.
	By string `json:"by,omitempty"`
}

// Allows reports whether v is allowed, ignoring case.
func (a AllowList) Allows(v string) bool {
	if !a.Restricted {
		return true
	}
	v = strings.ToLower(strings.TrimSpace(v))
	for _, x := range a.Values {
		if x == v {
			return true
		}
	}
	return false
}

// Layer is what one source says about each restriction. A nil switch or an
// empty list says nothing.
type Layer struct {
	// Name says where the layer came from, for messages: "policy
	// /etc/graphlume/policy.json", "user config ~/.config/graphlume/config.yml".
	Name string `json:"-" yaml:"-"`
	// Environment marks the GRAPHLUME_OFFLINE layer, which forbids the
	// network and not files already on disk (see DownloadsLockedBy).
	Environment bool `json:"-" yaml:"-"`

	AllowNetworkDownloads *bool    `json:"allow_network_downloads,omitempty" yaml:"allow_network_downloads,omitempty"`
	AllowedModelSHA256    []string `json:"allowed_model_sha256,omitempty" yaml:"allowed_model_sha256,omitempty"`
	AllowedModelHosts     []string `json:"allowed_model_hosts,omitempty" yaml:"allowed_model_hosts,omitempty"`
	EnforceAuditRedaction *bool    `json:"enforce_audit_redaction,omitempty" yaml:"enforce_audit_redaction,omitempty"`
	AllowRepoBuild        *bool    `json:"allow_repo_build,omitempty" yaml:"allow_repo_build,omitempty"`
}

// The keys of a layer, as written in every source.
const (
	KeyAllowNetworkDownloads = "allow_network_downloads"
	KeyAllowedModelSHA256    = "allowed_model_sha256"
	KeyAllowedModelHosts     = "allowed_model_hosts"
	KeyEnforceAuditRedaction = "enforce_audit_redaction"
	KeyAllowRepoBuild        = "allow_repo_build"
)

// Empty reports whether the layer says nothing at all.
func (l Layer) Empty() bool {
	return l.AllowNetworkDownloads == nil && l.AllowRepoBuild == nil && l.EnforceAuditRedaction == nil &&
		len(l.AllowedModelSHA256) == 0 && len(l.AllowedModelHosts) == 0
}

// Validate refuses a digest that is not 64 hex digits and a host that is
// not a bare host name or host:port (no scheme, path or wildcard).
func (l Layer) Validate() error {
	for _, s := range l.AllowedModelSHA256 {
		s = strings.TrimSpace(s)
		if b, err := hex.DecodeString(s); err != nil || len(b) != 32 {
			return fmt.Errorf("%s: %q is not a SHA-256 (64 hex digits)", KeyAllowedModelSHA256, s)
		}
	}
	for _, h := range l.AllowedModelHosts {
		if err := checkHost(h); err != nil {
			return fmt.Errorf("%s: %w", KeyAllowedModelHosts, err)
		}
	}
	return nil
}

func checkHost(h string) error {
	h = strings.TrimSpace(h)
	if h == "" {
		return fmt.Errorf("an empty host")
	}
	if strings.ContainsAny(h, "/\\*?@ \t#") || strings.Contains(h, "://") {
		return fmt.Errorf("%q is not a host name: write the host alone, such as mirror.example.com or mirror.example.com:8443", h)
	}
	u, err := url.Parse("https://" + h)
	if err != nil || u.Host != h || u.Hostname() == "" {
		return fmt.Errorf("%q is not a host name", h)
	}
	return nil
}

// Override is a value a layer set that would have relaxed a stronger
// layer's restriction, and so was not applied.
type Override struct {
	Layer  string `json:"layer"`
	Key    string `json:"key"`
	Value  string `json:"value"`
	Reason string `json:"reason"`
}

// Merge applies layers in order, strongest first, and returns the
// restrictions and every override it rejected, in layer and key order.
func Merge(layers ...Layer) (Restrictions, []Override) {
	var r Restrictions
	var rejected []Override
	for _, l := range layers {
		rejected = append(rejected, r.tighten(l)...)
	}
	return r, rejected
}

func (r *Restrictions) tighten(l Layer) []Override {
	var out []Override
	reject := func(key, value, by string) {
		out = append(out, Override{Layer: l.Name, Key: key, Value: value,
			Reason: by + " sets it, and a weaker layer can only tighten a restriction"})
	}
	forbid := func(allow *bool, by *string, key string) {
		switch {
		case allow == nil:
		case !*allow && *by == "":
			*by = l.Name
		case *allow && *by != "":
			reject(key, "true", *by)
		}
	}
	forbid(l.AllowNetworkDownloads, &r.DownloadsForbiddenBy, KeyAllowNetworkDownloads)
	if a := l.AllowNetworkDownloads; a != nil && !*a && !l.Environment && r.DownloadsLockedBy == "" {
		r.DownloadsLockedBy = l.Name
	}
	list(&r.ModelSHA256, l.AllowedModelSHA256, l.Name, KeyAllowedModelSHA256, reject)
	list(&r.ModelHosts, l.AllowedModelHosts, l.Name, KeyAllowedModelHosts, reject)
	switch e := l.EnforceAuditRedaction; {
	case e == nil:
	case *e && r.AuditRedactionBy == "":
		r.AuditRedactionBy = l.Name
	case !*e && r.AuditRedactionBy != "":
		reject(KeyEnforceAuditRedaction, "false", r.AuditRedactionBy)
	}
	forbid(l.AllowRepoBuild, &r.RepoBuildForbiddenBy, KeyAllowRepoBuild)
	return out
}

// list narrows a to the values a layer names: the first list named sets it,
// and every later one can only remove values. A value outside the current
// list is rejected.
func list(a *AllowList, values []string, name, key string, reject func(key, value, by string)) {
	vals := normalized(values)
	if len(vals) == 0 {
		return
	}
	if !a.Restricted {
		*a = AllowList{Restricted: true, Values: vals, By: name}
		return
	}
	keep := make([]string, 0, len(a.Values))
	named := map[string]bool{}
	for _, v := range vals {
		named[v] = true
		if !a.Allows(v) {
			reject(key, v, a.By)
		}
	}
	for _, v := range a.Values {
		if named[v] {
			keep = append(keep, v)
		}
	}
	a.Values = keep
}

// normalized is values trimmed, lower-cased, sorted and without repeats.
func normalized(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
