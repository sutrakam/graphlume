// Package deploy holds deploy/helm/graphlume and deploy/k8s to the binary.
//
// helm is not a build dependency, so the chart is rendered here with
// text/template and stand-ins for the few Helm functions its templates use
// (include, toYaml, nindent, default, quote, contains, trunc, trimSuffix).
// That is enough to check what drifted before: every value a template reads
// exists in values.yaml and in values.schema.json, every argument handed to
// the server is a flag the binary has, and the pod keeps the hardening this
// repository documents in docs/security/threat-model.md.
package deploy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/sutrakam/graphlume/internal/cli"
)

const chartDir = "../../deploy/helm/graphlume"

func readFile(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func chartValues(t *testing.T) map[string]any {
	t.Helper()
	var v map[string]any
	if err := yaml.Unmarshal(readFile(t, chartDir+"/values.yaml"), &v); err != nil {
		t.Fatalf("values.yaml: %v", err)
	}
	return v
}

// TestChartFileIsYAML: an unquoted ": " in the description made Chart.yaml
// unreadable, so helm refused the chart.
func TestChartFileIsYAML(t *testing.T) {
	var c struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Version     string `yaml:"version"`
		AppVersion  string `yaml:"appVersion"`
	}
	if err := yaml.Unmarshal(readFile(t, chartDir+"/Chart.yaml"), &c); err != nil {
		t.Fatalf("Chart.yaml: %v", err)
	}
	if c.Name != "graphlume" || c.Version == "" || c.AppVersion == "" || c.Description == "" {
		t.Errorf("Chart.yaml: %+v", c)
	}
}

