package indexer

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// An sbt project is driven by sbt and a Bazel project by bazel: the plan asks
// for the tool the run starts. scala/scala-parser-combinators (build.sbt, no
// Gradle file) was reported as "blocked: needs gradle".
func TestJavaProjectRequiresItsOwnBuildTool(t *testing.T) {
	t.Parallel()
	cases := []struct {
		markers []string
		want    []Tool
	}{
		{[]string{"build.sbt"}, []Tool{ToolJava, ToolSbt}},
		// A gradlew in a directory above is found for every Java project
		// (detect.go); it does not make an sbt build a Gradle one.
		{[]string{"build.sbt", "gradlew"}, []Tool{ToolJava, ToolSbt}},
		{[]string{"MODULE.bazel"}, []Tool{ToolJava, ToolBazel}},
		{[]string{"WORKSPACE"}, []Tool{ToolJava, ToolBazel}},
		{[]string{"build.gradle"}, []Tool{ToolJava, ToolGradle}},
		{[]string{"build.gradle", "gradlew"}, []Tool{ToolJava}},
		{[]string{"build.gradle", "build.sbt"}, []Tool{ToolJava, ToolGradle}},
		{[]string{"pom.xml"}, []Tool{ToolJava, ToolMaven}},
		{[]string{"mvnw", "pom.xml"}, []Tool{ToolJava}},
	}
	for _, tc := range cases {
		p := Project{Language: LangJava, Dir: ".", Markers: tc.markers}
		if got := RequiredTools(p, RunnerNative); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("RequiredTools(%v) = %v, want %v", tc.markers, got, tc.want)
		}
	}
}

func TestSbtProjectPlanNamesSbtNotGradle(t *testing.T) {
	t.Parallel()
	root := writeRepo(t, map[string]string{
		"build.sbt":                             "name := \"x\"\n",
		"shared/src/main/scala/x/Parsers.scala": "package x\nobject Parsers { def parse(s: String): Int = s.length }\n",
	})
	// A JDK is present; sbt, Gradle and Maven are not.
	plan, err := NewPlanWith(context.Background(), root, testConfig(root, config.AccuracyAuto),
		Options{Runner: newFakeRunner("java")})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 1 {
		t.Fatalf("steps = %+v, want one", plan.Steps)
	}
	s := plan.Steps[0]
	if !s.Blocked || !reflect.DeepEqual(s.MissingTools, []Tool{ToolSbt}) {
		t.Fatalf("blocked=%v missing=%v, want blocked on sbt alone", s.Blocked, s.MissingTools)
	}
	if strings.Contains(s.Reason, "gradle is not installed") || !strings.Contains(s.Reason, "sbt is not installed") ||
		!strings.Contains(s.Reason, "sbt build (build.sbt)") {
		t.Errorf("reason does not name the real build tool: %q", s.Reason)
	}
	if _, asked := plan.Toolchain.Tools[ToolGradle]; asked {
		t.Errorf("Gradle was probed for an sbt project: %v", plan.Toolchain.Summary())
	}

	// With sbt present the step is blocked only by the build opt-in, and the
	// sentence names sbt as the build it would run.
	plan, err = NewPlanWith(context.Background(), root, testConfig(root, config.AccuracyAuto),
		Options{Runner: newFakeRunner("java", "sbt")})
	if err != nil {
		t.Fatal(err)
	}
	s = plan.Steps[0]
	if len(s.MissingTools) != 0 || !s.NeedsBuildConsent || !strings.Contains(s.Reason, "repository's own sbt build") {
		t.Errorf("missing=%v consent=%v reason=%q", s.MissingTools, s.NeedsBuildConsent, s.Reason)
	}
}
