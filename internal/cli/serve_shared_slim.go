package cli

import (
	"encoding/json"
	"os"
	"strings"
)

// A stdio relay only copies bytes, but as a copy of this binary its runtime
// starts sized for the whole program: a processor per CPU, each with its own
// allocation caches, a heap goal that lets start-up garbage pile up, and
// allocation sampling for profiles. Thirty relays at about 19 MB each came
// to more than the shared server saves. `serve --shared` therefore re-runs
// itself once with a small runtime (execSlimRelay), set through the
// variables the Go runtime reads before any package starts, which is the
// only point at which they shape start-up. The re-run relay puts the user's
// own values back before it starts the shared server, so the server gets
// the user's environment, not the relay's.

// sharedRelayEnv marks a relay that re-ran itself with a small runtime. Its
// value is the user's own values of the variables changed, as JSON (null
// for a variable that was not set).
const sharedRelayEnv = "GRAPHLUME_SHARED_RELAY"

// slimRelaySettings are the runtime variables a relay re-runs with:
// one processor and a heap goal of 20% over live data. GODEBUG is extended
// with slimRelayDebug, which turns allocation sampling off.
var slimRelaySettings = []struct{ name, value string }{
	{"GOMAXPROCS", "1"},
	{"GOGC", "20"},
}

const slimRelayDebug = "memprofilerate=0"

// slimRelayNames are the variables a slim relay changes.
func slimRelayNames() []string {
	names := []string{"GODEBUG"}
	for _, s := range slimRelaySettings {
		names = append(names, s.name)
	}
	return names
}

// slimRelayEnv is environ with the relay's runtime settings and a record of
// the user's own values, for the relay to re-run itself with.
func slimRelayEnv(environ []string) []string {
	names := slimRelayNames()
	orig := make(map[string]*string, len(names))
	for _, n := range names {
		orig[n] = nil
	}
	out := make([]string, 0, len(environ)+len(names)+1)
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		if _, ok := orig[k]; ok {
			orig[k] = &v
			continue
		}
		if k == sharedRelayEnv {
			continue
		}
		out = append(out, kv)
	}
	for _, s := range slimRelaySettings {
		out = append(out, s.name+"="+s.value)
	}
	debug := slimRelayDebug
	if d := orig["GODEBUG"]; d != nil && *d != "" {
		debug = *d + "," + slimRelayDebug
	}
	out = append(out, "GODEBUG="+debug)
	rec, _ := json.Marshal(orig)
	return append(out, sharedRelayEnv+"="+string(rec))
}

// restoreRelayEnv is the environment a slim relay was re-run from: environ
// with the user's own values put back and the mark removed. It reports
// false, with environ unchanged, when environ is not a slim relay's.
func restoreRelayEnv(environ []string) ([]string, bool) {
	var orig map[string]*string
	found := false
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, sharedRelayEnv+"="); ok {
			found = json.Unmarshal([]byte(v), &orig) == nil
			break
		}
	}
	if !found {
		return environ, false
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if _, changed := orig[k]; changed || k == sharedRelayEnv {
			continue
		}
		out = append(out, kv)
	}
	for _, n := range slimRelayNames() {
		if v := orig[n]; v != nil {
			out = append(out, n+"="+*v)
		}
	}
	return out, true
}

// restoreRelayProcessEnv puts the user's own values back into this
// process's environment, which the shared server it may start inherits.
// The runtime has read the slim values already.
func restoreRelayProcessEnv() {
	back, ok := restoreRelayEnv(os.Environ())
	if !ok {
		return
	}
	vals := make(map[string]string, len(back))
	for _, kv := range back {
		k, v, _ := strings.Cut(kv, "=")
		vals[k] = v
	}
	for _, n := range append(slimRelayNames(), sharedRelayEnv) {
		if v, ok := vals[n]; ok {
			_ = os.Setenv(n, v)
		} else {
			_ = os.Unsetenv(n)
		}
	}
}

// execSlimRelay re-runs this relay with a small runtime, or, in the re-run
// relay, puts the user's environment back. A seam: tests run relays
// in-process.
var execSlimRelay = slimRelay
