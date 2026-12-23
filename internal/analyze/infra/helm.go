package infra

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Helm is the format this package is least able to read, and says so.
//
// A chart's templates are not YAML. They are Go templates that PRODUCE YAML, and
// rendering them requires Helm's engine, the chart's values, and whatever
// `--set` flags the deploy pipeline passes. Two options were available:
//
//   - Guess. Strip the `{{ … }}` actions and parse what is left. This yields
//     service names like `-api` and images like `:`, and a report full of
//     objects that do not exist is worse than a report that says it could not
//     read the file — because the second sends someone to look and the first
//     does not.
//
//   - Say so. A template is reported as present and unrendered, with its path.
//
// This does the second. What it CAN read honestly is the chart's identity
// (Chart.yaml) and its configuration surface (values.yaml key names), which is
// the half of a chart that is plain data — and the values keys are exactly the
// answer to "which config key does this deployment actually set".

func parseChart(path string, src []byte) File {
	f := File{Path: path, Format: FormatHelm}
	docs, problems := documents(src)
	f.Problems = append(f.Problems, problems...)
	if len(docs) == 0 {
		return f
	}
	w := newWalk()
	root := docs[0]

	name, ok := cleanName(text(w.field(root, "name")))
	if !ok {
		return f
	}
	u := Unit{Name: name, Type: "Chart", Line: root.Line}
	// A chart's appVersion names the application it deploys, which is the one
	// fact in Chart.yaml that connects it to a repository's own code.
	if v := w.str(w.field(root, "appVersion")); v != "" {
		u.Image = v
	}
	for _, d := range w.items(w.field(root, "dependencies")) {
		if dep, ok := cleanName(text(w.field(d, "name"))); ok {
			u.DependsOn = append(u.DependsOn, dep)
		}
		if len(u.DependsOn) >= 128 {
			break
		}
	}
	f.Units = append(f.Units, u)
	return f
}

// parseValues reads a values file as a set of dotted key names.
//
// Values files hold credentials as often as any other configuration file — a
// chart with `postgresql.auth.password` in its values is the normal case, not
// the pathological one — so this reads key paths and stops. It is the same
// treatment internal/analyze/config gives a YAML config file, applied to the
// file Helm actually reads.
func parseValues(path string, src []byte) File {
	f := File{Path: path, Format: FormatHelm}
	docs, problems := documents(src)
	f.Problems = append(f.Problems, problems...)
	if len(docs) == 0 {
		return f
	}
	w := newWalk()

	base := path
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	name, ok := cleanName(base)
	if !ok {
		name = "values"
	}

	ks := KeySet{Name: name, Type: "helm-values", Line: docs[0].Line}
	flattenKeys(w, docs[0], "", 0, &ks)
	if len(ks.Keys) > 0 {
		f.KeySets = append(f.KeySets, ks)
	}
	if w.exhausted() {
		f.Problems = append(f.Problems, Problem{
			Reason: ReasonLimit,
			Detail: "document exceeded the node budget; read in part only",
		})
	}
	return f
}

// flattenKeys walks a mapping into dotted paths, bounded in both depth and
// count.
//
// Both bounds are load-bearing rather than decorative: without them a generated
// document of 20,000 nested keys builds ever-longer dotted paths and runs the
// secret-name matcher over each, which is quadratic in the document. That exact
// shape hung the test suite in internal/analyze/config before its bounds were
// added; this package inherits the lesson rather than the incident.
func flattenKeys(w *walk, n *yaml.Node, prefix string, depth int, ks *KeySet) {
	if depth > yamlMaxDepth || len(ks.Keys) >= maxKeys {
		return
	}
	for _, e := range w.entries(n) {
		if len(ks.Keys) >= maxKeys {
			return
		}
		seg, ok := cleanName(e.key)
		if !ok {
			// A segment that is not nameable makes the whole subtree
			// unnameable: a path a caller cannot write is not a path, and
			// joining the raw text in anyway is how a value reaches a key name.
			continue
		}
		path := seg
		if prefix != "" {
			path = prefix + "." + seg
		}
		// The JOINED path is re-validated, not just the segment.
		//
		// FuzzParse found this: a self-referential anchor (`spec: &s` with
		// `containers: *s` beneath it) makes each level append the same segment
		// again, and after enough levels the dotted path is longer than any name
		// can be. Emitting it produces a key nobody can look up, and — the
		// reason this matters beyond tidiness — a name that this package would
		// itself refuse if handed it back is no longer a name it has checked.
		// Both the key and its subtree are dropped, since every path below is
		// longer still.
		if !plausibleName(path) {
			continue
		}
		v := w.deref(e.val)
		if v != nil && v.Kind == yaml.MappingNode {
			// The parent is reported too: `postgresql.auth` is a real prefix
			// that a --set overrides as a block.
			ks.Keys = append(ks.Keys, EnvKey{
				Name: path, Line: e.line, From: SourceLiteral, Secret: isSecretName(path),
			})
			flattenKeys(w, v, path, depth+1, ks)
			continue
		}
		ks.Keys = append(ks.Keys, EnvKey{
			Name: path, Line: e.line, From: SourceLiteral, Secret: isSecretName(path),
		})
	}
}

