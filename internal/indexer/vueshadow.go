package indexer

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// VueShadowDir is where, with vue_mirrors: shadow, the .vue mirrors of a
// TypeScript project are written, relative to the project directory.
const VueShadowDir = ".graphlume/shadow"

// VueShadowMarker, inside VueShadowDir, says the shadow is GraphLume's and
// current for this pass.
const VueShadowMarker = ".graphlume-vue-shadow"

const vueShadowDirSuffix = "-vueshadow"

// vueShadowStandIn writes, into dir, a tsconfig that sees the project and its
// Vue shadow as one tree (rootDirs), and returns dir. It reports false when
// the project has no shadow.
func vueShadowStandIn(projectDir, dir string) (string, bool) {
	shadow := filepath.Join(projectDir, filepath.FromSlash(VueShadowDir))
	if _, err := os.Stat(filepath.Join(shadow, VueShadowMarker)); err != nil {
		return "", false
	}
	pd, sd := filepath.ToSlash(projectDir), filepath.ToSlash(shadow)
	cfg := map[string]any{
		"compilerOptions": map[string]any{"rootDirs": []string{pd, sd}, "allowJs": true, "noEmit": true},
		"include":         []string{pd + "/**/*.ts", pd + "/**/*.tsx", pd + "/**/*.js", sd + "/**/*.ts"},
		"exclude":         []string{pd + "/node_modules", pd + "/dist"},
	}
	if own := filepath.Join(projectDir, "tsconfig.json"); fileExists(own) {
		cfg["extends"] = filepath.ToSlash(own)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil || os.MkdirAll(dir, 0o750) != nil || os.WriteFile(filepath.Join(dir, "tsconfig.json"), b, 0o600) != nil {
		return "", false
	}
	return dir, true
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}
