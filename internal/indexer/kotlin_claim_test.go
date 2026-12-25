package indexer

import (
	"strings"
	"testing"
)

// scip-java compiles Kotlin through Gradle only (its Maven Kotlin plugin
// support is not implemented upstream), so a Maven build must not be counted
// as covering Kotlin, and the advertised claim must say so.
func TestKotlinCoverageClaimMatchesIndexer(t *testing.T) {
	gradle := Project{Language: LangJava, Markers: []string{"build.gradle.kts"}}
	maven := Project{Language: LangJava, Markers: []string{"pom.xml"}}
	both := Project{Language: LangJava, Markers: []string{"build.gradle", "pom.xml"}}
	if !KotlinCovered(gradle) {
		t.Error("a Gradle build should cover Kotlin")
	}
	if KotlinCovered(maven) || KotlinCovered(both) {
		t.Error("a Maven build (which wins a tie) must not cover Kotlin")
	}
	claim := addsFor(LangJava)
	if !strings.Contains(claim, "Kotlin") || !strings.Contains(claim, "Gradle") {
		t.Errorf("claim must limit Kotlin to Gradle: %q", claim)
	}
	if fam := JavaLanguageFamily(maven); fam["kotlin"] || !fam["java"] {
		t.Errorf("maven family = %v", fam)
	}
	if JavaLanguageFamily(gradle)["scala"] || JavaLanguageFamily(maven)["scala"] {
		t.Error("the pinned scip-java indexes no Scala")
	}
	if fam := JavaLanguageFamily(gradle); !fam["kotlin"] {
		t.Errorf("gradle family = %v", fam)
	}
}