// parseHelmTemplate reports a template rather than rendering one.
//
// A template that happens to contain no actions is ordinary YAML and is read as
// Kubernetes — some charts carry a plain manifest in templates/ — but the
// format stays "helm", because that is where the file lives and what a reader
// needs to know to change it.
func parseHelmTemplate(path string, src []byte) File {
	f := File{Path: path, Format: FormatHelm}
	if looksTemplated(src) {
		f.Problems = append(f.Problems, Problem{
			Reason: ReasonTemplated,
			Detail: "Go template actions; rendering needs helm and a values file",
		})
		readHelmTemplateText(&f, path, src)
		return f
	}
	docs, problems := documents(src)
	f.Problems = append(f.Problems, problems...)
	readKubernetes(&f, newWalk(), docs)
	return f
}

// What an unrendered template still states in plain text.
//
// Rendering is out of reach, but two things in a template need no rendering to
// read, because neither depends on a value:
//
//   - `{{ .Values.frontend.cymbalBranding }}` names a key of values.yaml. That
//     is a reference, by name, and it is the only statement in the chart that
//     the key is used at all.
//   - `- name: CYMBAL_BRANDING` followed by `value:` or `valueFrom:` is a
//     container environment variable. The line is literal YAML whatever the
//     actions around it do; an `if` can leave it out of one release, which makes
//     it a variable the chart CAN set, the same claim a values key makes.
//
// When the two meet on one entry (`value: {{ .Values.a.b | quote }}`) the
// reference carries the variable's name, which is the link from a values key to
// the environment variable the code reads.
//
// Nothing else is taken: no object names, no images, no ports. Those are the
// fields an action usually builds, and a name with a hole in it is not a name.

var (
	helmValuesRef = regexp.MustCompile(`\.Values\.([A-Za-z_][A-Za-z0-9_-]*(?:\.[A-Za-z_][A-Za-z0-9_-]*)*)`)
	helmEnvName   = regexp.MustCompile(`^\s*-\s*name:\s*["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?\s*$`)
	helmEnvValue  = regexp.MustCompile(`^\s*(?:value|valueFrom):`)
)

// maxTemplateLines bounds one template.
const maxTemplateLines = 50000

func readHelmTemplateText(f *File, path string, src []byte) {
	var (
		seen     = map[string]struct{}{}
		env      = KeySet{Name: fileBase(path), Type: "helm-template-env"}
		declared = map[string]bool{}
		// Env entry names awaiting their value line. More than one when an
		// if/else chooses the name and the branches share the value:
		//
		//	{{- if … }}
		//	- name: SPANNER_CONNECTION_STRING
		//	{{- else }}
		//	- name: REDIS_ADDR
		//	{{- end }}
		//	  value: …
		pending   []helmPending
		afterCtrl bool // a control line came after the last pending name
		inAction  bool // inside {{ … }} carried over from the line before
	)
	for i, raw := range strings.Split(string(src), "\n") {
		if i >= maxTemplateLines {
			f.Problems = append(f.Problems, Problem{Reason: ReasonLimit, Detail: "template read in part only"})
			break
		}
		var actions string
		actions, inAction = helmActions(raw, inAction)
		trimmed := strings.TrimSpace(raw)

		envName := ""
		switch {
		case trimmed == "" || strings.HasPrefix(trimmed, "#"):
		case strings.HasPrefix(trimmed, "{{") && strings.HasSuffix(trimmed, "}}"):
			// A control line between an entry's name and its value.
			afterCtrl = len(pending) > 0
		case len(pending) > 0 && helmEnvValue.MatchString(raw):
			for _, p := range pending {
				if k, ok := newEnvKey(p.name, p.line, SourceLiteral, ""); ok && !declared[k.Name] && len(env.Keys) < maxKeys {
					declared[k.Name] = true
					if env.Line == 0 {
						env.Line = p.line
					}
					env.Keys = append(env.Keys, k)
				}
			}
			// The value is attributed to a variable only when the name is not
			// a choice between several.
			if len(pending) == 1 {
				if n, ok := cleanName(pending[0].name); ok {
					envName = n
				}
			}
			pending, afterCtrl = nil, false
		default:
			m := helmEnvName.FindStringSubmatch(raw)
			if m == nil || !afterCtrl || len(pending) >= 8 {
				pending = nil
			}
			afterCtrl = false
			if m != nil {
				pending = append(pending, helmPending{m[1], i + 1})
			}
		}

		if actions == "" {
			continue
		}
		for _, m := range helmValuesRef.FindAllStringSubmatch(actions, -1) {
			f.addRead(seen, KeyRead{Name: m[1], Line: i + 1, Mechanism: MechanismHelmValues, EnvName: envName})
		}
	}
	if len(env.Keys) > 0 {
		f.KeySets = append(f.KeySets, env)
	}
}

type helmPending struct {
	name string
	line int
}

// helmActions returns the text of a line that sits inside `{{ … }}`, comments
// excluded, and whether an action is still open at the end of the line.
func helmActions(line string, open bool) (string, bool) {
	if !open && !strings.Contains(line, "{{") {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		if !open {
			j := strings.Index(line[i:], "{{")
			if j < 0 {
				break
			}
			i += j + 2
			open = true
			continue
		}
		j := strings.Index(line[i:], "}}")
		body := line[i:]
		if j >= 0 {
			body = line[i : i+j]
		}
		if t := strings.TrimLeft(body, "- \t"); !strings.HasPrefix(t, "/*") {
			b.WriteString(body)
			b.WriteByte(' ')
		}
		if j < 0 {
			break
		}
		i += j + 2
		open = false
	}
	return b.String(), open
}
