package indexer

import (
	"context"
	"sort"

	"github.com/sutrakam/graphlume/internal/config"
)

// SuggestMinFiles is how many files with definitions a language needs in the
// index before a missing indexer for it is worth a line of output. A repository
// with three Python scripts beside a Go service is not asking for scip-python,
// and a hint printed for every stray file would be noise people learn to skip.
const SuggestMinFiles = 10

// LanguageFiles is how many indexed files with definitions one language has, as
// the index names the language.
type LanguageFiles struct {
	Language string
	Files    int64
}

// Suggestion says that a language in the index would gain compiler-proven
// answers from an indexer that is not installed, and what to run about it.
// Producing one installs nothing.
type Suggestion struct {
	Language Language `json:"language"`
	Indexer  Indexer  `json:"indexer"`
	Files    int64    `json:"files"`
	// Adds is what the indexer would add, in a sentence.
	Adds string `json:"adds"`
	// Command is what to run: `graphlume indexers install` where GraphLume
	// has a pin it can verify, the tool's own install line otherwise.
	Command string `json:"command"`
	// Pinned says which of the two Command is.
	Pinned bool `json:"pinned"`
}

// indexerLanguage maps the language a file is indexed as to the language of the
// indexer that reads it. Go is absent on purpose: the type checker built into
// this binary reads it, so nothing is ever missing.
var indexerLanguage = map[string]Language{
	"typescript": LangTypeScript, "tsx": LangTypeScript, "javascript": LangTypeScript, "jsx": LangTypeScript,
	"vue": LangTypeScript, "svelte": LangTypeScript,
	"python": LangPython,
	"java":   LangJava, "kotlin": LangJava, "scala": LangJava,
	"c": LangCPP, "cpp": LangCPP,
	"rust":   LangRust,
	"csharp": LangCSharp, "c_sharp": LangCSharp,
	"ruby": LangRuby,
}

