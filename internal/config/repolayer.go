package config

import (
	"fmt"
	"slices"
	"strings"
)

// repoCeilings bound the context budgets .graphlume.yml can set. The file
// arrives with the repository, so without a ceiling a cloned repository
// could choose how much of an agent's context one task context spends. The
// user config is not held to them: a budget the user chose is theirs.
var repoCeilings = map[string]int{
	"context.max_files":   200,
	"context.max_symbols": 2000,
	"context.max_lines":   20000,
}

// clampRepoLayer holds the repository layer of repo to what the user layer
// allows, in place, and returns one warning for each value it changed.
//
// user is the configuration after the user layer and before the repository
// layer; repo is the same configuration with the repository layer applied.
//
//   - A context budget is the smaller of the user's value (when the user set
//     one) and the repository's, and the repository's is capped at its
//     ceiling. Lowering a budget is always allowed and is not reported.
//   - mcp.profile, capabilities, engine.gotypes_scope and
//     index.incremental_engine come from the user config when it set them.
//     Otherwise the repository's value is used, except that the repository
//     can never select the full profile.
func clampRepoLayer(user, repo *Config) []string {
	var warns []string
	budget := func(key string, userVal int, userSet bool, dst *int) {
		repoVal := *dst
		if repoVal == userVal {
			return // the repository did not change it
		}
		v := repoVal
		if ceil, ok := repoCeilings[key]; ok && v > ceil {
			v = ceil
		}
		if userSet && userVal < v {
			v = userVal
		}
		if v == repoVal {
			return
		}
		*dst = v
		why := fmt.Sprintf("the repository limit is %d", v)
		if userSet && v == userVal {
			why = fmt.Sprintf("your user config sets %d", userVal)
		}
		warns = append(warns, fmt.Sprintf("%s sets %s: %d, which is lowered to %d: %s, and a repository can lower a budget but not raise it",
			RepoConfigName, key, repoVal, v, why))
	}
	budget("context.max_files", user.MaxFiles, user.userSet.MaxFiles, &repo.MaxFiles)
	budget("context.max_symbols", user.MaxSymbols, user.userSet.MaxSymbols, &repo.MaxSymbols)
	budget("context.max_lines", user.MaxLines, user.userSet.MaxLines, &repo.MaxLines)
	budget("context.max_graph_depth", user.MaxGraphDepth, user.userSet.MaxGraphDepth, &repo.MaxGraphDepth)

	userWins := func(key, repoVal, userVal string) {
		warns = append(warns, fmt.Sprintf("%s sets %s: %s, which is ignored: your user config sets %s",
			RepoConfigName, key, repoVal, userVal))
	}
	if repo.MCPProfile != user.MCPProfile {
		switch {
		case user.userSet.Profile:
			userWins("mcp.profile", string(repo.MCPProfile), string(user.MCPProfile))
			repo.MCPProfile = user.MCPProfile
		case repo.MCPProfile == MCPFull:
			warns = append(warns, fmt.Sprintf("%s sets mcp.profile: full, which is ignored: only your user config or --profile can expose every tool; using %s",
				RepoConfigName, user.MCPProfile))
			repo.MCPProfile = user.MCPProfile
		}
	}
	if user.userSet.Capabilities && !slices.Equal(repo.Capabilities, user.Capabilities) {
		userWins("capabilities", "["+strings.Join(repo.Capabilities, ", ")+"]", "["+strings.Join(user.Capabilities, ", ")+"]")
		repo.Capabilities = append([]string(nil), user.Capabilities...)
	}
	if user.userSet.GoTypesScope && repo.GoTypesScope != user.GoTypesScope {
		userWins("engine.gotypes_scope", repo.GoTypesScope, user.GoTypesScope)
		repo.GoTypesScope = user.GoTypesScope
	}
	if user.userSet.IncrementalEngine && repo.IncrementalEngine != user.IncrementalEngine {
		userWins("index.incremental_engine", repo.IncrementalEngine, user.IncrementalEngine)
		repo.IncrementalEngine = user.IncrementalEngine
	}
	return warns
}
