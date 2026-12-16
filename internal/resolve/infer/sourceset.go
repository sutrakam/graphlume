package infer

import (
	"strconv"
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

// # An expect declaration and its actuals are one declaration
//
// Kotlin Multiplatform declares `expect class Buffer` in common code and an
// `actual class Buffer` for each platform, with every member declared again
// (`actual override fun readUtf8()`). A call names ONE declaration: from
// common code the expect one, from a platform's code the actual of that
// platform when it declares one, and the expect one otherwise. Left as they
// were, the copies made every call on a Buffer ambiguous between files.
//
// The copies are the candidates of one name and one qualified name in one
// package of one module, at least one of them marked `actual` and the rest in
// one file: the expect declaration (a member of an expect class carries no
// marker of its own).

// kotlinExpectActual narrows cands, in place, to one declaration of each
// expect/actual set, chosen for a call written in the file at from.
func kotlinExpectActual(from string, cands []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	anyActual := false
	for _, c := range cands {
		if c.KotlinActual {
			anyActual = true
			break
		}
	}
	if !anyActual || len(cands) < 2 {
		return cands
	}
	keep := map[string]string{} // set key -> file kept
	type set struct {
		expectFiles, actualFiles []string
	}
	sets := map[string]*set{}
	for _, c := range cands {
		k, ok := kotlinSetKey(c)
		if !ok {
			continue
		}
		s := sets[k]
		if s == nil {
			s = &set{}
			sets[k] = s
		}
		if c.KotlinActual {
			s.actualFiles = appendOnce(s.actualFiles, c.FilePath)
		} else {
			s.expectFiles = appendOnce(s.expectFiles, c.FilePath)
		}
	}
	for k, s := range sets {
		if len(s.expectFiles) != 1 || len(s.actualFiles) == 0 {
			continue
		}
		chosen := s.expectFiles[0]
		if at := sourceSetBase(from); at != "" {
			var mine []string
			for _, f := range s.actualFiles {
				if sourceSetBase(f) == at {
					mine = append(mine, f)
				}
			}
			if len(mine) == 1 {
				chosen = mine[0]
			}
		}
		keep[k] = chosen
	}
	if len(keep) == 0 {
		return cands
	}
	out := cands[:0]
	for _, c := range cands {
		if k, ok := kotlinSetKey(c); ok {
			if f, narrowed := keep[k]; narrowed && f != c.FilePath {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// kotlinSetKey names the expect/actual set a Kotlin candidate would belong
// to: its module (the path before `src/`), its package directory (the path
// after the source set's language directory) and its qualified name.
func kotlinSetKey(c registry.SymbolIndexEntry) (string, bool) {
	if languageOfCandidate(c) != "kotlin" {
		return "", false
	}
	qual, ok := qualOf(c)
	if !ok {
		return "", false
	}
	segs := strings.Split(c.FilePath, "/")
	for i := 0; i+3 < len(segs); i++ {
		if segs[i] != "src" {
			continue
		}
		set := segs[i+1]
		if strings.HasSuffix(set, "Main") || strings.HasSuffix(set, "Test") || sourceSetFamily(set) != setUnknown {
			// Test code and main code are separate compilations.
			mod := strings.Join(segs[:i], "/") + "\x00" + strconv.FormatBool(strings.HasSuffix(strings.ToLower(set), "test"))
			pkg := strings.Join(segs[i+3:len(segs)-1], "/")
			return mod + "\x00" + pkg + "\x00" + qual + "\x00" + c.Kind, true
		}
	}
	return "", false
}

func appendOnce(xs []string, x string) []string {
	for _, y := range xs {
		if y == x {
			return xs
		}
	}
	return append(xs, x)
}

// sourceSetBase is the platform a source set's name states, for matching a
// caller's set with the set of an actual declaration: jvm for jvmMain and
// jvmTest. "" for common code, for a set that is not a multiplatform one
// (`main`), and for no set at all. An intermediate set (nativeMain) is
// matched only by itself: it cannot see the actuals of the leaf sets
// beneath it (mingwX64Main, unixMain).
func sourceSetBase(p string) string {
	segs := strings.Split(p, "/")
	for i := 0; i+2 < len(segs); i++ {
		if segs[i] != "src" {
			continue
		}
		set := segs[i+1]
		base := strings.TrimSuffix(strings.TrimSuffix(set, "Main"), "Test")
		if base == set || base == "" || base == "common" {
			return ""
		}
		return base
	}
	return ""
}
