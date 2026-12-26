package indexer

// isSbtProject reports whether the project carries an sbt build marker.
func isSbtProject(p Project) bool { return p.hasMarker("build.sbt") }

// JavaBuildCovered reports whether scip-java can index p's build at all: the
// pinned release has no sbt build tool.
func JavaBuildCovered(p Project) bool { return javaBuildTool(p) != "sbt" }

// javaBuildName names, for a sentence, the build scip-java runs for p. Maven
// and Gradle projects keep the wording they always had; a Bazel project is
// named as what it is, and an sbt one never runs (projectBlock).
func javaBuildName(p Project) string {
	if javaBuildTool(p) == "bazel" {
		return "Bazel"
	}
	return "Maven or Gradle"
}
