package indexer

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// A Bazel project is driven by bazel: the plan asks for the tool the run
// starts. An sbt project is not run, so it asks for nothing.
func TestJavaProjectRequiresItsOwnBuildTool(t *testing.T) {
	t.Parallel()
	cases := []struct {
		markers []string
		want    []Tool
	}{
		{[]string{"build.sbt"}, nil},
		// A gradlew in a directory above is found for every Java project
		// (detect.go); it does not make an sbt build a Gradle one.
		{[]string{"build.sbt", "gradlew"}, nil},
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

// The pinned scip-java has no sbt build tool. The step says so, whatever is
// installed and allowed, and asks for no tool and no consent.
func TestSbtProjectIsReportedAsNotSupported(t *testing.T) {
	t.Parallel()
	root := writeRepo(t, map[string]string{
		"build.sbt":                             "name := \"x\"\n",
		"shared/src/main/scala/x/Parsers.scala": "package x\nobject Parsers { def parse(s: String): Int = s.length }\n",
	})
	for _, opts := range []Options{
		{Runner: newFakeRunner("java")},
		{Runner: newFakeRunner("java", "sbt", "scip-java"), AllowRepoBuild: true},
	} {
		plan, err := NewPlanWith(context.Background(), root, testConfig(root, config.AccuracyAuto), opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Steps) != 1 {
			t.Fatalf("steps = %+v, want one", plan.Steps)
		}
		s := plan.Steps[0]
		if !s.Blocked || s.NeedsBuildConsent || s.NeedsProvision || len(s.MissingTools) != 0 {
			t.Errorf("step = %+v, want blocked with nothing asked for", s)
		}
		if !strings.Contains(s.Reason, "sbt build (build.sbt)") || !strings.Contains(s.Reason, "does not index") || strings.Contains(s.Reason, "nstall") {
			t.Errorf("reason = %q", s.Reason)
		}
		if len(plan.Runnable()) != 0 {
			t.Error("an sbt build would be run")
		}
	}
}
