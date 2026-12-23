package pipeline

import (
	"context"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/infra"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// The deploy chain: from a compose service to the Dockerfile stage that
// builds it, from that stage to the source file its ENTRYPOINT/CMD starts,
// and from a CI job to the script files its steps run and the local actions
// and reusable workflows it uses.
//
//	stage   -BUILDS->  service   compose build (context, dockerfile, target)
//	stage   -CALLS->   file      ENTRYPOINT/CMD names or implies the file
//	job     -CALLS->   file      a run: step executes the script
//	job     -CALLS->   file      uses: ./.github/actions/x (its action.yml)
//	job     -TRIGGERS-> workflow uses: ./.github/workflows/x.yml
//
// Every far end is a file of the index, and a file is reached through its
// synthetic top-level symbol (FileCaller), so a script with no definitions
// still has a node. Each manifest says what it builds or runs, so the edge is
// high when the file is written in the manifest. It is medium when the file is
// a tool's convention (`fastapi run` with no path, `dotnet X.dll`), when it was
// found by name under the context rather than at the path written, or when a
// compose service without a build of its own takes one from a sibling compose
// file that declares the same service.
//
// The manifests are parsed again from the index's own copy (file_blobs), which
// is what infra_units was written from, so the pass reads no disk and needs no
// column for commands or CI steps. It is run whole on every resolve and is
// idempotent like BindInfraUnits.

// DeployChainStats reports one pass.
type DeployChainStats struct {
	Manifests int
	Edges     int
}

// bindDeployChain writes the deploy-chain edges of a run.
func bindDeployChain(ctx context.Context, r *registry.Registry, runID int64) (DeployChainStats, error) {
	var st DeployChainStats
	manifests, err := r.ChainManifests(ctx, runID)
	if err != nil || len(manifests) == 0 {
		return st, err
	}
	files, err := r.RunFilePaths(ctx, runID)
	if err != nil {
		return st, err
	}
	units, err := r.UnitSymbols(ctx, runID)
	if err != nil {
		return st, err
	}

	parsed := map[string]infra.File{}
	var order []string
	for _, m := range manifests {
		src, err := r.FileContent(ctx, runID, m)
		if err != nil {
			continue // a manifest whose copy was not kept: nothing to read
		}
		f, ok := infra.Parse(m, []byte(src))
		if !ok {
			continue
		}
		parsed[m] = f
		order = append(order, m)
	}
	st.Manifests = len(order)

	c := chain{r: r, ctx: ctx, runID: runID, files: files, units: units, fileSym: map[string]int64{}}

	// Compose: service -> Dockerfile stage, and the contexts each Dockerfile
	// is built from.
	contexts := map[string][]string{}
	builds := map[string]composeBuild{} // dir + "\x00" + service -> the build a compose file declares
	for _, m := range order {
		f := parsed[m]
		if f.Format != infra.FormatCompose {
			continue
		}
		for _, u := range f.Units {
			if b, ok := composeBuildOf(m, u); ok {
				builds[path.Dir(m)+"\x00"+u.Name] = b
			}
		}
	}
	for _, m := range order {
		f := parsed[m]
		if f.Format != infra.FormatCompose {
			continue
		}
		for _, u := range f.Units {
			b, own := composeBuildOf(m, u)
			conf := model.ConfidenceHigh
			if !own {
				// An override file's service with no build of its own is the
				// service a sibling compose file builds.
				if b, own = builds[path.Dir(m)+"\x00"+u.Name]; !own {
					continue
				}
				conf = model.ConfidenceMedium
			}
			df, ok := parsed[b.dockerfile]
			if !ok || df.Format != infra.FormatDockerfile {
				continue
			}
			stage, ok := targetStage(df, b.target)
			if !ok {
				continue
			}
			contexts[b.dockerfile] = appendUnique(contexts[b.dockerfile], b.context)
			detail := "compose build " + b.dockerfile
			if b.target != "" {
				detail += " target " + b.target
			}
			if b.from != m {
				detail += " (declared in " + b.from + ")"
			}
			c.edge(b.dockerfile, stage.Name, m, u.Name, model.EdgeBuilds, conf, m, u.Line, detail)
		}
	}

	for _, m := range order {
		f := parsed[m]
		switch f.Format {
		case infra.FormatDockerfile:
			ctxs := appendUnique(contexts[m], path.Dir(m))
			for _, u := range f.Units {
				if u.Command == "" {
					continue
				}
				c.entry(m, u, ctxs)
			}
		case infra.FormatWorkflow, infra.FormatGitLabCI:
			for _, u := range f.Units {
				for _, op := range u.Ops {
					c.op(m, u, op, parsed)
				}
			}
		}
	}

	written, err := r.AddResolvedEdges(ctx, runID, c.out)
	st.Edges = written
	if err == nil {
		err = c.err
	}
	return st, err
}

type composeBuild struct {
	from, dockerfile, context, target string
}

// composeBuildOf is the Dockerfile, context and target a compose service's
// own build: names, repository-relative.
func composeBuildOf(manifest string, u infra.Unit) (composeBuild, bool) {
	if u.BuildContext == "" && u.Dockerfile == "" {
		return composeBuild{}, false
	}
	bc := u.BuildContext
	if bc == "" {
		bc = "."
	}
	ctxDir, ok := manifestRelative(manifest, bc)
	if !ok {
		return composeBuild{}, false
	}
	df := u.Dockerfile
	if df == "" {
		df = "Dockerfile"
	}
	if strings.HasPrefix(df, "/") || strings.Contains(df, "://") {
		return composeBuild{}, false
	}
	full := path.Clean(path.Join(ctxDir, df))
	if full == "." || strings.HasPrefix(full, "../") {
		return composeBuild{}, false
	}
	return composeBuild{from: manifest, dockerfile: full, context: ctxDir, target: u.Target}, true
}

// targetStage is the stage a build stops at: the one named target, or the
// last.
func targetStage(df infra.File, target string) (infra.Unit, bool) {
	for _, s := range df.Units {
		if (target != "" && s.Name == target) || (target == "" && s.Final) {
			return s, true
		}
	}
	return infra.Unit{}, false
}

type chain struct {
	r       *registry.Registry
	ctx     context.Context
	runID   int64
	files   map[string]int64
	units   map[string]int64
	fileSym map[string]int64
	out     []model.Edge
	err     error
}

func unitKey(p, name string) string { return registry.UnitKey(p, name) }

// edge writes one unit -> unit edge.
func (c *chain) edge(fromPath, fromName, toPath, toName string, kind model.EdgeKind, conf model.Confidence, evPath string, line int, detail string) {
	src, dst := c.units[unitKey(fromPath, fromName)], c.units[unitKey(toPath, toName)]
	c.add(src, dst, kind, conf, evPath, line, detail)
}

func (c *chain) add(src, dst int64, kind model.EdgeKind, conf model.Confidence, evPath string, line int, detail string) {
	if src == 0 || dst == 0 || src == dst {
		return
	}
	c.out = append(c.out, model.Edge{
		SrcID: src, DstID: dst, Kind: kind, Confidence: conf,
		Evidence: model.Evidence{
			FilePath: evPath,
			Range:    model.Range{Start: model.Position{Line: line}},
			Source:   model.SourceConfig,
			Detail:   detail,
		},
	})
}

// file returns the top-level symbol of an indexed file, creating it.
func (c *chain) file(p string) int64 {
	if id, ok := c.fileSym[p]; ok {
		return id
	}
	fid, ok := c.files[p]
	if !ok {
		return 0
	}
	id, err := c.r.FileCaller(c.ctx, c.runID, fid, p)
	if err != nil {
		if c.err == nil {
			c.err = err
		}
		return 0
	}
	c.fileSym[p] = id
	return id
}

// entry links a Dockerfile stage to the file its command starts.
func (c *chain) entry(df string, u infra.Unit, contexts []string) {
	src := c.units[unitKey(df, u.Name)]
	if src == 0 {
		return
	}
	for _, e := range infra.EntryCandidates(u.Command) {
		for _, dir := range contexts {
			p, exact := c.find(dir, e.Path)
			if p == "" {
				continue
			}
			conf := model.ConfidenceHigh
			if !e.Named || !exact {
				conf = model.ConfidenceMedium
			}
			c.add(src, c.file(p), model.EdgeCalls, conf, df, u.Line, "ENTRYPOINT/CMD "+entryName(u.Command))
			return
		}
	}
}

// find is the indexed file rel names under dir: dir/rel itself (exact), or
// else the one file under dir whose path ends in /rel (the WORKDIR the image
// copied it to is not the context's layout).
func (c *chain) find(dir, rel string) (string, bool) {
	if dir == "." {
		dir = ""
	}
	p := path.Clean(path.Join(dir, rel))
	if _, ok := c.files[p]; ok {
		return p, true
	}
	var hit string
	for f := range c.files {
		if (dir == "" || strings.HasPrefix(f, dir+"/")) && strings.HasSuffix(f, "/"+rel) {
			if hit != "" {
				return "", false // two candidates: not one file
			}
			hit = f
		}
	}
	return hit, false
}

// entryName is the program an ENTRYPOINT/CMD runs, for the evidence detail.
func entryName(cmd string) string {
	cmd = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(cmd), "["))
	cmd = strings.TrimLeft(cmd, `"' `)
	if i := strings.IndexAny(cmd, `"',]`); i >= 0 {
		cmd = cmd[:i]
	}
	return strings.TrimSpace(cmd)
}

