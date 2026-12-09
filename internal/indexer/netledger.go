package indexer

import (
	"net/url"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/errs"
)

// The package managers provisioning runs (go install, npm, docker pull,
// dotnet tool install) reach the network themselves, not through
// internal/download's dialer. Each is recorded in the network ledger as one
// line, naming the tool, the host it fetches from and what, before it starts;
// a line that cannot be written stops the tool from starting.

// recordFetch writes the ledger line for tool before it starts. An empty host
// means the tool reaches no network (GOPROXY=off), and nothing is recorded.
func recordFetch(op string, tool Tool, host, what string) error {
	if host == "" {
		return nil
	}
	if err := download.RecordSubprocess(string(tool), host, what); err != nil {
		return errs.Wrap(errs.KindInternal, op, err)
	}
	return nil
}

// envLookup is the last value of key in env, as exec would pass it.
func envLookup(env []string, key string) (string, bool) {
	val, ok := "", false
	for _, kv := range env {
		if k, v, found := strings.Cut(kv, "="); found && strings.EqualFold(k, key) {
			val, ok = v, true
		}
	}
	return val, ok
}

// goFetchHost is the host `go install module@version` fetches from under
// env: the first GOPROXY entry, the module's own host for "direct", or ""
// for "off".
func goFetchHost(env []string, module string) string {
	proxy, ok := envLookup(env, "GOPROXY")
	if !ok || proxy == "" {
		return "proxy.golang.org"
	}
	entries := strings.FieldsFunc(proxy, func(r rune) bool { return r == ',' || r == '|' })
	if len(entries) == 0 {
		return "proxy.golang.org"
	}
	first := strings.TrimSpace(entries[0])
	switch first {
	case "off":
		return ""
	case "direct":
		host, _, _ := strings.Cut(module, "/")
		return host
	}
	return urlHost(first, "proxy.golang.org")
}

// npmFetchHost is the npm registry's host under env.
func npmFetchHost(env []string) string {
	if reg, ok := envLookup(env, "npm_config_registry"); ok && reg != "" {
		return urlHost(reg, "registry.npmjs.org")
	}
	return "registry.npmjs.org"
}

// imageHost is the registry an image reference is pulled from: its first
// path element when that names a host (a dot, a port or localhost), else
// Docker Hub.
func imageHost(ref string) string {
	first, rest, found := strings.Cut(ref, "/")
	if found && rest != "" && (strings.ContainsAny(first, ".:") || first == "localhost") {
		if h, _, ok := strings.Cut(first, ":"); ok && !strings.HasPrefix(first, "[") {
			return h
		}
		return first
	}
	return "docker.io"
}

// urlHost is raw's host name, or fallback when raw is not a URL with one.
func urlHost(raw, fallback string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return fallback
	}
	return u.Hostname()
}
