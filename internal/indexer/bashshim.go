package indexer

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// scip-java runs the build with javac replaced by a bash script of its own
// (#!/usr/bin/env bash, set -eu) that expands "${LAUNCHER_ARGS[@]}". When
// Maven passes no -J option that array is empty, and bash before 4.4 --
// macOS's /bin/bash is 3.2 -- rejects an empty array under set -u as
// unbound. The script exits before javac runs: Maven reports a bare
// "Compilation failure" or, with maven-compiler-plugin 3.13 and later, "Could
// not retrieve version" from the `javac -version` probe it makes first.
// spring-petclinic and pay-core both failed this way on a stock Mac.
//
// When the bash a build would find is older than 4.4, a native scip-java run
// gets a directory ahead of PATH holding a `bash` shim. It touches only
// scip-java's own stand-ins (a javac or java script in a scip-java temporary
// directory): it runs a copy in which each quoted "${name[@]}" is rewritten
// to ${name[@]+"${name[@]}"}, which expands to the same words when the array
// has elements and to nothing when it has none, without the error, on every
// bash. Anything else -- mvnw, a build's own scripts, bash -c -- goes to the
// real bash unchanged.

// bashShimScript is the shim. REAL is the real bash, WORK where patched
// copies are written for the length of one run.
const bashShimScript = `#!/bin/sh
# Written by GraphLume for scip-java runs on bash older than 4.4.
# See internal/indexer/bashshim.go in the GraphLume source.
case "${1:-}" in
*/scip-java*/bin/javac | */scip-java*/bin/java)
	if [ -f "$1" ]; then
		script=$1
		shift
		patched=$(mktemp "WORK/run.XXXXXX") || exit 1
		sed -e 's/"\${\([A-Za-z_][A-Za-z0-9_]*\)\[@\]}"/${\1[@]+"${\1[@]}"}/g' "$script" >"$patched" || exit 1
		"REAL" "$patched" "$@"
		rc=$?
		rm -f "$patched"
		exit $rc
	fi
	;;
esac
exec "REAL" "$@"
`

var (
	bashShimOnce sync.Once
	bashShimDir  string
)

// oldBashShim returns the directory to put ahead of PATH for a native
// scip-java run, or "" when the bash on PATH is 4.4 or later, when there is
// no bash, when the shim cannot be written, or on Windows.
func oldBashShim(env []string) string {
	if runtime.GOOS == "windows" {
		return ""
	}
	bashShimOnce.Do(func() {
		real := lookPathIn("bash", envLast(env, "PATH"))
		if real == "" || !bashBefore44(real) {
			return
		}
		dir := download.UserDir(filepath.Join("shims", "bash"))
		work := filepath.Join(dir, "work")
		if err := os.MkdirAll(work, 0o700); err != nil {
			return
		}
		script := []byte(shimFor(real, work))
		path := filepath.Join(dir, "bash")
		if cur, err := os.ReadFile(path); err != nil || !bytes.Equal(cur, script) { //nolint:gosec // GraphLume's own user directory
			if err := os.WriteFile(path, script, 0o700); err != nil { //nolint:gosec // an executable shim, owner only
				return
			}
		}
		bashShimDir = dir
	})
	return bashShimDir
}

func shimFor(real, work string) string {
	return strings.NewReplacer("REAL", real, "WORK", work).Replace(bashShimScript)
}

// bashBefore44 asks bash its version.
func bashBefore44(bash string) bool {
	out, err := exec.Command(bash, "-c", `echo "${BASH_VERSINFO[0]} ${BASH_VERSINFO[1]}"`).Output() //nolint:gosec // the bash on PATH, a fixed argument
	if err != nil {
		return false
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return false
	}
	major, err1 := strconv.Atoi(f[0])
	minor, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return major < 4 || (major == 4 && minor < 4)
}

// envLast is key's value in env, the last setting winning as it does for a
// process.
func envLast(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v
		}
	}
	return ""
}

// lookPathIn finds name in a PATH value.
func lookPathIn(name, path string) string {
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		if p := filepath.Join(dir, name); isExecutableFile(p) {
			return p
		}
	}
	return ""
}
