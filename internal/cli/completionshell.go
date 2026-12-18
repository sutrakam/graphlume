package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// rejectUnknownCompletionShell adds cobra's completion command now, rather
// than when the command line is run, and gives it a run function: cobra's own
// is not runnable, so `completion bogus` printed the help and exited 0.
//
// Cobra's shell subcommands keep the writer the root had when the command
// was added, which here is before the caller sets one, so each is pointed
// at its own command's writer. The scripts are still cobra's.
func rejectUnknownCompletionShell(root *cobra.Command) {
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		if c.Name() != "completion" {
			continue
		}
		// A completion script is a shell program: there is no JSON form.
		c.Annotations = map[string]string{textOnlyOutput: "true"}
		c.Args = cobra.ArbitraryArgs
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return fmt.Errorf("%w: unknown shell %q: want bash, zsh, fish or powershell, as in: graphlume completion zsh",
				errInvalidArgument, args[0])
		}
		for _, sh := range c.Commands() {
			gen := completionScript(sh.Name())
			if gen == nil {
				continue
			}
			if sh.Annotations == nil {
				sh.Annotations = map[string]string{}
			}
			sh.Annotations[textOnlyOutput] = "true"
			sh.RunE = func(cmd *cobra.Command, _ []string) error {
				noDesc, _ := cmd.Flags().GetBool("no-descriptions")
				return gen(cmd, !noDesc)
			}
		}
	}
}

// completionScript is cobra's script generator for one shell.
func completionScript(shell string) func(cmd *cobra.Command, desc bool) error {
	switch shell {
	case "bash":
		return func(cmd *cobra.Command, desc bool) error {
			return cmd.Root().GenBashCompletionV2(cmd.OutOrStdout(), desc)
		}
	case "zsh":
		return func(cmd *cobra.Command, desc bool) error {
			if !desc {
				return cmd.Root().GenZshCompletionNoDesc(cmd.OutOrStdout())
			}
			return cmd.Root().GenZshCompletion(cmd.OutOrStdout())
		}
	case "fish":
		return func(cmd *cobra.Command, desc bool) error {
			return cmd.Root().GenFishCompletion(cmd.OutOrStdout(), desc)
		}
	case "powershell":
		return func(cmd *cobra.Command, desc bool) error {
			if !desc {
				return cmd.Root().GenPowerShellCompletion(cmd.OutOrStdout())
			}
			return cmd.Root().GenPowerShellCompletionWithDesc(cmd.OutOrStdout())
		}
	}
	return nil
}
