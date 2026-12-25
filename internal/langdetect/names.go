package langdetect

import (
	"path"
	"strings"
)

// fileNames maps whole file names, in lower case, that the library has no
// entry for although the grammar is compiled in.
var fileNames = map[string]string{
	"dockerfile":      "dockerfile",
	"containerfile":   "dockerfile",
	"go.work":         "gomod",
	"meson.options":   "meson",
	"doxyfile":        "doxygen",
	"doxyfile.in":     "doxygen",
	"ssh_config":      "ssh_config",
	"sshd_config":     "ssh_config",
	"git-rebase-todo": "git_rebase",
	"hyprland.conf":   "hyprlang",
	"hyprpaper.conf":  "hyprlang",
	"hypridle.conf":   "hyprlang",
	"hyprlock.conf":   "hyprlang",
}

// exactNames are names whose spelling carries the meaning: todo.txt is the
// file format of that name where TODO.txt is prose, and an OpenFOAM case is
// made of files with fixed names and no extension.
var exactNames = map[string]string{
	"todo.txt": "todotxt",
	"done.txt": "todotxt",
	"Kconfig":  "kconfig",

	"controlDict": "foam", "fvSchemes": "foam", "fvSolution": "foam", "fvOptions": "foam",
	"blockMeshDict": "foam", "snappyHexMeshDict": "foam", "decomposeParDict": "foam",
	"createPatchDict": "foam", "topoSetDict": "foam", "setFieldsDict": "foam",
	"transportProperties": "foam", "turbulenceProperties": "foam",
	"thermophysicalProperties": "foam", "momentumTransport": "foam", "physicalProperties": "foam",
}

// variantNames are names a variant is written after, with a dot or a hyphen:
// Dockerfile.dev, Dockerfile-prod, Kconfig.debug. A variant whose extension
// belongs to a language is that language (Dockerfile.sh, kconfig.go).
var variantNames = []struct{ prefix, language string }{
	{"dockerfile", "dockerfile"},
	{"containerfile", "dockerfile"},
	{"kconfig", "kconfig"},
	{"doxyfile", "doxygen"},
}

// namedLanguage is the language a file's name states, or "". It is asked
// before the library, which reads every *.txt as a Vim help file.
func namedLanguage(rel string) string {
	base := path.Base(rel)
	if g, ok := exactNames[base]; ok {
		return g
	}
	lower := strings.ToLower(base)
	if g, ok := fileNames[lower]; ok {
		return g
	}
	if isRequirements(rel) {
		return "requirements"
	}
	for _, v := range variantNames {
		rest, ok := strings.CutPrefix(lower, v.prefix)
		if !ok || len(rest) < 2 || (rest[0] != '.' && rest[0] != '-') {
			continue
		}
		if ext := path.Ext(lower); ext == "" || extensionDefault(ext) == "" {
			return v.language
		}
	}
	return ""
}

// isRequirements reports whether a path is a pip requirements or constraints
// file: requirements-prod.txt, dev-requirements.txt, requirements.in,
// constraints.txt, or any of those extensions in a directory named
// requirements.
func isRequirements(rel string) bool {
	lower := strings.ToLower(rel)
	stem, ext := strings.TrimSuffix(path.Base(lower), path.Ext(lower)), path.Ext(lower)
	if ext != ".txt" && ext != ".in" {
		return false
	}
	return strings.HasPrefix(stem, "requirements") || strings.HasSuffix(stem, "requirements") ||
		stem == "constraints" || strings.HasPrefix(stem, "constraints-") ||
		path.Base(path.Dir(lower)) == "requirements"
}
