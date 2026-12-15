package infer

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
)

// # Kotlin Multiplatform: what a source set can see
//
// A Kotlin Multiplatform module keeps its code in source sets named for the
// platforms they compile for: `src/commonMain`, `src/jvmMain`, `src/jsMain`,
// `src/nativeMain`, and their `...Test` twins. Code in commonMain is compiled
// for every platform and sees only common code; code in jvmMain sees common
// code and the JVM's, never JavaScript's or Native's. The same holds across
// modules: a module's common code depends on another's common code, and a
// JVM or Android module (whose code is in `src/main` and `src/test`) gets the
// JVM variant of the multiplatform modules it uses.
//
// So a definition in a platform's source set is not a candidate for a call
// written in common code or in another platform's: the compiler would not let
// the call reach it. A held-out project declared `Module.single(kClass, ...)`
// in nativeMain only, and calls in commonTest and in Android tests were bound
// to it at high, as the "single match in an imported package"; `GlobalContext`
// is an object declared once per platform, and an Android activity's
// `GlobalContext.get()` was bound to the JavaScript one.
//
// Like canBind, this drops only what cannot be reached. A source set whose
// name does not say its platform (an intermediate set such as `concurrentMain`
// or `jsAndWasmSharedMain`) is unknown, and an unknown set on either side
// excludes nothing.

// Platform families a Kotlin source set compiles for.
const (
	setUnknown = ""
	setCommon  = "common"
	setJVM     = "jvm"
	setJS      = "js"
	setWasm    = "wasm"
	setNative  = "native"
)

// nativeSetPrefixes start the names of Kotlin/Native source sets, leaf and
// shared alike: iosArm64Main, macosX64Test, linuxX64Main, appleMain, ...
var nativeSetPrefixes = []string{"native", "ios", "macos", "linux", "mingw", "tvos", "watchos", "apple", "androidNative", "posix", "darwin"}

// kotlinSourceSet is the platform family of the source set a path is in: the
// directory after the first `src/` that names one. Unknown when no directory
// does.
func kotlinSourceSet(p string) string {
	segs := strings.Split(p, "/")
	for i := 0; i+2 < len(segs); i++ {
		if segs[i] != "src" {
			continue
		}
		if f := sourceSetFamily(segs[i+1]); f != setUnknown {
			return f
		}
	}
	return setUnknown
}

// sourceSetFamily reads a source set's name. `main` and `test` (and Android's
// `androidTest`, `debug`, ...) are a single-platform module's, which for Kotlin
// is a JVM or Android one.
func sourceSetFamily(name string) string {
	switch name {
	case "main", "test", "androidTest", "testFixtures", "debug", "release", "testDebug", "testRelease", "integrationTest":
		return setJVM
	}
	base := ""
	switch {
	case strings.HasSuffix(name, "Main"):
		base = strings.TrimSuffix(name, "Main")
	case strings.HasSuffix(name, "Test"):
		base = strings.TrimSuffix(name, "Test")
	default:
		return setUnknown
	}
	for _, p := range nativeSetPrefixes {
		if strings.HasPrefix(base, p) {
			return setNative
		}
	}
	switch {
	case base == "common":
		return setCommon
	case base == "jvm" || base == "desktop" || base == "android" || base == "androidUnit" || base == "androidInstrumented" || base == "androidHost" || base == "androidDevice":
		return setJVM
	case base == "js":
		return setJS
	case base == "wasmJs" || base == "wasmWasi" || base == "wasm":
		return setWasm
	}
	return setUnknown
}

// kotlinSetUnreachable reports whether a Kotlin definition is in a source set
// that the source set of the Kotlin file at from cannot see.
func kotlinSetUnreachable(from string, s registry.SymbolIndexEntry) bool {
	if languageOfCandidate(s) != "kotlin" {
		return false
	}
	to := kotlinSourceSet(s.FilePath)
	if to == setUnknown || to == setCommon {
		return false
	}
	at := kotlinSourceSet(from)
	return at != setUnknown && at != to
}
