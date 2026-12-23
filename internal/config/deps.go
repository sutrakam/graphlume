package config

import "fmt"

// DefaultDepsMaxMB is deps.max_mb when no config sets it: the size, in MiB,
// that .graphlume/deps.db's dependency signatures may reach before the least
// recently used packages are evicted.
const DefaultDepsMaxMB = 50

// DepsUserConfig is the user config's deps: block.
//
//	deps:
//	  max_mb: 50
type DepsUserConfig struct {
	MaxMB int `yaml:"max_mb,omitempty"`
}

// DepsRepoConfig is .graphlume.yml's deps: block. It is untrusted, so its
// cap can only lower the one the user config (or the default) set.
type DepsRepoConfig struct {
	// MaxMB is a pointer so that an explicit 0 is told apart from an
	// omitted key, and refused out loud.
	MaxMB *int `yaml:"max_mb"`
}

// DepsMaxBytes is deps.max_mb in bytes.
func (c Config) DepsMaxBytes() int64 {
	return int64(c.DepsMaxMB) << 20
}

// applyRepoDeps lets a repository tighten the deps cap. A larger value, or
// one that is not a cap at all, is ignored with a warning: failing the
// config on it would let a cloned repository break every command.
func applyRepoDeps(cfg *Config, rc DepsRepoConfig) {
	if rc.MaxMB == nil {
		return
	}
	if v := *rc.MaxMB; v > 0 && v <= cfg.DepsMaxMB {
		cfg.DepsMaxMB = v
	} else {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf(
			"%s sets deps.max_mb: %d, which is ignored: a repository can only lower the cap (%d MiB)",
			RepoConfigName, *rc.MaxMB, cfg.DepsMaxMB))
	}
}