// Suggest lists, for each language with at least SuggestMinFiles files with
// definitions whose indexer is not installed, what installing it would add.
//
// It asks only whether the binary can be found (Provisioner.Available): no
// download, no prompt, no build. A language the user excluded in
// accuracy.indexers.languages is left out, since they said they do not want
// it, and accuracy fast returns nothing, since it promises no compiler pass.
func Suggest(ctx context.Context, r Runner, cfg config.Config, langs []LanguageFiles) []Suggestion {
	if cfg.Accuracy == config.AccuracyFast {
		return nil
	}
	if r == nil {
		r = ExecRunner{}
	}
	files := map[Language]int64{}
	for _, l := range langs {
		if il, ok := indexerLanguage[l.Language]; ok {
			files[il] += l.Files
		}
	}
	allowed := languageFilter(cfg.IndexerLanguages)
	containers := containerLanguages(cfg.IndexerContainers)
	prov := &Provisioner{Runner: r, Policy: cfg.ProvisionPolicy, RunnerKind: runnerFor(cfg.IndexerRunner, nil, ""), Containers: containers,
		Restrictions: cfg.Restrictions}

	var out []Suggestion
	for il, n := range files {
		if n < SuggestMinFiles || (allowed != nil && !allowed[il]) {
			continue
		}
		pin, ok := PinFor(il)
		if !ok {
			continue
		}
		runner := runnerFor(cfg.IndexerRunner, containers, il)
		if suggestInstalled(ctx, prov, r, pin, runner) {
			continue
		}
		s := Suggestion{Language: il, Indexer: pin.Indexer, Files: n, Adds: addsFor(il)}
		switch {
		case pin.Channel == ChannelUser:
			s.Command = pin.InstallHint
		case il == LangRust && hasRustup(r):
			s.Command = "rustup component add rust-analyzer"
		case pin.Channel == ChannelDocker && runner != RunnerDocker:
			// Installed only as a container image; natively it is the user's.
			s.Command = "set accuracy.indexers.runner to docker in your user config, then run " +
				"`graphlume indexers install`, or install scip-java yourself (https://sourcegraph.github.io/scip-java/)"
		case pin.verifiable() != nil:
			s.Command = "install " + pin.Binary + " yourself"
		default:
			s.Command, s.Pinned = "graphlume indexers install", true
			if il == LangCSharp {
				// The install alone proves nothing: the run is what needs the
				// opt-in, and `indexers install` installs and runs.
				s.Command = "graphlume indexers install --allow-repo-build"
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Language < out[j].Language })
	return out
}

func addsFor(l Language) string {
	what := "compiler-proven callers and references, and proof that a name is a use of something else"
	switch l {
	case LangTypeScript:
		return what + " for TypeScript and JavaScript"
	case LangPython:
		return what + " for Python"
	case LangJava:
		return what + " for Java and Scala, and for Kotlin under a Gradle build (a Maven build leaves Kotlin without compiler proof)"
	case LangCPP:
		return what + " for C and C++ (needs a compile_commands.json, and --allow-repo-build to run, since it executes the compilers that file names)"
	case LangRust:
		return what + " for Rust (without --allow-repo-build it runs without the repository's build scripts and procedural macros, so code they generate stays graded)"
	case LangCSharp:
		return what + " for C# (.NET) (needs --allow-repo-build to run, since it loads the project through MSBuild and restores its packages)"
	case LangRuby:
		return what + " for Ruby"
	}
	return what
}

// suggestInstalled says whether the indexer is usable, asking as little as
// possible: finding the binary on PATH is enough, so `status` does not start a
// Node program per language just to read a version it will not print. Only a
// container image has to be asked about by the daemon.
func suggestInstalled(ctx context.Context, prov *Provisioner, r Runner, pin Pin, runner string) bool {
	if runner == RunnerDocker && pin.Channel == ChannelDocker {
		_, ok := prov.Available(ctx, pin)
		return ok
	}
	_, err := r.LookPath(pin.Binary)
	return err == nil
}

func hasRustup(r Runner) bool {
	_, err := r.LookPath("rustup")
	return err == nil
}

// Unread is a group of languages in the index that no compiler pass can read,
// and why.
type Unread struct {
	Languages []string `json:"languages"`
	Files     int64    `json:"files"`
	Reason    string   `json:"reason"`
}

// projectMarkers names the files that tell Detect a language's project, for
// the languages whose code is not indexed without one.
var projectMarkers = map[Language]string{
	LangJava:       "a Maven, Gradle, sbt or Bazel build file",
	LangTypeScript: "a tsconfig.json or package.json",
	LangRust:       "a Cargo.toml",
	LangCSharp:     "a .csproj or .sln",
	LangRuby:       "a Gemfile or a gemspec",
	LangPython:     "a pyproject.toml, setup.py or requirements.txt",
	LangCPP:        "a compile_commands.json",
}

// WithoutPass says why languages of the index have no compiler-proven edge:
// GraphLume has no indexer for them, or it has one and no project was found
// for it to read. planned holds the languages a compiler step was planned for,
// whose own line says what became of it; when it is nil the plan is not known
// yet and only the first reason is given.
func WithoutPass(langs []LanguageFiles, planned map[Language]bool) []Unread {
	none := Unread{Reason: "GraphLume has no compiler indexer for it, so its edges are graded high at most"}
	missing := map[Language]*Unread{}
	for _, l := range langs {
		if l.Files == 0 || l.Language == "go" {
			continue
		}
		il, ok := indexerLanguage[l.Language]
		if !ok {
			none.Languages = append(none.Languages, l.Language)
			none.Files += l.Files
			continue
		}
		if planned == nil || planned[il] {
			continue
		}
		u := missing[il]
		if u == nil {
			pin, ok := PinFor(il)
			if !ok || projectMarkers[il] == "" {
				continue
			}
			u = &Unread{Reason: "no project found for " + string(pin.Indexer) + " to read: it needs " + projectMarkers[il]}
			missing[il] = u
		}
		u.Languages = append(u.Languages, l.Language)
		u.Files += l.Files
	}
	out := []Unread{}
	if len(none.Languages) > 0 {
		if len(none.Languages) > 1 {
			none.Reason = "GraphLume has no compiler indexer for them, so their edges are graded high at most"
		}
		out = append(out, none)
	}
	for _, il := range sortedLanguages(missing) {
		out = append(out, *missing[il])
	}
	return out
}

func sortedLanguages(m map[Language]*Unread) []Language {
	out := make([]Language, 0, len(m))
	for l := range m {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
