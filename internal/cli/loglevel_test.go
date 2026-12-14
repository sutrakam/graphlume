package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestResolveLogLevel(t *testing.T) {
	parallelTest(t)
	for _, c := range []struct {
		name         string
		level        string
		set, v, q    bool
		want, errHas string
	}{
		{name: "default", want: "warn"},
		{name: "verbose", v: true, want: "debug"},
		{name: "quiet", q: true, want: "error"},
		{name: "explicit info", level: "info", set: true, want: "info"},
		{name: "debug agrees with -v", level: "debug", set: true, v: true, want: "debug"},
		{name: "error agrees with -q", level: "error", set: true, q: true, want: "error"},
		{name: "-v and -q", v: true, q: true, errHas: "--verbose and --quiet"},
		{name: "-v and error", level: "error", set: true, v: true, errHas: "--verbose means --log-level debug"},
		{name: "-q and debug", level: "debug", set: true, q: true, errHas: "--quiet means --log-level error"},
		{name: "unknown", level: "loud", set: true, errHas: `--log-level "loud"`},
		{name: "empty but given", level: "", set: true, errHas: `--log-level ""`},
	} {
		got, err := resolveLogLevel(c.level, c.set, c.v, c.q)
		if c.errHas != "" {
			if err == nil || !strings.Contains(err.Error(), c.errHas) {
				t.Errorf("%s: err = %v, want one naming %q", c.name, err, c.errHas)
			} else if code := exitFor(err, false); code != exitCodeUsage {
				t.Errorf("%s: exit %d, want %d", c.name, code, exitCodeUsage)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

// runRootExact runs the real root with exactly args; run() adds --quiet, which
// these cases must control themselves.
func runRootExact(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

func TestLogLevelFlagThroughTheRoot(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	for _, c := range []struct {
		args   []string
		errHas string
	}{
		{[]string{"--project", dir, "--log-level", "info", "version"}, ""},
		{[]string{"--project", dir, "--log-level", "error", "-q", "version"}, ""},
		{[]string{"--project", dir, "-v", "-q", "version"}, "--verbose and --quiet"},
		{[]string{"--project", dir, "--log-level", "debug", "-q", "version"}, "--quiet means --log-level error"},
		{[]string{"--project", dir, "--log-level", "loud", "version"}, `--log-level "loud"`},
	} {
		out, err := runRootExact(t, c.args...)
		if c.errHas == "" {
			if err != nil {
				t.Errorf("%v: %v\n%s", c.args, err, out)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.errHas) || exitFor(err, false) != exitCodeUsage {
			t.Errorf("%v: err = %v (exit %d), want a usage error naming %q", c.args, err, exitFor(err, false), c.errHas)
		}
	}
}
