package infer

import "testing"

func TestKotlinSourceSet(t *testing.T) {
	for p, want := range map[string]string{
		"core/src/commonMain/kotlin/a/A.kt":        setCommon,
		"core/src/commonTest/kotlin/a/A.kt":        setCommon,
		"core/src/jvmMain/kotlin/a/A.kt":           setJVM,
		"core/src/androidUnitTest/kotlin/a/A.kt":   setJVM,
		"app/src/main/java/a/A.kt":                 setJVM,
		"app/src/test/kotlin/a/A.kt":               setJVM,
		"core/src/jsMain/kotlin/a/A.kt":            setJS,
		"core/src/wasmJsMain/kotlin/a/A.kt":        setWasm,
		"core/src/iosArm64Test/kotlin/a/A.kt":      setNative,
		"core/src/nativeMain/kotlin/a/A.kt":        setNative,
		"core/src/concurrentMain/kotlin/a/A.kt":    setUnknown,
		"core/src/jsAndWasmSharedMain/kotlin/A.kt": setUnknown,
		"src/a/A.kt": setUnknown,
		"A.kt":       setUnknown,
	} {
		if got := kotlinSourceSet(p); got != want {
			t.Errorf("kotlinSourceSet(%q) = %q, want %q", p, got, want)
		}
	}
}
