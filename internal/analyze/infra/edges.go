package infra

import (
	"path"
	"sort"
	"strings"
)

// Rel is a deployment relationship between two things the manifests name.
type Rel string

const (
	// RelDeploys: a Service reaches a workload, a workload runs an image, a CI
	// job applies a manifest.
	RelDeploys Rel = "deploys"
	// RelBuilds: a Dockerfile's final stage produces an image.
	RelBuilds Rel = "builds"
	// RelProvisions: a CI job applies Terraform that declares a resource.
	RelProvisions Rel = "provisions"
	// RelTriggers: a workflow event starts a job, or a job's completion starts
	// the jobs that need it.
	RelTriggers Rel = "triggers"
	// RelConfigures: a Secret or ConfigMap supplies a workload's environment,
	// or a Dockerfile stage's ENTRYPOINT/CMD sets how its image starts.
	RelConfigures Rel = "configures"
)

// Node kinds of a Link end.
const (
	NodeUnit       = "unit"
	NodeImage      = "image"
	NodeEntrypoint = "entrypoint"
	NodeKeySet     = "key_set"
	NodeEvent      = "event"
)

// Node is one end of a Link: a unit in a manifest, or something a manifest only
// names (an image repository, an entry point, an event).
type Node struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
	Name string `json:"name"`
}

// Link is one derived relationship.
//
// A Link names things; it has no field a value fits in. An environment variable
// is never an end of a Link: where a Secret or ConfigMap supplies a workload,
// the edge runs from the Secret or ConfigMap, and the key names stay on the
// units where the extractor already reports them.
type Link struct {
	Rel        Rel    `json:"rel"`
	From       Node   `json:"from"`
	To         Node   `json:"to"`
	Line       int    `json:"line,omitempty"`
	Confidence string `json:"confidence"`
	Detail     string `json:"detail,omitempty"`
}

const (
	confHigh   = "high"
	confMedium = "medium"
)

