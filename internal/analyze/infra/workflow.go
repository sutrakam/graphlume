package infra

import (
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// A CI workflow is read for what it does to the deployment: which Dockerfile it
// builds into which image, which manifests it applies, which Terraform
// directory it applies, and which job starts which.
//
// Only the SHAPE of a command is kept. A `run:` block is where tokens get
// echoed, so the text is scanned token by token for the few verbs below and the
// line itself is never stored; `env:` and `with:` values other than the
// build-push inputs named here are never read.

const (
	opDockerBuild    = "docker-build"
	opKubectlApply   = "kubectl-apply"
	opTerraformApply = "terraform-apply"
	// OpRunScript is a step that runs a script file of the repository
	// (`bash scripts/test.sh`, `./deploy.sh`, `python tools/gen.py`).
	OpRunScript = "run-script"
	// OpUses is a local action or reusable workflow (`uses: ./.github/...`).
	OpUses = "uses"
)

func parseWorkflow(file string, src []byte) File {
	f := File{Path: file, Format: FormatWorkflow}
	docs, problems := documents(src)
	f.Problems = append(f.Problems, problems...)
	if len(docs) == 0 {
		return f
	}
	w := newWalk()
	root := docs[0]

	wf := strings.TrimSuffix(path.Base(file), path.Ext(file))
	wfName, ok := cleanName(wf)
	if !ok {
		wfName = "workflow"
	}

	// `on:` is a scalar, a list or a mapping. YAML 1.1 readers turn the key
	// into a boolean; yaml.v3 keeps the text, and both spellings are accepted.
	var events []string
	on := w.field(root, "on")
	if on == nil {
		on = w.field(root, "true")
	}
	switch {
	case on == nil:
	case on.Kind == yaml.ScalarNode:
		events = append(events, w.str(on))
	case on.Kind == yaml.SequenceNode:
		for _, n := range w.items(on) {
			events = append(events, w.str(n))
		}
	default:
		for _, e := range w.entries(on) {
			events = append(events, safe(e.key))
		}
	}
	var evs []string
	for _, e := range events {
		if e != "" && len(evs) < 32 {
			evs = append(evs, e)
		}
	}
	f.Units = append(f.Units, Unit{Name: wfName, Type: "workflow", Line: root.Line, Events: evs})

	defaultDir := w.str(w.path(root, "defaults", "run", "working-directory"))
	for _, j := range w.entries(w.field(root, "jobs")) {
		if len(f.Units) >= maxUnits {
			f.Problems = append(f.Problems, Problem{Reason: ReasonLimit})
			break
		}
		key, ok := cleanName(j.key)
		if !ok {
			continue
		}
		u := Unit{Name: wfName + "/" + key, Type: "job", Line: j.line}
		needs := w.field(j.val, "needs")
		if needs != nil && needs.Kind == yaml.ScalarNode {
			if n, ok := cleanName(text(needs)); ok {
				u.DependsOn = append(u.DependsOn, n)
			}
		}
		for _, n := range w.items(needs) {
			if name, ok := cleanName(text(n)); ok {
				u.DependsOn = append(u.DependsOn, name)
			}
		}
		if p, ok := localUses(text(w.field(j.val, "uses"))); ok {
			u.Ops = append(u.Ops, Op{Verb: OpUses, Path: p, Line: j.line})
		}
		jobDir := w.str(w.path(j.val, "defaults", "run", "working-directory"))
		if jobDir == "" {
			jobDir = defaultDir
		}
		for _, st := range w.items(w.field(j.val, "steps")) {
			if len(u.Ops) >= 128 {
				break
			}
			dir := w.str(w.field(st, "working-directory"))
			if dir == "" {
				dir = jobDir
			}
			if p, ok := localUses(text(w.field(st, "uses"))); ok {
				u.Ops = append(u.Ops, Op{Verb: OpUses, Path: p, Line: st.Line})
			}
			if uses := text(w.field(st, "uses")); strings.HasPrefix(uses, "docker/build-push-action") {
				with := w.field(st, "with")
				if op, ok := buildPushOp(w, with, st.Line); ok {
					u.Ops = append(u.Ops, op)
				}
			}
			if run := w.field(st, "run"); run != nil && run.Kind == yaml.ScalarNode {
				u.Ops = append(u.Ops, scanRun(run.Value, dir, run.Line)...)
			}
		}
		f.Units = append(f.Units, u)
	}
	return f
}

// buildPushOp reads docker/build-push-action's context, file and tags inputs.
func buildPushOp(w *walk, with *yaml.Node, line int) (Op, bool) {
	ctx := w.str(w.field(with, "context"))
	if ctx == "" {
		ctx = "."
	}
	file := w.str(w.field(with, "file"))
	if file == "" {
		file = path.Join(ctx, "Dockerfile")
	}
	op := Op{Verb: opDockerBuild, File: path.Clean(file), Line: line}
	for _, t := range strings.FieldsFunc(text(w.field(with, "tags")), func(r rune) bool { return r == '\n' || r == ',' || r == ' ' }) {
		if img := imageRepo(t); img != "" {
			op.Image = img
			break
		}
	}
	return op, true
}

// scanRun extracts docker build, kubectl apply and terraform apply commands.
func scanRun(script, dir string, line int) []Op {
	var out []Op
	for i, ln := range strings.Split(script, "\n") {
		ln = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(ln), "\\"))
		out = append(out, scriptRuns(ln, dir, line+i)...)
		toks := strings.Fields(ln)
		for len(toks) > 0 && (toks[0] == "sudo" || strings.Contains(toks[0], "=") && !strings.HasPrefix(toks[0], "-")) {
			toks = toks[1:]
		}
		if len(toks) < 2 {
			continue
		}
		at := line + i
		switch {
		case toks[0] == "docker" && (toks[1] == "build" || toks[1] == "buildx" && len(toks) > 2 && toks[2] == "build"):
			op := Op{Verb: opDockerBuild, Line: at}
			ctx := ""
			for k := 2; k < len(toks); k++ {
				t := toks[k]
				switch {
				case (t == "-t" || t == "--tag") && k+1 < len(toks):
					if op.Image == "" {
						op.Image = imageRepo(toks[k+1])
					}
					k++
				case strings.HasPrefix(t, "--tag="):
					if op.Image == "" {
						op.Image = imageRepo(strings.TrimPrefix(t, "--tag="))
					}
				case (t == "-f" || t == "--file") && k+1 < len(toks):
					op.File = toks[k+1]
					k++
				case strings.HasPrefix(t, "--file="):
					op.File = strings.TrimPrefix(t, "--file=")
				case strings.HasPrefix(t, "-"):
					if flagTakesValue(t) && k+1 < len(toks) {
						k++
					}
				default:
					ctx = t
				}
			}
			if ctx == "" {
				ctx = "."
			}
			if op.File == "" {
				op.File = path.Join(dir, ctx, "Dockerfile")
			} else {
				op.File = path.Join(dir, op.File)
			}
			op.File = path.Clean(op.File)
			out = append(out, op)
		case toks[0] == "kubectl" && hasTok(toks, "apply"):
			for k := 1; k+1 < len(toks); k++ {
				if toks[k] == "-f" || toks[k] == "-k" || toks[k] == "--filename" || toks[k] == "--kustomize" {
					out = append(out, Op{Verb: opKubectlApply, Path: cleanOpPath(dir, toks[k+1]), Line: at})
				}
			}
		case toks[0] == "terraform" && (hasTok(toks, "apply")):
			p := dir
			for _, t := range toks[1:] {
				if strings.HasPrefix(t, "-chdir=") {
					p = path.Join(dir, strings.TrimPrefix(t, "-chdir="))
				}
			}
			out = append(out, Op{Verb: opTerraformApply, Path: cleanOpPath("", p), Line: at})
		}
	}
	return out
}

