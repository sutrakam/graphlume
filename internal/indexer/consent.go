package indexer

import (
	"errors"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// ErrRepoBuildNotAllowed is returned by Executor.Run for an indexer that would
// run the repository's own build when nobody agreed to it.
var ErrRepoBuildNotAllowed = errors.New("indexer: running this repository's build was not agreed to")

// consentLanguages are the languages whose indexer can execute code the
// repository chooses: compile_commands.json (C++), MSBuild targets and NuGet
// restore (C#), Maven or Gradle (Java), and build scripts and proc macros
// (Rust, which otherwise runs in a safe mode).
var consentLanguages = []Language{LangCPP, LangCSharp, LangJava, LangRust}

// runsRepoBuild reports whether lang's indexer executes code the repository
// chooses under any runner. Java is listed whatever the runner: Maven or
// Gradle in a container still runs the repository's build scripts and
// plugins, only inside the container. Rust is not: without consent it runs
// with build scripts and macros off.
func runsRepoBuild(lang Language) bool {
	switch lang {
	case LangCPP, LangCSharp, LangJava:
		return true
	default:
		return false
	}
}

// repoBuildForbidden is the error for running lang's indexer while a
// restriction layer forbids repository builds (allow_repo_build: false), or
// nil. It wins over --allow-repo-build, recorded consent and the runner.
func repoBuildForbidden(r security.Restrictions, lang Language) error {
	if !r.RepoBuildForbidden() || !runsRepoBuild(lang) {
		return nil
	}
	return fmt.Errorf("%w: %s: %s forbids repository builds (allow_repo_build: false)",
		ErrRepoBuildNotAllowed, lang, r.RepoBuildForbiddenBy)
}

// needsBuildConsent reports whether running lang's indexer under runner
// executes repository code and so must have consent. Rust is not listed: it
// runs with build scripts and macros off unless consent is given.
func needsBuildConsent(lang Language, runner string) bool {
	switch lang {
	case LangCPP, LangCSharp:
		return true
	case LangJava:
		return runner != RunnerDocker
	default:
		return false
	}
}

// buildConsentFrom is the per-language consent the user config records for
// cfg.RepoRoot (accuracy.indexers.repo_builds). RepoBuildAllowed already
// applies the restrictions, so a forbidden build is false here.
func buildConsentFrom(cfg config.Config) map[Language]bool {
	out := make(map[Language]bool, len(consentLanguages))
	for _, l := range consentLanguages {
		if cfg.RepoBuildAllowed(string(l)) {
			out[l] = true
		}
	}
	return out
}

// ciProvedFrom is the set of languages the user answered "CI only" for in
// cfg.RepoRoot.
func ciProvedFrom(cfg config.Config) map[Language]bool {
	out := map[Language]bool{}
	for _, l := range consentLanguages {
		if cfg.CIProved(string(l)) {
			out[l] = true
		}
	}
	return out
}

// buildAllowed is the effective consent for lang: the blanket
// --allow-repo-build, or this language's own recorded agreement. Neither
// counts while a restriction layer forbids repository builds: the Executor
// applies that itself rather than trusting whoever built it to have filtered
// AllowRepoBuild and BuildAllowedFor.
func (e *Executor) buildAllowed(lang Language) bool {
	if e.Restrictions.RepoBuildForbidden() {
		return false
	}
	if e.AllowRepoBuild {
		return true
	}
	return e.BuildAllowedFor != nil && e.BuildAllowedFor(lang)
}
