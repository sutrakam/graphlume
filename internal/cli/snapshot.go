package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/dx"
	"github.com/spf13/cobra"
)

func newSnapshotCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "snapshot",
		Short: "Manage compressed warm index database snapshots for CI and workstations",
		Long: `Pack and pull compressed warm index snapshots with SHA-256 integrity verification.
Snapshots allow fast CI warming and instant workstation onboarding without full rebuilds.`,
	}

	var outPath string
	packCmd := &cobra.Command{
		Use:   "pack",
		Short: "Compress the current index.db into a warm snapshot artifact",
		RunE: func(cmd *cobra.Command, args []string) error {
			dbPath := filepath.Join(g.cfg.RepoRoot, ".graphlume", "index.db")
			if _, err := os.Stat(dbPath); err != nil {
				return fmt.Errorf("no index found at %s: %w", dbPath, err)
			}
			if outPath == "" {
				outPath = filepath.Join(g.cfg.RepoRoot, ".graphlume", "index.db.gz")
			}
			manifest, err := dx.PackSnapshot(dbPath, outPath, "head", 1)
			if err != nil {
				return fmt.Errorf("pack snapshot: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Snapshot packed: %s\nSHA-256: %s\nBytes: %d\n",
				outPath, manifest.SHA256, manifest.ByteSize)
			return nil
		},
	}
	packCmd.Flags().StringVar(&outPath, "out", "", "Output path for the compressed snapshot (default .graphlume/index.db.gz)")

	var (
		filePath string
		shaVal   string
	)
	pullCmd := &cobra.Command{
		Use:   "pull",
		Short: "Verify and pull a compressed snapshot into the local .graphlume/index.db",
		RunE: func(cmd *cobra.Command, args []string) error {
			if filePath == "" {
				filePath = filepath.Join(g.cfg.RepoRoot, ".graphlume", "index.db.gz")
			}
			targetDB := filepath.Join(g.cfg.RepoRoot, ".graphlume", "index.db")
			if err := dx.PullSnapshot(filePath, targetDB, shaVal); err != nil {
				return fmt.Errorf("pull snapshot: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Snapshot pulled and verified into: %s\n", targetDB)
			return nil
		},
	}
	pullCmd.Flags().StringVar(&filePath, "file", "", "Path to compressed snapshot file")
	pullCmd.Flags().StringVar(&shaVal, "sha", "", "Expected SHA-256 checksum to verify before extraction")

	cmd.AddCommand(packCmd, pullCmd)
	return cmd
}