// op links a CI job to a script it runs or a local action or workflow it uses.
func (c *chain) op(manifest string, job infra.Unit, op infra.Op, parsed map[string]infra.File) {
	src := c.units[unitKey(manifest, job.Name)]
	if src == 0 || op.Path == "" {
		return
	}
	switch op.Verb {
	case infra.OpRunScript:
		if _, ok := c.files[op.Path]; ok {
			c.add(src, c.file(op.Path), model.EdgeCalls, model.ConfidenceHigh, manifest, op.Line, "run: "+op.Path)
		}
	case infra.OpUses:
		if f, ok := parsed[op.Path]; ok && f.Format == infra.FormatWorkflow {
			for _, u := range f.Units {
				if u.Type == "workflow" {
					c.edge(manifest, job.Name, op.Path, u.Name, model.EdgeTriggers, model.ConfidenceHigh, manifest, op.Line, "uses: ./"+op.Path)
				}
			}
			return
		}
		for _, name := range []string{"action.yml", "action.yaml"} {
			p := path.Join(op.Path, name)
			if _, ok := c.files[p]; ok {
				c.add(src, c.file(p), model.EdgeCalls, model.ConfidenceHigh, manifest, op.Line, "uses: ./"+op.Path)
				return
			}
		}
	}
}

// manifestRelative resolves a build context against the manifest's directory;
// "" is the repository root, and ok is false for a URL or a path outside it.
func manifestRelative(manifest, p string) (string, bool) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" || strings.Contains(p, "://") || strings.HasPrefix(p, "/") {
		return "", false
	}
	j := path.Clean(path.Join(path.Dir(manifest), p))
	switch {
	case j == ".":
		return "", true
	case j == ".." || strings.HasPrefix(j, "../"):
		return "", false
	}
	return j, true
}

func appendUnique(xs []string, x string) []string {
	for _, y := range xs {
		if y == x {
			return xs
		}
	}
	return append(xs, x)
}
