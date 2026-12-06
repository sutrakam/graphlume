package cli

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	policycheck "github.com/satyendrakumarsingh/graphlume/internal/policy/check"
)

// The estate the MCP server's estate tool reads, and where it may come from.
//
// An estate file names other repositories' indexes, and the tool opens every
// one of them, so who may name the file matters. Three sources, in order:
//
//   - serve --estate FILE: the operator's own flag.
//   - estate: in user config: written by the machine's owner, so trusted to
//     name a file anywhere.
//   - estate: in the repository's .graphlume.yml: repository content, so held
//     to the rule policy.contracts.estate is held to. config.Validate refuses
//     an absolute path or one that climbs out lexically; here the path is
//     resolved through symlinks and refused if it lands outside the root.
//     The members it lists are repository content too, so their indexes are
//     held to the same rule (loadRepoEstateMembers).
//
// A trusted source wins, so a repository cannot replace the estate its user
// chose.

// estateRepoKey names the .graphlume.yml key in messages.
const estateRepoKey = "estate"

// resolveServeEstate returns the estate file the server should read, or ""
// when none is configured.
func resolveServeEstate(cfg config.Config, flagPath string) (string, error) {
	switch {
	case flagPath != "":
		abs, err := filepath.Abs(flagPath)
		if err != nil {
			return "", fmt.Errorf("--estate %q: %w", flagPath, err)
		}
		return abs, nil
	case cfg.Estate != "":
		return cfg.Estate, nil
	case cfg.RepoEstate != "":
		real, err := policycheck.ResolveEstateKey(cfg.RepoRoot, cfg.RepoEstate, estateRepoKey)
		if err != nil {
			return "", fmt.Errorf("%s in %s: %w", estateRepoKey, config.RepoConfigName, err)
		}
		return real, nil
	}
	return "", nil
}

// openServeEstate builds the estate service from the configured estate file,
// or returns nil when none is configured. Members are opened lazily, read-only,
// through the pool and memberStoreOpener, so a member that cannot be opened is
// reported by the tool and does not stop the server.
func openServeEstate(cfg config.Config, flagPath string) (*multirepo.EstateService, error) {
	path, err := resolveServeEstate(cfg, flagPath)
	if err != nil || path == "" {
		return nil, err
	}
	var members []multirepo.EstateMember
	if flagPath == "" && cfg.Estate == "" {
		// resolveServeEstate fell through to .graphlume.yml.
		members, err = loadRepoEstateMembers(cfg, path, estateRepoKey)
	} else {
		members, err = loadTrustedEstateMembers(path)
	}
	if err != nil {
		return nil, err
	}
	return multirepo.NewEstateService(members, memberStoreOpener, Version), nil
}

// loadTrustedEstateMembers reads an estate file the user named themselves
// (--estate, estate: in user config): members may be anywhere.
func loadTrustedEstateMembers(path string) ([]multirepo.EstateMember, error) {
	declared, err := multirepo.LoadEstate(path)
	if err != nil {
		return nil, err
	}
	return normalizeMembers(declared)
}

// loadRepoEstateMembers reads the members of an estate file that the
// repository's configuration named under key (estate:, or
// policy.contracts.estate), path being that file already resolved inside the
// repository.
//
// The members are repository content too, so each index must be inside the
// repository, symlinks resolved, both as written and once a member directory
// has become its .graphlume/index.db: a cloned repository must not be able to
// read out another repository's index on this machine. The opt-in is the one
// the user already has for a trusted estate: when estate: in user config names
// this same file, the members are read wherever they are.
func loadRepoEstateMembers(cfg config.Config, path, key string) ([]multirepo.EstateMember, error) {
	if userNamesEstate(cfg, path) {
		return loadTrustedEstateMembers(path)
	}
	declared, err := multirepo.LoadRepoEstate(path, cfg.RepoRoot)
	if err != nil {
		return nil, repoEstateHint(err, path, key)
	}
	members, err := normalizeMembers(declared)
	if err != nil {
		return nil, err
	}
	if err := multirepo.CheckMembersInside(path, cfg.RepoRoot, members); err != nil {
		return nil, repoEstateHint(err, path, key)
	}
	return members, nil
}

// userNamesEstate reports whether estate: in user config is the file at path.
func userNamesEstate(cfg config.Config, path string) bool {
	if cfg.Estate == "" {
		return false
	}
	user, err := filepath.EvalSymlinks(cfg.Estate)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && user == real
}

// repoEstateHint adds the way out to a member refused as outside the
// repository: the user naming the estate themselves.
func repoEstateHint(err error, path, key string) error {
	var out *multirepo.MemberOutsideRepoError
	if !errors.As(err, &out) {
		return err
	}
	where := "your user config"
	if p, perr := config.UserConfigPath(); perr == nil {
		where = "your user config (" + p + ")"
	}
	fix := fmt.Sprintf("if you trust this estate, name it yourself: estate: %s in %s", path, where)
	if key == estateRepoKey {
		fix += fmt.Sprintf(", or graphlume serve --estate %s", path)
	}
	return fmt.Errorf("%s in %s: %w\n  %s", key, config.RepoConfigName, err, fix)
}
