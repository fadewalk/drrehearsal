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
	var out, format, keyPath, signer string
	cmd := &cobra.Command{
		Use:   "export <run-id>",
		Short: "Package a run as an auditable zip or an in-toto attestation",
		Long: `Package one run for someone who was not there.

--format zip (the default) builds one file with the run's report, every
evidence record, a manifest of SHA-256 digests, and a verify.sh that needs
only sh, sha256sum (or shasum) and openssl.

--format in-toto emits an in-toto Statement v1 whose subject is the evidence
chain head and whose predicate is the drill result. With --key the statement
is wrapped in a DSSE envelope signed by that Ed25519 key, so a policy gate
can verify it without trusting this tool.`,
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

			switch format {
			case "in-toto", "intoto":
				return exportAttestation(st, run, steps, dir, out, keyPath, signer)
			case "", "zip":
			default:
				return fmt.Errorf("unknown export format %q (use zip or in-toto)", format)
			}
			if out == "" {
				out = args[0] + "-bundle.zip"
			}

			segs, _ := st.GetSegments(args[0])
			meta, _ := st.GetRunMeta(args[0])

			m, err := bundle.Write(bundle.Options{
				Out:         out,
				Run:         run,
				Steps:       steps,
				Segments:    segs,
				Meta:        meta,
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
	cmd.Flags().StringVar(&out, "out", "", "output file (default <run-id>-bundle.zip, or <run-id>-attestation.json for in-toto; - for stdout)")
	cmd.Flags().StringVar(&format, "format", "zip", "zip | in-toto")
	cmd.Flags().StringVar(&keyPath, "key", "", "signing key for --format in-toto (wraps the statement in a DSSE envelope)")
	cmd.Flags().StringVar(&signer, "signer", "", "signer name (unused in the DSSE envelope; kept for symmetry with sign)")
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
