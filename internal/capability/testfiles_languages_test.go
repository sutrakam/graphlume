package capability

import "testing"

// TestEveryLanguagesTestFileNameIsATest: the usual test file name of each
// language, in a directory whose own name says nothing.
func TestEveryLanguagesTestFileNameIsATest(t *testing.T) {
	for _, p := range []string{
		"util/math_test.cc", "util/math_test.cpp", "util/math_test.cxx", "util/math_test.c",
		"base/math_unittest.cc", "base/math_unittest.cpp", "util/MathTest.cpp", "util/MathTests.cpp", "util/math_test.mm",
		"lib/cart_test.dart", "lib/cart_test.exs", "src/cart_test.kt", "src/CartTest.kt", "src/CartTest.java",
		"lib/cart_test.go", "lib/cart_test.py", "lib/cart_test.rb", "lib/cart_spec.rb", "lib/cart_test.rs",
		"src/cart.test.ts", "src/cart.spec.tsx", "src/cart.test.mjs", "src/cart.test.cjs", "src/cart.spec.mts",
		"src/CartTest.cs", "src/CartTests.cs", "src/CartTest.php", "src/CartTests.swift", "src/CartTest.swift",
		"src/CartSpec.scala", "src/CartTest.scala", "src/CartSuite.scala", "src/CartSpec.groovy", "src/CartTest.groovy",
		"src/cart_test.clj", "src/cart_spec.lua", "src/cart_test.lua", "src/CartSpec.hs", "src/cart_SUITE.erl",
	} {
		if !IsTestPath(p) {
			t.Errorf("IsTestPath(%q) = false", p)
		}
	}
	for _, p := range []string{
		"util/math.cc", "util/latest.cc", "util/contest.cpp", "util/Contest.cpp", "util/Latest.swift", "lib/attest.dart",
		"lib/latest.exs", "src/Spec.scala", "src/latest.c", "src/OfficeSuite.kt", "src/inspec.lua",
	} {
		if IsTestPath(p) {
			t.Errorf("IsTestPath(%q) = true", p)
		}
	}
}
