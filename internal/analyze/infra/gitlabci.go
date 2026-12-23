package infra

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// A GitLab CI pipeline is read the way a GitHub workflow is: which jobs exist,
// which job starts which, and the build, apply and provision commands their
// scripts run. Its units carry the same Types ("workflow", "job") so the same
// links are derived from them.
//
// `needs:` is the dependency where it is written. Where it is not, GitLab runs
// a job after every job of the previous stage, and that is the dependency
// recorded — the stage order is stated in the file (`stages:`, or GitLab's
// default build/test/deploy). Hidden jobs (`.name`) are templates and are not
// units. `variables:` values are never read; `include:` entries are reported
// as units by the file or template they name.

// gitlabReserved are the top-level keys that are not jobs.
var gitlabReserved = map[string]bool{
	"default": true, "include": true, "stages": true, "variables": true, "workflow": true,
	"image": true, "services": true, "cache": true, "before_script": true, "after_script": true,
	"types": true,
}

var gitlabDefaultStages = []string{".pre", "build", "test", "deploy", ".post"}

func parseGitLabCI(file string, src []byte) File {
	f := File{Path: file, Format: FormatGitLabCI}
	docs, problems := documents(src)
	f.Problems = append(f.Problems, problems...)
	if len(docs) == 0 {
		return f
	}
	w := newWalk()
	root := docs[0]
	// A pipeline is a mapping; a bare document marker or a scalar has no
	// jobs, and its node carries no line inside the file.
	if root.Kind != yaml.MappingNode {
		return f
	}
	const wfName = "gitlab-ci"
	f.Units = append(f.Units, Unit{Name: wfName, Type: "workflow", Line: root.Line})

	inc := w.field(root, "include")
	incs := w.items(inc)
	if inc != nil && inc.Kind != yaml.SequenceNode {
		incs = []*yaml.Node{inc}
	}
	for _, n := range incs {
		target := text(n)
		if target == "" {
			target = text(w.field(n, "local"))
		}
		if target == "" {
			target = text(w.field(n, "template"))
		}
		if name, ok := cleanName(strings.TrimPrefix(target, "/")); ok {
			f.Units = append(f.Units, Unit{Name: name, Type: "include", Line: n.Line})
		}
	}

	stages := gitlabDefaultStages
	if s := w.items(w.field(root, "stages")); len(s) > 0 {
		stages = nil
		for _, n := range s {
			stages = append(stages, text(n))
		}
	}
	order := map[string]int{}
	for i, s := range stages {
		order[s] = i
	}

	type job struct {
		u     Unit
		stage int
		needs bool
	}
	var jobs []job
	byStage := map[int][]string{}
	for _, e := range w.entries(root) {
		if gitlabReserved[e.key] || strings.HasPrefix(e.key, ".") {
			continue
		}
		if v := w.deref(e.val); v == nil || v.Kind != yaml.MappingNode {
			continue
		}
		if len(f.Units)+len(jobs) >= maxUnits {
			f.Problems = append(f.Problems, Problem{Reason: ReasonLimit})
			break
		}
		key, ok := cleanName(e.key)
		if !ok {
			continue
		}
		stage := "test"
		if s := text(w.field(e.val, "stage")); s != "" {
			stage = s
		}
		idx, known := order[stage]
		if !known {
			idx = -1
		}
		j := job{u: Unit{Name: wfName + "/" + key, Type: "job", Line: e.line}, stage: idx}
		if needs := w.field(e.val, "needs"); needs != nil {
			j.needs = true
			for _, n := range w.items(needs) {
				name := text(n)
				if name == "" {
					name = text(w.field(n, "job"))
				}
				if dep, ok := cleanName(name); ok {
					j.u.DependsOn = append(j.u.DependsOn, dep)
				}
			}
		}
		for _, k := range []string{"before_script", "script", "after_script"} {
			s := w.field(e.val, k)
			lines := w.items(s)
			if s != nil && s.Kind == yaml.ScalarNode {
				lines = []*yaml.Node{s}
			}
			for _, l := range lines {
				if len(j.u.Ops) >= 128 {
					break
				}
				if l.Kind == yaml.ScalarNode {
					j.u.Ops = append(j.u.Ops, scanRun(l.Value, "", l.Line)...)
				}
			}
		}
		if idx >= 0 {
			byStage[idx] = append(byStage[idx], key)
		}
		jobs = append(jobs, j)
	}
	for _, j := range jobs {
		if !j.needs && j.stage > 0 {
			for prev := j.stage - 1; prev >= 0; prev-- {
				if len(byStage[prev]) > 0 {
					j.u.DependsOn = append(j.u.DependsOn, byStage[prev]...)
					break
				}
			}
		}
		f.Units = append(f.Units, j.u)
	}
	return f
}
