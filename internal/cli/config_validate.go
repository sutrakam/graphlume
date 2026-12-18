package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/langdetect"
)

// newConfigValidateCmd checks .graphlume.yml against the config schema and
// reports every unknown key and wrong-typed value with its line.
func newConfigValidateCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "validate",
		Short: "Check .graphlume.yml for unknown keys and wrong types, with line numbers",
		Long: `Checks the project's .graphlume.yml against the schema generated from the
configuration structs (docs/reference/graphlume.schema.json). Every unknown key and
every value of the wrong type is reported with its line, and so is anything the
configuration load refuses (a duplicate key, a value out of range, an unknown
choice), since every other command refuses it too. Nothing is indexed and no
value is used; a repository with no .graphlume.yml is valid.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := filepath.Join(g.Config().RepoRoot, config.RepoConfigName)
			src, found, err := config.ReadRepoConfig(path)
			out := cmd.OutOrStdout()
			if err == nil && !found {
				if g.JSON {
					return emitJSON(out, map[string]any{"file": config.RepoConfigName, "valid": true, "issues": []config.ConfigIssue{}})
				}
				fmt.Fprintf(out, "No %s: nothing to validate.\n", config.RepoConfigName)
				return nil
			}
			if err != nil {
				return err
			}
			issues, err := config.ValidateRepoConfig(src)
			if err != nil {
				return fmt.Errorf("%s is not valid YAML: %w", config.RepoConfigName, err)
			}
			// The schema knows keys and types, not ranges, enums or duplicate
			// keys. The load that ran before this command checks those, and a
			// configuration it refuses is one every other command refuses, so
			// it is a problem here too, however clean the schema check is.
			if g.configErr != nil {
				issues = append(issues, config.ConfigIssue{Message: g.configErr.Error()})
			} else if err := langdetect.CheckLanguages(g.Config().Languages); err != nil {
				issues = append(issues, config.ConfigIssue{Key: "languages", Message: err.Error()})
			}
			if g.JSON {
				if issues == nil {
					issues = []config.ConfigIssue{}
				}
				if err := emitJSON(out, map[string]any{"file": config.RepoConfigName, "valid": len(issues) == 0, "issues": issues}); err != nil {
					return err
				}
			} else if len(issues) == 0 {
				fmt.Fprintf(out, "%s is valid.\n", config.RepoConfigName)
			} else {
				for _, i := range issues {
					if i.Line == 0 {
						fmt.Fprintf(out, "%s: %s\n", config.RepoConfigName, i.Message)
						continue
					}
					fmt.Fprintf(out, "%s:%d: %s\n", config.RepoConfigName, i.Line, i.Message)
				}
			}
			if len(issues) > 0 {
				return fmt.Errorf("%s has %d problem(s)", config.RepoConfigName, len(issues))
			}
			return nil
		},
	}
}

// tagConfigSchema puts the yaml-language-server schema comment at the top of
// an existing .graphlume.yml so editors validate and complete it. A project
// with no such file gets none (init does not create one), and a file that
// already names a schema is left alone. Only an explicit init tags the file:
// the init that index runs to create a missing index must not edit a file the
// repository tracks (it dirtied the tree it had just indexed). A file without
// the owner's write bit is left as it is, the file keeps its mode, and a UTF-8
// byte order mark stays first, ahead of the comment.
func tagConfigSchema(root string) error {
	path := filepath.Join(root, config.RepoConfigName)
	b, found, err := config.ReadRepoConfig(path)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if strings.Contains(string(b), "yaml-language-server:") {
		return nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0o200 == 0 {
		return nil
	}
	const bom = "\xef\xbb\xbf"
	body := strings.TrimPrefix(string(b), bom)
	lead := string(b[:len(b)-len(body)])
	return writeFileAtomicMode(path, []byte(lead+config.SchemaComment+"\n"+body), fi.Mode().Perm())
}
