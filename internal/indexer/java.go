package indexer

// javaArgs builds the scip-java argv for one project.
//
// scip-java does not analyse source the way scip-go and scip-typescript do. It
// runs the repository's OWN Maven or Gradle build with an instrumented javac,
// and then reads the SemanticDB files that compilation emitted. Everything
// below exists because that makes indexing inherit every constraint the build
// has, and three real repositories each failed for a different one:
//
//   - spring-boot: Gradle only, and Gradle was not installed. Nothing to do
//     here; the planner reports the missing tool.
//   - spring-petclinic: ships BOTH pom.xml and build.gradle, so scip-java
//     refused to guess and exited with "Multiple build tools detected".
//   - commons-lang: built successfully and emitted no SemanticDB at all,
//     because the javac plugin does not attach at -source 8; raising it then
//     hit the javadoc plugin, then checkstyle.
//
// The first is not fixable from here. The second and third are.
func javaArgs(p Project, indexPath, targetroot string) []string {
	return javaArgsWith(p, indexPath, targetroot, false)
}

// javaArgsWith is javaArgs with, when offline, the Gradle build told to
// resolve nothing from the network (`--offline` after `--`; scip-java v0.14.1
// passes everything after `--` to gradle). A Maven build is made offline by
// the MAVEN_ARGS environment variable instead (see dockerJavaCommand).
func javaArgsWith(p Project, indexPath, targetroot string, offline bool) []string {
	// --targetroot keeps SemanticDB out of the repository's target/ and
	// build/ (scip-java's default is <build dir>/scip-targetroot). Both
	// scip-java flags come before `--`.
	args := []string{"index", "--output", indexPath, "--targetroot", targetroot}

	if tool := javaBuildTool(p); tool != "" {
		// Chosen from the marker FILES, never from their contents: a build
		// script is attacker-controlled text and this value reaches an argv.
		args = append(args, "--build-tool="+tool)
	}

	extra := javaBuildArgs(p)
	if offline && javaBuildTool(p) == "gradle" {
		extra = append(append([]string(nil), extra...), "--offline")
	}
	if len(extra) > 0 {
		// Everything after `--` goes to the build tool rather than to
		// scip-java.
		args = append(args, "--")
		args = append(args, extra...)
	}
	return args
}

// javaBuildTool decides which build to drive when a repository ships more than
// one set of build files.
//
// Maven wins a tie deliberately. A repository carrying both usually carries
// Gradle for the developers and Maven for publishing, the Maven build is the
// more self-contained of the two, and Gradle additionally wants a daemon and a
// wrapper download that a container may not have. Where only one marker is
// present the choice is not a preference at all.
func javaBuildTool(p Project) string {
	maven := p.hasMarker("pom.xml")
	gradle := p.hasMarker("build.gradle") || p.hasMarker("build.gradle.kts") ||
		p.hasMarker("settings.gradle") || p.hasMarker("settings.gradle.kts")

	switch {
	case maven:
		return "maven"
	case gradle:
		return "gradle"
	case isBazelProject(p):
		return "bazel"
	case isSbtProject(p):
		return "sbt"
	default:
		// Saying nothing lets scip-java decide for itself rather than being
		// told something wrong.
		return ""
	}
}

// javaBuildArgs are the flags handed to the build tool.
//
// They turn off work that cannot affect the index and can fail the build. The
// index needs one thing from the build: compilation, with the SemanticDB plugin
// attached. Tests, javadoc, checkstyle, spotbugs, PMD, license audits and
// enforcer rules produce nothing this reads, and each of them independently
// stopped a real repository from being indexed — commons-lang failed first on
// javadoc warnings and then on 49 checkstyle violations, neither of which says
// anything about whether its code can be resolved.
//
// This is not "make the build pass regardless". A compilation error still fails
// the run, because without compilation there is nothing to index.
func javaBuildArgs(p Project) []string {
	switch javaBuildTool(p) {
	case "maven":
		return []string{
			// The goals come FIRST and are not optional. Passing anything after
			// `--` REPLACES scip-java's own goal list, so a build given only
			// properties runs with no lifecycle phase at all and Maven exits
			// with "No goals have been specified for this build". That failure
			// hides well: commons-lang survived it because its pom declares a
			// defaultGoal, and spring-petclinic did not.
			"clean", "verify",
			"-DskipTests",
			"-Dmaven.test.skip=true",
			"-Dmaven.javadoc.skip=true",
			"-Dcheckstyle.skip=true",
			"-Dspotbugs.skip=true",
			"-Dpmd.skip=true",
			"-Dcpd.skip=true",
			"-Drat.skip=true",
			"-Dlicense.skip=true",
			"-Denforcer.skip=true",
			"-Danimal.sniffer.skip=true",
			"-Djacoco.skip=true",
			// Gives the forked compiler one JVM option, so Maven hands the
			// javac scip-java substitutes a -J argument. That substitute is a
			// bash script under `set -u`, and with no -J argument it expands
			// an empty array, which bash 3.2 -- macOS's /bin/bash -- rejects
			// as unbound: the script exits before javac runs and Maven
			// reports a bare "Compilation failure" (pay-core, Spring Boot
			// 3.4 on JDK 25). An initial heap only: no ceiling is set, so the
			// compiler keeps whatever memory it would have had.
			"-Dmaven.compiler.meminitial=64m",
			// Properties only past this point, never a flag: scip-java adds
			// its own --batch-mode, and a second one broke its parsing.
		}
	case "gradle":
		// Only compilation, asked for directly: `classes` compiles the main
		// sources in every project that has them and runs nothing else. The
		// earlier `build -x test -x javadoc -x checkstyleMain` failed outright
		// on any project without a checkstyle plugin ("Task 'checkstyleMain'
		// not found", spring-petclinic-kotlin), since Gradle refuses to
		// exclude a task that does not exist.
		return []string{"classes"}
	default:
		return nil
	}
}

// KotlinCovered says whether scip-java's run on this project compiles Kotlin.
// It does through Gradle only. Checked against the latest scip-java release
// (v0.14.2, docs/getting-started.md): the build tool table lists Kotlin as
// supported for Gradle and not supported for Maven, and names the
// kotlin-maven-plugin as unsupported. A repository with both build files is
// driven by Maven (javaBuildTool). A
// Kotlin file in such a project keeps its tree-sitter grade; it is not
// counted as compiler-covered.
func KotlinCovered(p Project) bool { return javaBuildTool(p) == "gradle" }

// JavaLanguageFamily is the file languages scip-java reads for this project:
// Java always, Kotlin only where KotlinCovered. Scala never: the documentation
// of the pinned release (v0.14.1, docs/getting-started.md) lists Java and
// Kotlin, and no Scala and no sbt.
func JavaLanguageFamily(p Project) map[string]bool {
	fam := map[string]bool{"java": true}
	if KotlinCovered(p) {
		fam["kotlin"] = true
	}
	return fam
}
