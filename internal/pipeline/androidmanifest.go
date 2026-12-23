package pipeline

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// AndroidManifest components.
//
// An AndroidManifest.xml names the classes the system creates: the
// <application>, and each <activity>, <activity-alias>, <service>, <receiver>
// and <provider>, by android:name. Nothing in code constructs them, so without
// the manifest an activity has no caller at all. bindAndroidManifests links
// the manifest's file node to each class it declares:
//
//	AndroidManifest.xml -INSTANTIATES-> com.example.app.TodoActivity
//
// A name is resolved the way the build does: `.TodoActivity` and
// `TodoActivity` are in the module's package (the manifest's package
// attribute, else the namespace its build.gradle(.kts) declares), and a dotted
// name is the class itself. High when a class of that name is in a file under
// the package's directory, medium when one class in the run has the name and
// the package is unknown or does not match, nothing when several do.

var (
	manifestComponent = regexp.MustCompile(`(?s)<(application|activity|activity-alias|service|receiver|provider)\b([^>]*)>`)
	manifestName      = regexp.MustCompile(`\bandroid:name\s*=\s*"([^"]+)"`)
	manifestPackage   = regexp.MustCompile(`<manifest\b[^>]*\bpackage\s*=\s*"([^"]+)"`)
	gradleNamespace   = regexp.MustCompile(`(?m)^\s*namespace\s*(?:=\s*)?["']([\w.]+)["']`)
)

func bindAndroidManifests(ctx context.Context, r *registry.Registry, runID int64) (int, error) {
	files, err := r.RunFilePaths(ctx, runID)
	if err != nil {
		return 0, err
	}
	var manifests []string
	for p := range files {
		if path.Base(p) == "AndroidManifest.xml" {
			manifests = append(manifests, p)
		}
	}
	if len(manifests) == 0 {
		return 0, nil
	}
	sort.Strings(manifests)
	var out []model.Edge
	for _, mp := range manifests {
		src, err := r.FileContent(ctx, runID, mp)
		if err != nil || src == "" {
			continue
		}
		pkg := ""
		if m := manifestPackage.FindStringSubmatch(src); m != nil {
			pkg = m[1]
		} else {
			pkg = moduleNamespace(ctx, r, runID, files, mp)
		}
		var caller int64
		for _, m := range manifestComponent.FindAllStringSubmatchIndex(src, -1) {
			tag := src[m[2]:m[3]]
			attrs := src[m[4]:m[5]]
			nm := manifestName.FindStringSubmatchIndex(attrs)
			if nm == nil {
				continue
			}
			class := attrs[nm[2]:nm[3]]
			fq := qualifyComponent(pkg, class)
			id, conf, err := componentClassID(ctx, r, runID, fq)
			if err != nil {
				return 0, err
			}
			if id == 0 {
				continue
			}
			if caller == 0 {
				if caller, err = r.FileCaller(ctx, runID, files[mp], mp); err != nil {
					return 0, err
				}
			}
			line := strings.Count(src[:m[4]+nm[0]], "\n") + 1
			out = append(out, model.Edge{SrcID: caller, DstID: id, Kind: model.EdgeInstantiates, Confidence: conf,
				Evidence: model.Evidence{FilePath: mp, Range: model.Range{Start: model.Position{Line: line}},
					Source: model.SourceConfig, Detail: "AndroidManifest <" + tag + "> " + class}})
		}
	}
	return r.AddResolvedEdges(ctx, runID, out)
}

// qualifyComponent is the class an android:name names.
func qualifyComponent(pkg, name string) string {
	switch {
	case strings.HasPrefix(name, "."):
		if pkg == "" {
			return name[1:]
		}
		return pkg + name
	case !strings.Contains(name, ".") && pkg != "":
		return pkg + "." + name
	}
	return name
}

// moduleNamespace is the namespace the build file of a manifest's module
// declares: the module is the directory above src/<set>/.
func moduleNamespace(ctx context.Context, r *registry.Registry, runID int64, files map[string]int64, manifest string) string {
	dir := path.Dir(manifest)
	if strings.HasSuffix(path.Dir(dir), "/src") || path.Dir(dir) == "src" {
		dir = path.Dir(path.Dir(dir))
	}
	for _, b := range []string{"build.gradle.kts", "build.gradle"} {
		p := path.Join(dir, b)
		if _, ok := files[p]; !ok {
			continue
		}
		if src, err := r.FileContent(ctx, runID, p); err == nil {
			if m := gradleNamespace.FindStringSubmatch(src); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// componentClassID finds the class a qualified name names.
func componentClassID(ctx context.Context, r *registry.Registry, runID int64, fq string) (int64, model.Confidence, error) {
	simple := fq[strings.LastIndexByte(fq, '.')+1:]
	if simple == "" {
		return 0, "", nil
	}
	hits, err := r.FindSymbolsByName(ctx, runID, simple, "class", 20)
	if err != nil {
		return 0, "", err
	}
	// The package's directory is the one the class's file is in.
	dir := ""
	if i := strings.LastIndexByte(fq, '.'); i > 0 {
		dir = "/" + strings.ReplaceAll(fq[:i], ".", "/")
	}
	var inPkg []registry.SymbolHit
	for _, h := range hits {
		if dir != "" && strings.HasSuffix("/"+path.Dir(h.FilePath), dir) {
			inPkg = append(inPkg, h)
		}
	}
	switch {
	case len(inPkg) == 1:
		return inPkg[0].ID, model.ConfidenceHigh, nil
	case len(inPkg) == 0 && len(hits) == 1:
		return hits[0].ID, model.ConfidenceMedium, nil
	}
	return 0, "", nil
}
