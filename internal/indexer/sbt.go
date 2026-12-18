package indexer

// isSbtProject reports whether the project carries an sbt build marker.
func isSbtProject(p Project) bool { return p.hasMarker("build.sbt") }

// javaBuildName names, for a sentence, the build scip-java runs for p. Maven
// and Gradle projects keep the wording they always had; an sbt or a Bazel
// project is named as what it is.
func javaBuildName(p Project) string {
	switch javaBuildTool(p) {
	case "sbt":
		return "sbt"
	case "bazel":
		return "Bazel"
	}
	return "Maven or Gradle"
}