// localUses is the repository path a `uses: ./path` names; a remote action
// (`owner/repo@ref`, `docker://...`) is not in the repository.
func localUses(uses string) (string, bool) {
	uses = strings.TrimSpace(uses)
	if !strings.HasPrefix(uses, "./") || strings.Contains(uses, "$") {
		return "", false
	}
	p := path.Clean(uses)
	if p == "." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

// scriptRuns finds the script files one line of a run block executes, each
// joined to the step's working directory. A segment chained with && or ;
// after `cd dir` runs in dir. A script is a token with a script extension, or
// one starting "./", once the launchers in front of it are dropped (sudo,
// env assignments, `uv run`, `poetry run`, npx, time, exec, source, and an
// interpreter: bash, sh, python, node...). `bash -c '...'` and a command
// run inside a container (`docker compose run svc bash x.sh`) are not read:
// the path there is the container's, not the repository's.
func scriptRuns(ln, dir string, at int) []Op {
	var out []Op
	for _, seg := range splitShell(ln) {
		toks := strings.Fields(seg)
		if len(toks) == 2 && toks[0] == "cd" {
			if d := cleanOpPath(dir, toks[1]); d != "" {
				dir = d
			}
			continue
		}
		t, ok := scriptToken(toks)
		if !ok {
			continue
		}
		if p := cleanOpPath(dir, t); p != "" && !strings.HasPrefix(p, "../") && !strings.HasPrefix(p, "/") {
			out = append(out, Op{Verb: OpRunScript, Path: p, Line: at})
		}
	}
	return out
}

func splitShell(ln string) []string {
	return strings.FieldsFunc(strings.NewReplacer("&&", ";", "||", ";", "|", ";").Replace(ln), func(r rune) bool { return r == ';' })
}

var scriptExts = []string{".sh", ".bash", ".py", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl", ".ps1"}

var launchers = map[string]bool{
	"sudo": true, "npx": true, "bunx": true, "time": true, "exec": true, "source": true, ".": true,
	"bash": true, "sh": true, "zsh": true, "python": true, "python3": true, "node": true, "ruby": true,
	"perl": true, "pwsh": true, "tsx": true, "ts-node": true,
}

// runners are tools whose "run" subcommand launches what follows.
var runners = map[string]bool{"uv": true, "poetry": true, "pipenv": true, "pdm": true, "hatch": true, "bun": true, "deno": true}

func scriptToken(toks []string) (string, bool) {
	interp := false
	for len(toks) > 0 {
		t := toks[0]
		switch {
		case strings.Contains(t, "=") && !strings.HasPrefix(t, "-"):
			toks = toks[1:]
		case runners[t] && len(toks) > 1 && toks[1] == "run":
			toks = toks[2:]
		case launchers[t]:
			interp = interp || (t != "sudo" && t != "time" && t != "exec")
			toks = toks[1:]
		case interp && t == "-c":
			return "", false
		case interp && strings.HasPrefix(t, "-"):
			toks = toks[1:]
		default:
			t = strings.Trim(t, `"'`)
			if strings.ContainsAny(t, "$`*?") {
				return "", false
			}
			for _, e := range scriptExts {
				if strings.HasSuffix(t, e) && len(t) > len(e) {
					return t, true
				}
			}
			return t, !interp && strings.HasPrefix(t, "./") && len(t) > 2
		}
	}
	return "", false
}

func hasTok(toks []string, want string) bool {
	for _, t := range toks {
		if t == want {
			return true
		}
	}
	return false
}

// flagTakesValue reports whether a docker build flag consumes the next token.
func flagTakesValue(t string) bool {
	switch t {
	case "--build-arg", "--target", "--platform", "--secret", "--cache-from", "--cache-to", "--label", "-o", "--output":
		return true
	}
	return false
}

func cleanOpPath(dir, p string) string {
	p = strings.Trim(p, `"'`)
	if p == "" || strings.Contains(p, "$") {
		return ""
	}
	return path.Clean(path.Join(dir, p))
}

// imageRepo reduces an image reference to its repository: no tag, no digest.
// A reference whose repository part is computed ($VAR, ${{ ... }}) is not a
// name, so it returns "".
func imageRepo(ref string) string {
	ref = strings.Trim(strings.TrimSpace(ref), `"'`)
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	slash := strings.LastIndex(ref, "/")
	if i := strings.Index(ref[slash+1:], ":"); i >= 0 {
		ref = ref[:slash+1+i]
	}
	if ref == "" || strings.ContainsAny(ref, "${}") || len(ref) > maxNameBytes {
		return ""
	}
	return ref
}
