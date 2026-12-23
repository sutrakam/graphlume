package indexer

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// inferredDirSuffix names the directory, beside the index in the output
// directory, that holds the tsconfig GraphLume infers for a project that has
// none.
const inferredDirSuffix = "-inferred"

// inferScanLimit matches scip-typescript's own inference, which stops after
// 1000 directory entries.
const inferScanLimit = 1000

// writeInferredTsconfig writes into dir the tsconfig scip-typescript's
// --infer-tsconfig would have written into the project itself
// (inferTsconfig.js, 0.3.14): the TypeScript defaults when the project has a
// .ts or .tsx file in its first 1000 entries, allowJs when it has only
// JavaScript. Unlike that flag, nothing is written into the project.
//
// projectDir is the project as the indexer will see it (a container path
// under docker); scanDir is the same directory on this machine, which is
// what is read. Globs use forward slashes, which TypeScript accepts on every
// platform.
func writeInferredTsconfig(dir, projectDir, scanDir string) error {
	hasTS := false
	seen := 0
	_ = filepath.WalkDir(scanDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is skipped, as upstream skips it
		}
		seen++
		if seen > inferScanLimit {
			return filepath.SkipAll
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", ".graphlume":
				return filepath.SkipDir
			}
			return nil
		}
		n := d.Name()
		if (strings.HasSuffix(n, ".ts") || strings.HasSuffix(n, ".tsx")) && !strings.HasSuffix(n, ".d.ts") {
			hasTS = true
			return filepath.SkipAll
		}
		return nil
	})
	base := strings.TrimSuffix(filepath.ToSlash(projectDir), "/")
	compilerOptions := map[string]any{}
	if !hasTS {
		compilerOptions["allowJs"] = true
	}
	cfg := map[string]any{
		"compilerOptions": compilerOptions,
		"include":         []string{base + "/**/*"},
		// TypeScript's default exclude, which an explicit include does not
		// bring with it when the tsconfig lives elsewhere.
		"exclude": []string{base + "/node_modules", base + "/bower_components", base + "/jspm_packages"},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "tsconfig.json"), b, 0o600)
}

// isInferredStandIn reports whether args run scip-typescript on an inferred
// tsconfig GraphLume wrote.
func isInferredStandIn(args []string) bool {
	return len(args) > 0 && hasArg(args, "--cwd") && strings.HasSuffix(args[len(args)-1], inferredDirSuffix)
}
