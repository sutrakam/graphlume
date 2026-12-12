package childenv

import (
	"strings"
	"testing"
)

func has(env []string, key string) (string, bool) {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// TestChildEnvStripsTokens: a child started over repository content gets the
// allow-listed variables and none of the credentials in the parent's
// environment.
func TestChildEnvStripsTokens(t *testing.T) {
	parent := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/home/u",
		"USER=u",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"TMPDIR=/tmp/x",
		"HTTPS_PROXY=http://proxy:3128",
		"no_proxy=localhost",
		"SSL_CERT_FILE=/etc/ca.pem",
		"GOPATH=/home/u/go",
		"JAVA_HOME=/opt/jdk",
		"CARGO_HOME=/home/u/.cargo",
		"GITHUB_TOKEN=ghp_secret",
		"NPM_TOKEN=npm_secret",
		"MY_CLIENT_SECRET_KEY=s",
		"DB_PASSWORD=p",
		"AWS_ACCESS_KEY_ID=AKIA",
		"AWS_SECRET_ACCESS_KEY=x",
		"AZURE_CLIENT_SECRET=x",
		"GOOGLE_APPLICATION_CREDENTIALS=/k.json",
		"GRAPHLUME_CONFIG_HOME=/cfg",
		"GRAPHLUME_CA_FILE=/ca.pem",
		"UNLISTED_VAR=1",
		"malformed",
	}
	got := Filter(parent, "rust", nil)
	for _, k := range []string{"PATH", "HOME", "USER", "LANG", "LC_ALL", "TMPDIR", "HTTPS_PROXY", "no_proxy", "SSL_CERT_FILE", "GOPATH", "JAVA_HOME", "CARGO_HOME"} {
		if _, ok := has(got, k); !ok {
			t.Errorf("allow-listed %s was dropped: %v", k, got)
		}
	}
	for _, k := range []string{"GITHUB_TOKEN", "NPM_TOKEN", "MY_CLIENT_SECRET_KEY", "DB_PASSWORD", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AZURE_CLIENT_SECRET", "GOOGLE_APPLICATION_CREDENTIALS", "GRAPHLUME_CONFIG_HOME", "GRAPHLUME_CA_FILE", "UNLISTED_VAR", "malformed"} {
		if _, ok := has(got, k); ok {
			t.Errorf("%s reached the child: %v", k, got)
		}
	}
	if v, _ := has(got, "PATH"); v != "/usr/bin:/bin" {
		t.Errorf("PATH value changed: %q", v)
	}
}

// TestChildEnvPassEnvOptIn: indexers.pass_env adds a named variable the
// allow-list leaves out, but never one of the always-stripped credentials.
func TestChildEnvPassEnvOptIn(t *testing.T) {
	parent := []string{
		"PATH=/bin",
		"CORP_BUILD_MIRROR=https://mirror",
		"OTHER_VAR=1",
		"GITHUB_TOKEN=ghp_secret",
		"AWS_PROFILE=prod",
		"GRAPHLUME_DEBUG=1",
	}
	if _, ok := has(Filter(parent, "go", nil), "CORP_BUILD_MIRROR"); ok {
		t.Fatal("CORP_BUILD_MIRROR passed without opt-in")
	}
	got := Filter(parent, "go", []string{"CORP_BUILD_MIRROR", " GITHUB_TOKEN ", "AWS_PROFILE", "GRAPHLUME_DEBUG", ""})
	if v, ok := has(got, "CORP_BUILD_MIRROR"); !ok || v != "https://mirror" {
		t.Errorf("opted-in variable missing: %v", got)
	}
	for _, k := range []string{"OTHER_VAR", "GITHUB_TOKEN", "AWS_PROFILE", "GRAPHLUME_DEBUG"} {
		if _, ok := has(got, k); ok {
			t.Errorf("%s reached the child: %v", k, got)
		}
	}
}

// TestChildEnvForReadsProcessEnv: For filters this process's environment.
func TestChildEnvForReadsProcessEnv(t *testing.T) {
	t.Setenv("GRAPHLUME_CHILDENV_PROBE_TOKEN", "x")
	t.Setenv("JAVA_HOME", "/opt/jdk-test")
	got := For("java", nil)
	if v, _ := has(got, "JAVA_HOME"); v != "/opt/jdk-test" {
		t.Errorf("JAVA_HOME = %q", v)
	}
	if _, ok := has(got, "GRAPHLUME_CHILDENV_PROBE_TOKEN"); ok {
		t.Error("token reached the child")
	}
}