// Links derives the deployment relationships a set of manifests states, in a
// deterministic order. Every one is read from the files: a relation whose far
// end is not among them is not invented.
func Links(files []File) []Link {
	var out []Link
	seen := map[Link]struct{}{}
	add := func(l Link) {
		k := l
		k.Line, k.Detail = 0, ""
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		out = append(out, l)
	}
	unit := func(f File, u Unit) Node { return Node{Kind: NodeUnit, Path: f.Path, Name: u.Name} }

	byPath := map[string]File{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	finalStage := func(p string) (Unit, bool) {
		f, ok := byPath[p]
		if !ok || f.Format != FormatDockerfile {
			return Unit{}, false
		}
		for _, u := range f.Units {
			if u.Final {
				return u, true
			}
		}
		return Unit{}, false
	}
	builds := func(dockerfile, image string, line int, detail string) {
		st, ok := finalStage(dockerfile)
		if !ok || image == "" {
			return
		}
		add(Link{Rel: RelBuilds, From: unit(byPath[dockerfile], st), To: Node{Kind: NodeImage, Name: image},
			Line: line, Confidence: confHigh, Detail: detail})
	}

	for _, f := range files {
		switch f.Format {
		case FormatDockerfile:
			for _, u := range f.Units {
				if u.Final && u.Command != "" {
					add(Link{Rel: RelConfigures, From: unit(f, u), To: Node{Kind: NodeEntrypoint, Name: entryName(u.Command)},
						Line: u.Line, Confidence: confHigh, Detail: "ENTRYPOINT/CMD"})
				}
			}
		case FormatCompose:
			for _, u := range f.Units {
				if u.BuildContext == "" && u.Dockerfile == "" {
					continue
				}
				df := u.Dockerfile
				if df == "" {
					df = "Dockerfile"
				}
				df = path.Clean(path.Join(path.Dir(f.Path), u.BuildContext, df))
				builds(df, imageRepo(u.Image), u.Line, "compose build")
			}
		case FormatKubernetes:
			for _, u := range f.Units {
				if u.Image != "" && !strings.HasSuffix(u.Type, "/init") {
					if img := imageRepo(u.Image); img != "" {
						add(Link{Rel: RelDeploys, From: unit(f, u), To: Node{Kind: NodeImage, Name: img},
							Line: u.Line, Confidence: confHigh, Detail: "container image"})
					}
				}
				if len(u.Selector) > 0 {
					for _, w := range f.Units {
						if isServingContainer(w) && nsOf(u.Name) == nsOf(w.Name[:strings.LastIndex(w.Name, "/")]) && subset(u.Selector, w.Labels) {
							add(Link{Rel: RelDeploys, From: unit(f, u), To: unit(f, w),
								Line: u.Line, Confidence: confHigh, Detail: "selector"})
						}
					}
				}
				for _, ref := range configRefs(u) {
					for _, g := range files {
						for _, ks := range g.KeySets {
							if ks.Type == ref.kind && baseName(ks.Name) == ref.name {
								add(Link{Rel: RelConfigures, From: Node{Kind: NodeKeySet, Path: g.Path, Name: ks.Name},
									To: unit(f, u), Line: ref.line, Confidence: confHigh, Detail: ref.how})
							}
						}
					}
				}
			}
		case FormatWorkflow, FormatGitLabCI:
			workflowLinks(f, files, add, builds, unit)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Rel != b.Rel {
			return a.Rel < b.Rel
		}
		if a.From != b.From {
			return nodeLess(a.From, b.From)
		}
		return nodeLess(a.To, b.To)
	})
	return out
}

func workflowLinks(f File, files []File, add func(Link), builds func(string, string, int, string), unit func(File, Unit) Node) {
	var wf Unit
	for _, u := range f.Units {
		if u.Type == "workflow" {
			wf = u
		}
	}
	jobs := map[string]Unit{}
	for _, u := range f.Units {
		if u.Type == "job" {
			jobs[strings.TrimPrefix(u.Name, wf.Name+"/")] = u
		}
	}
	for _, u := range f.Units {
		if u.Type != "job" {
			continue
		}
		if len(u.DependsOn) == 0 {
			for _, ev := range wf.Events {
				add(Link{Rel: RelTriggers, From: Node{Kind: NodeEvent, Name: ev}, To: unit(f, u),
					Line: u.Line, Confidence: confHigh, Detail: "on: " + ev})
			}
		}
		for _, need := range u.DependsOn {
			if n, ok := jobs[need]; ok {
				add(Link{Rel: RelTriggers, From: unit(f, n), To: unit(f, u), Line: u.Line, Confidence: confHigh, Detail: "needs"})
			}
		}
		for _, op := range u.Ops {
			switch op.Verb {
			case opDockerBuild:
				builds(op.File, op.Image, op.Line, "CI docker build")
			case opKubectlApply:
				if op.Path == "" {
					continue
				}
				for _, g := range files {
					if g.Format != FormatKubernetes || !under(g.Path, op.Path) {
						continue
					}
					for _, w := range g.Units {
						if isServingContainer(w) {
							add(Link{Rel: RelDeploys, From: unit(f, u), To: unit(g, w), Line: op.Line,
								Confidence: confMedium, Detail: "kubectl apply " + op.Path})
						}
					}
				}
			case opTerraformApply:
				for _, g := range files {
					if g.Format != FormatTerraform || !under(g.Path, op.Path) {
						continue
					}
					for _, r := range g.Units {
						if strings.HasPrefix(r.Type, "resource:") || r.Type == "module" {
							add(Link{Rel: RelProvisions, From: unit(f, u), To: unit(g, r), Line: op.Line,
								Confidence: confMedium, Detail: "terraform apply " + op.Path})
						}
					}
				}
			}
		}
	}
}

type configRef struct {
	kind, name, how string
	line            int
}

// configRefs lists the Secrets and ConfigMaps a container names — by key
// reference or whole-object envFrom. Names only; the key itself is not an end.
func configRefs(u Unit) []configRef {
	var out []configRef
	for _, k := range u.Env {
		switch k.From {
		case SourceSecret, SourceConfigMap:
			kind := "Secret"
			if k.From == SourceConfigMap {
				kind = "ConfigMap"
			}
			name := k.Ref
			if i := strings.Index(name, ":"); i >= 0 {
				name = name[:i]
			}
			if name != "" {
				out = append(out, configRef{kind, name, string(k.From), k.Line})
			}
		}
	}
	for _, e := range u.EnvFrom {
		out = append(out, configRef{e.Kind, e.Name, "envFrom", e.Line})
	}
	return out
}

// isServingContainer is a Kubernetes container that serves traffic: it has an
// image and is not an init container.
func isServingContainer(u Unit) bool {
	return u.Image != "" && !strings.HasSuffix(u.Type, "/init")
}

// nsOf is the `namespace/` prefix of a Kubernetes object name; a missing
// prefix is the default namespace. A container name is `[ns/]workload/container`,
// so callers strip the container before asking.
func nsOf(name string) string {
	if i := strings.Index(name, "/"); i >= 0 {
		return name[:i]
	}
	return ""
}

func subset(sel, labels []string) bool {
	have := map[string]struct{}{}
	for _, l := range labels {
		have[l] = struct{}{}
	}
	for _, s := range sel {
		if _, ok := have[s]; !ok {
			return false
		}
	}
	return len(sel) > 0
}

// under reports whether file is dir itself or inside it.
func under(file, dir string) bool {
	if dir == "" {
		return false
	}
	if dir == "." {
		return true
	}
	return file == dir || strings.HasPrefix(file, dir+"/")
}

// entryName is the program an ENTRYPOINT/CMD runs: its first word.
func entryName(cmd string) string {
	cmd = strings.TrimSpace(strings.TrimPrefix(cmd, "["))
	cmd = strings.TrimLeft(cmd, `"' `)
	if i := strings.IndexAny(cmd, `"', ]`); i >= 0 {
		cmd = cmd[:i]
	}
	return cmd
}

func nodeLess(a, b Node) bool {
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	return a.Name < b.Name
}
