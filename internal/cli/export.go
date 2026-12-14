package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/bundle"
	"github.com/fadewalk/drrehearsal/internal/store"
)

func newExportCmd(g *globalOptions) *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "export <run-id>",
		Short: "Package a run as a single auditable zip",
		Long: `Build one file that contains the run's report, every evidence record,
a manifest of SHA-256 digests, and a verify.sh that needs only sh, sha256sum
(or shasum) and openssl.

The bundle is what you attach to a change ticket or hand to an auditor:
nothing is recomputed, every byte is the byte that was written during the run.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			run, err := st.GetRun(args[0])
			if err != nil {
				return storeNotFound(st, args[0], err)
			}
			steps, err := st.GetSteps(args[0])
			if err != nil {
				return err
			}

			dir := filepath.Join(g.evidenceDir, args[0])
			if _, err := os.Stat(dir); err != nil {
				return fmt.Errorf("evidence for run %s not found at %s", args[0], dir)
			}
			if out == "" {
				out = args[0] + "-bundle.zip"
			}

			m, err := bundle.Write(bundle.Options{
				Out:         out,
				Run:         run,
				Steps:       steps,
				EvidenceDir: dir,
				Version:     Version,
			})
			if err != nil {
				return err
			}
			fmt.Printf("bundle   %s\n", out)
			fmt.Printf("         %d records, head %s\n", m.Records, shortHash(m.Head))
			if m.Signature != nil {
				fmt.Printf("         signed by %s\n", m.Signature.Signer)
			} else {
				fmt.Println("         unsigned: the bundle verifies by digest only")
			}
			fmt.Printf("         verify with: sh verify.sh (inside the zip)\n")
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "output zip (default <run-id>-bundle.zip)")
	return cmd
}

// storeNotFound keeps the error readable whether the index is SQLite or
// PostgreSQL: both say "no such run", the CLI says which one it asked.
func storeNotFound(st *store.Store, id string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("run %s not found in %s index: %w", id, st.Backend(), err)
}