func merge(dst, src map[string]any) map[string]any {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				dst[k] = merge(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
	return dst
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case int:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func indent(n int, s string) string {
	pad := strings.Repeat(" ", n)
	return pad + strings.ReplaceAll(s, "\n", "\n"+pad)
}

func newTemplates(t *testing.T) *template.Template {
	t.Helper()
	root := template.New("chart").Option("missingkey=error")
	root.Funcs(template.FuncMap{
		"include": func(name string, data any) (string, error) {
			var b bytes.Buffer
			err := root.ExecuteTemplate(&b, name, data)
			return b.String(), err
		},
		"toYaml": func(v any) (string, error) {
			b, err := yaml.Marshal(v)
			return strings.TrimSuffix(string(b), "\n"), err
		},
		"nindent": func(n int, s string) string { return "\n" + indent(n, s) },
		"indent":  indent,
		"default": func(d, v any) any {
			if isEmpty(v) {
				return d
			}
			return v
		},
		"quote":    func(v any) string { return fmt.Sprintf("%q", fmt.Sprint(v)) },
		"contains": strings.Contains,
		"trunc": func(n int, s string) string {
			if len(s) > n {
				return s[:n]
			}
			return s
		},
		"trimSuffix": func(suffix, s string) string { return strings.TrimSuffix(s, suffix) },
	})
	files, err := filepath.Glob(chartDir + "/templates/*")
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	for _, f := range files {
		if _, err := root.New(filepath.Base(f)).Parse(string(readFile(t, filepath.ToSlash(f)))); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	return root
}

// render returns every Kubernetes object the chart makes with its default
// values overlaid with over, keyed by "Kind/name".
func render(t *testing.T, over map[string]any) map[string]map[string]any {
	t.Helper()
	data := map[string]any{
		"Values":  merge(chartValues(t), over),
		"Release": map[string]any{"Name": "team"},
		"Chart":   map[string]any{"AppVersion": "1.1.0"},
	}
	tpl := newTemplates(t)
	objs := map[string]map[string]any{}
	for _, f := range []string{"deployment.yaml", "pvc.yaml", "service.yaml", "networkpolicy.yaml"} {
		var b bytes.Buffer
		if err := tpl.ExecuteTemplate(&b, f, data); err != nil {
			t.Fatalf("render %s: %v", f, err)
		}
		for _, doc := range strings.Split(b.String(), "\n---\n") {
			if strings.TrimSpace(doc) == "" {
				continue
			}
			var o map[string]any
			if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
				t.Fatalf("%s is not YAML: %v\n%s", f, err, doc)
			}
			if o == nil {
				continue
			}
			meta, _ := o["metadata"].(map[string]any)
			objs[fmt.Sprintf("%v/%v", o["kind"], meta["name"])] = o
		}
	}
	var notes bytes.Buffer
	if err := tpl.ExecuteTemplate(&notes, "NOTES.txt", data); err != nil {
		t.Fatalf("render NOTES.txt: %v", err)
	}
	return objs
}

// --- a small JSON Schema checker: the keywords values.schema.json uses ---

type schema = map[string]any

func validate(root, s schema, v any, path string) []string {
	if ref, ok := s["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/definitions/")
		return validate(root, root["definitions"].(map[string]any)[name].(map[string]any), v, path)
	}
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, path+": "+fmt.Sprintf(f, a...)) }
	if c, ok := s["const"]; ok && fmt.Sprint(c) != fmt.Sprint(v) {
		bad("must be %v", c)
	}
	if en, ok := s["enum"].([]any); ok {
		found := false
		for _, e := range en {
			found = found || fmt.Sprint(e) == fmt.Sprint(v)
		}
		if !found {
			bad("%v is not one of %v", v, en)
		}
	}
	switch s["type"] {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return append(errs, path+": want an object")
		}
		props, _ := s["properties"].(map[string]any)
		for k, child := range m {
			p, known := props[k].(map[string]any)
			if !known {
				if s["additionalProperties"] == false {
					bad("unknown key %q", k)
				}
				continue
			}
			errs = append(errs, validate(root, p, child, path+"."+k)...)
		}
	case "array":
		a, ok := v.([]any)
		if !ok {
			return append(errs, path+": want an array")
		}
		if it, ok := s["items"].(map[string]any); ok {
			for i, e := range a {
				errs = append(errs, validate(root, it, e, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			return append(errs, path+": want a string")
		}
		if n, ok := s["minLength"].(float64); ok && float64(len(str)) < n {
			bad("shorter than %v", n)
		}
		if p, ok := s["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(str) {
			bad("%q does not match %s", str, p)
		}
	case "integer":
		n, ok := v.(int)
		if !ok {
			return append(errs, path+": want an integer")
		}
		if m, ok := s["minimum"].(float64); ok && float64(n) < m {
			bad("%d below %v", n, m)
		}
		if m, ok := s["maximum"].(float64); ok && float64(n) > m {
			bad("%d above %v", n, m)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			errs = append(errs, path+": want a boolean")
		}
	}
	return errs
}

func chartSchema(t *testing.T) schema {
	t.Helper()
	var s schema
	if err := json.Unmarshal(readFile(t, chartDir+"/values.schema.json"), &s); err != nil {
		t.Fatalf("values.schema.json: %v", err)
	}
	return s
}

func TestDefaultValuesSatisfyTheSchema(t *testing.T) {
	s := chartSchema(t)
	if errs := validate(s, s, chartValues(t), "values"); len(errs) > 0 {
		t.Fatalf("values.yaml breaks values.schema.json:\n%s", strings.Join(errs, "\n"))
	}
}

func TestSchemaRefusesWhatItShouldRefuse(t *testing.T) {
	s := chartSchema(t)
	for name, over := range map[string]map[string]any{
		"an unknown key":          {"replicas": 2},
		"two replicas":            {"replicaCount": 2},
		"a port out of range":     {"service": map[string]any{"port": 70000}},
		"a root pod":              {"securityContext": map[string]any{"runAsNonRoot": false}},
		"privilege escalation":    {"containerSecurityContext": map[string]any{"allowPrivilegeEscalation": true}},
		"a made-up profile":       {"server": map[string]any{"profile": "everything"}},
		"a size that is no size":  {"persistence": map[string]any{"size": "lots"}},
		"an unknown nested key":   {"server": map[string]any{"debug": true}},
		"a string for a boolean":  {"offline": "yes"},
		"an unknown service type": {"service": map[string]any{"type": "ExternalName"}},
	} {
		if errs := validate(s, s, merge(chartValues(t), over), "values"); len(errs) == 0 {
			t.Errorf("the schema accepted %s", name)
		}
	}
}

// Every value a template reads is in values.yaml (a missing one fails the
// render, because missingkey=error) and in the schema, so a typo in either
// is caught here and not by the first person to install the chart.
func TestEveryValueATemplateReadsIsDeclared(t *testing.T) {
	re := regexp.MustCompile(`\.Values\.([A-Za-z][A-Za-z0-9]*(?:\.[A-Za-z][A-Za-z0-9]*)*)`)
	files, _ := filepath.Glob(chartDir + "/templates/*")
	vals, sch := chartValues(t), chartSchema(t)
	used := map[string]bool{}
	for _, f := range files {
		for _, m := range re.FindAllStringSubmatch(string(readFile(t, filepath.ToSlash(f))), -1) {
			used[m[1]] = true
			var cur any = vals
			props := sch["properties"].(map[string]any)
			for _, part := range strings.Split(m[1], ".") {
				cm, ok := cur.(map[string]any)
				if !ok {
					break // below a free-form map or list
				}
				next, ok := cm[part]
				if !ok {
					t.Errorf("%s reads .Values.%s, which values.yaml does not declare", filepath.Base(f), m[1])
					break
				}
				cur = next
				p, ok := props[part].(map[string]any)
				if !ok {
					t.Errorf("%s reads .Values.%s, which values.schema.json does not declare", filepath.Base(f), m[1])
					break
				}
				if ref, ok := p["$ref"].(string); ok {
					p = sch["definitions"].(map[string]any)[strings.TrimPrefix(ref, "#/definitions/")].(map[string]any)
				}
				props, _ = p["properties"].(map[string]any)
			}
		}
	}
	// And the other way: a value nothing reads is dead weight that lies to the reader.
	var walk func(prefix string, m map[string]any)
	walk = func(prefix string, m map[string]any) {
		for k, v := range m {
			full := prefix + k
			if sub, ok := v.(map[string]any); ok && len(sub) > 0 && !used[full] {
				walk(full+".", sub)
				continue
			}
			if !used[full] {
				t.Errorf("values.yaml declares %s and no template reads it", full)
			}
		}
	}
	walk("", vals)
}

func podSpec(t *testing.T, objs map[string]map[string]any) map[string]any {
	t.Helper()
	for k, o := range objs {
		if strings.HasPrefix(k, "Deployment/") {
			spec := o["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
			return spec
		}
	}
	t.Fatal("the chart renders no Deployment")
	return nil
}

func containers(spec map[string]any, key string) []map[string]any {
	var out []map[string]any
	list, _ := spec[key].([]any)
	for _, c := range list {
		out = append(out, c.(map[string]any))
	}
	return out
}

func strs(v any) []string {
	var out []string
	for _, a := range v.([]any) {
		out = append(out, fmt.Sprint(a))
	}
	return out
}

var allOn = map[string]any{
	"allowedHosts": []any{"graphlume.example.internal"},
	"server": map[string]any{
		"profile": "standard", "stateless": true, "checkEdits": false, "watch": true,
		"extraArgs": []any{"--tool-profile=scout"},
	},
	"indexOnStart":        true,
	"extraInitContainers": []any{map[string]any{"name": "clone", "image": "alpine/git:latest"}},
	"networkPolicy":       map[string]any{"enabled": true},
	"imagePullSecrets":    []any{map[string]any{"name": "regcred"}},
}

// Every argument the chart hands to the server or to the indexer parses with
// the command it names, flag names and value types alike.
func TestChartArgumentsAreFlagsTheBinaryHas(t *testing.T) {
	for name, over := range map[string]map[string]any{"defaults": {}, "everything on": allOn} {
		spec := podSpec(t, render(t, over))
		check := func(c map[string]any) {
			args := strs(c["args"])
			root := cli.NewRoot()
			cmd, rest, err := root.Find(args[:1])
			if err != nil || cmd == root {
				t.Errorf("%s: %s: %q is not a graphlume command", name, c["name"], args[0])
				return
			}
			_ = rest
			if err := cmd.ParseFlags(args[1:]); err != nil {
				t.Errorf("%s: %s: `graphlume %s`: %v", name, c["name"], strings.Join(args, " "), err)
			}
		}
		for _, c := range containers(spec, "containers") {
			check(c)
		}
		for _, c := range containers(spec, "initContainers") {
			if c["name"] == "index" {
				check(c)
			}
		}
	}
}

func TestEveryVariantRendersValidYAMLWithConsistentNames(t *testing.T) {
	for name, over := range map[string]map[string]any{
		"defaults":      {},
		"everything on": allOn,
		"no volumes": {
			"persistence": map[string]any{"enabled": false},
			"state":       map[string]any{"enabled": false},
		},
		"claims you bring": {
			"persistence": map[string]any{"existingClaim": "repo"},
			"state":       map[string]any{"existingClaim": "home"},
		},
	} {
		objs := render(t, over)
		spec := podSpec(t, objs)
		for _, v := range containers(map[string]any{"v": spec["volumes"]}, "v") {
			if pvc, ok := v["persistentVolumeClaim"].(map[string]any); ok {
				claim := fmt.Sprint(pvc["claimName"])
				_, made := objs["PersistentVolumeClaim/"+claim]
				brought := claim == "repo" || claim == "home"
				if !made && !brought {
					t.Errorf("%s: volume %s mounts claim %s, which the chart does not make", name, v["name"], claim)
				}
			}
		}
		// every mount names a volume
		vols := map[string]bool{}
		for _, v := range containers(map[string]any{"v": spec["volumes"]}, "v") {
			vols[fmt.Sprint(v["name"])] = true
		}
		for _, key := range []string{"containers", "initContainers"} {
			for _, c := range containers(spec, key) {
				if c["name"] == "clone" {
					continue
				}
				for _, m := range containers(map[string]any{"m": c["volumeMounts"]}, "m") {
					if !vols[fmt.Sprint(m["name"])] {
						t.Errorf("%s: %s mounts %s, which is not a volume", name, c["name"], m["name"])
					}
				}
			}
		}
		if svc := objs["Service/team-graphlume"]; svc == nil {
			t.Errorf("%s: no Service named after the release; got %v", name, keys(objs))
		}
	}
}

func keys(m map[string]map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The pod keeps what docs/security/threat-model.md says it keeps.
func TestPodIsHardened(t *testing.T) {
	spec := podSpec(t, render(t, nil))
	sc := spec["securityContext"].(map[string]any)
	if sc["runAsNonRoot"] != true {
		t.Error("the pod may run as root")
	}
	// The image runs as the user its Dockerfile names; a different uid would
	// still work through fsGroup, but the two must not drift unnoticed.
	df := string(readFile(t, "../../Dockerfile"))
	m := regexp.MustCompile(`(?m)^USER (\d+):(\d+)$`).FindStringSubmatch(df)
	if m == nil {
		t.Fatal("the Dockerfile has no numeric USER")
	}
	for _, k := range []string{"runAsUser", "runAsGroup", "fsGroup"} {
		if fmt.Sprint(sc[k]) != m[1] {
			t.Errorf("%s = %v, the image runs as %s", k, sc[k], m[1])
		}
	}
	if sp, _ := sc["seccompProfile"].(map[string]any); sp["type"] != "RuntimeDefault" {
		t.Error("no RuntimeDefault seccomp profile")
	}
	if spec["automountServiceAccountToken"] != false {
		t.Error("the pod mounts a service account token it never uses")
	}
	for _, c := range containers(spec, "containers") {
		csc := c["securityContext"].(map[string]any)
		if csc["allowPrivilegeEscalation"] != false || csc["readOnlyRootFilesystem"] != true {
			t.Errorf("%s: %v", c["name"], csc)
		}
		if drop := strs(csc["capabilities"].(map[string]any)["drop"]); len(drop) != 1 || drop[0] != "ALL" {
			t.Errorf("%s drops %v, want ALL", c["name"], drop)
		}
		if c["resources"] == nil {
			t.Errorf("%s has no resources", c["name"])
		}
		mounts := map[string]string{}
		for _, m := range containers(map[string]any{"m": c["volumeMounts"]}, "m") {
			mounts[fmt.Sprint(m["mountPath"])] = fmt.Sprint(m["name"])
		}
		// With a read-only root these are the only places the server can write.
		for _, p := range []string{"/workspace", "/home/graphlume", "/tmp"} {
			if mounts[p] == "" {
				t.Errorf("%s: nothing is mounted at %s, which it writes", c["name"], p)
			}
		}
		if m := containers(map[string]any{"m": c["volumeMounts"]}, "m"); len(m) > 0 {
			for _, e := range m {
				if e["mountPath"] == "/etc/graphlume" && e["readOnly"] != true {
					t.Error("the tokens are mounted writable")
				}
			}
		}
	}
	// Tokens: the server warns about a tokens file others can write, so it must not be.
	for _, v := range containers(map[string]any{"v": spec["volumes"]}, "v") {
		if s, ok := v["secret"].(map[string]any); ok && s["defaultMode"].(int) != 0o440 {
			t.Errorf("tokens secret mode %o, want 0440", s["defaultMode"])
		}
	}
}

// The kubelet's probe carries the pod's IP as Host, which the server refuses
// (403) before it answers; the chart has to send a Host the server accepts.
func TestProbesSendAHostTheServerAccepts(t *testing.T) {
	spec := podSpec(t, render(t, nil))
	main := containers(spec, "containers")[0]
	port := fmt.Sprint(main["ports"].([]any)[0].(map[string]any)["name"])
	want := map[string]string{"startupProbe": "/healthz", "livenessProbe": "/healthz", "readinessProbe": "/readyz"}
	for probe, path := range want {
		get := main[probe].(map[string]any)["httpGet"].(map[string]any)
		if get["path"] != path || fmt.Sprint(get["port"]) != port {
			t.Errorf("%s: %v", probe, get)
		}
		hdrs, _ := get["httpHeaders"].([]any)
		if len(hdrs) != 1 || hdrs[0].(map[string]any)["value"] != "localhost" {
			t.Errorf("%s does not send Host: localhost: %v", probe, hdrs)
		}
	}
}

// deploy/k8s/graphlume.yaml says it has the chart's shape with default values.
func TestPlainManifestsMatchTheChartDefaults(t *testing.T) {
	chart := podSpec(t, render(t, nil))
	var plain map[string]any
	for _, doc := range strings.Split(string(readFile(t, "../../deploy/k8s/graphlume.yaml")), "\n---\n") {
		var o map[string]any
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatalf("deploy/k8s/graphlume.yaml: %v", err)
		}
		if o != nil && o["kind"] == "Deployment" {
			plain = o["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		}
	}
	if plain == nil {
		t.Fatal("deploy/k8s/graphlume.yaml has no Deployment")
	}
	norm := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	for _, k := range []string{"securityContext", "automountServiceAccountToken"} {
		if norm(plain[k]) != norm(chart[k]) {
			t.Errorf("%s differs:\n plain %s\n chart %s", k, norm(plain[k]), norm(chart[k]))
		}
	}
	pc, cc := containers(plain, "containers")[0], containers(chart, "containers")[0]
	for _, k := range []string{"securityContext", "resources", "startupProbe", "livenessProbe", "readinessProbe", "volumeMounts", "env", "ports"} {
		if k == "ports" {
			continue // the chart's port is a value
		}
		if norm(pc[k]) != norm(cc[k]) {
			t.Errorf("%s differs:\n plain %s\n chart %s", k, norm(pc[k]), norm(cc[k]))
		}
	}
	strip := func(args []string) []string {
		var out []string
		for _, a := range args {
			if !strings.HasPrefix(a, "--allowed-host=") {
				out = append(out, a)
			}
		}
		sort.Strings(out)
		return out
	}
	if a, b := strip(strs(pc["args"])), strip(strs(cc["args"])); strings.Join(a, " ") != strings.Join(b, " ") {
		t.Errorf("args differ:\n plain %v\n chart %v", a, b)
	}
}

// The systemd unit hides /home and makes the rest read-only, so everything
// the server writes has to be in a path the unit leaves writable: the index
// directory, the audit log, and HOME, where ~/.graphlume keeps the key that
// stamps the index (without it the index is rebuilt at every start).
func TestSystemdUnitCoversWhereTheServerWrites(t *testing.T) {
	unit := string(readFile(t, "../../deploy/systemd/graphlume.service"))
	kv := func(key string) []string {
		var out []string
		for _, l := range strings.Split(unit, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+"="); ok {
				out = append(out, v)
			}
		}
		return out
	}
	if strings.Join(kv("ProtectSystem"), "") != "strict" || strings.Join(kv("ProtectHome"), "") != "yes" {
		t.Fatal("the unit no longer sets ProtectSystem=strict and ProtectHome=yes; this test assumes both")
	}
	writable := strings.Fields(strings.Join(kv("ReadWritePaths"), " "))
	for _, d := range kv("StateDirectory") {
		writable = append(writable, "/var/lib/"+d)
	}
	covered := func(p string) bool {
		for _, w := range writable {
			if p == w || strings.HasPrefix(p, strings.TrimSuffix(w, "/")+"/") {
				return true
			}
		}
		return false
	}
	home := ""
	for _, e := range kv("Environment") {
		if v, ok := strings.CutPrefix(e, "HOME="); ok {
			home = v
		}
	}
	exec := strings.Join(kv("ExecStart"), " ")
	field := func(flag string) string {
		f := strings.Fields(exec)
		for i, w := range f {
			if w == flag && i+1 < len(f) {
				return f[i+1]
			}
			if v, ok := strings.CutPrefix(w, flag+"="); ok {
				return v
			}
		}
		return ""
	}
	project, audit := field("--project"), field("--audit-log")
	if project == "" || audit == "" || home == "" {
		t.Fatalf("the unit needs --project, --audit-log and Environment=HOME: %q %q %q", project, audit, home)
	}
	for what, p := range map[string]string{
		"the index directory": project + "/.graphlume",
		"the audit log":       audit,
		"the index-trust key": home + "/.graphlume/index-trust.key",
		"the audit salt":      home + "/.config/graphlume/audit.salt",
		"the network ledger":  home + "/.graphlume/network.jsonl",
	} {
		if !covered(p) {
			t.Errorf("%s (%s) is outside every writable path of the unit: %v", what, p, writable)
		}
	}
	if covered("/etc/graphlume/tokens.json") {
		t.Error("the tokens file is writable by the service")
	}
}
