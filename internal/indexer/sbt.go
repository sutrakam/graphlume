package indexer

// isSbtProject reports whether the project carries an sbt build marker.
func isSbtProject(p Project) bool { return p.hasMarker("build.sbt") }
