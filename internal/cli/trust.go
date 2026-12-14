package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/signature"
)

// defaultKeyPath keeps the key out of the repository and out of the workspace:
// one key per machine, in the same directory as the index.
func defaultKeyPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "drrehearsal.key"
	}
	return filepath.Join(home, ".drrehearsal", "drrehearsal.key")
}

func newKeygenCmd() *cobra.Command {
	var (
		out   string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "keygen",
		Short: "Create an Ed25519 key pair for signing evidence",
		Long: `Create a key pair used by "drrehearsal sign".

The private key is written with mode 0600 and never leaves the machine. The
public key is what auditors need: it is short, printable, and can be compared
over a phone call using the fingerprint printed here.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			privPEM, pubPEM, err := signature.Generate()
			if err != nil {
				return err
			}
			if !force {
				if _, err := os.Stat(out); err == nil {
					return fmt.Errorf("%s already exists; pass --force to replace it", out)
				}
			}
			if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(out, privPEM, 0o600); err != nil {
				return fmt.Errorf("write private key: %w", err)
			}
			pubPath := out + ".pub"
			if err := os.WriteFile(pubPath, pubPEM, 0o644); err != nil {
				return fmt.Errorf("write public key: %w", err)
			}
			fmt.Printf("private key  %s  (0600)\n", out)
			fmt.Printf("public key   %s\n", pubPath)
			fmt.Printf("fingerprint  %s\n", keyFingerprint(pubPEM))
			return nil
		},
	}
	cmd.Flags().StringVar(&out, "out", defaultKeyPath(), "where to write the private key")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing key")
	return cmd
}

// keyFingerprint prints the same short digest signature.Fingerprint exposes,
// computed from the PEM so the CLI can show it before a key is loaded.
func keyFingerprint(pubPEM []byte) string {
	pub, err := signature.LoadPublic(pubPEM)
	if err != nil {
		return "?"
	}
	return signature.Fingerprint(pub)
}

func newSignCmd(g *globalOptions) *cobra.Command {
	var (
		keyPath string
		signer  string
	)
	cmd := &cobra.Command{
		Use:   "sign <run-id>",
		Short: "Sign a run's evidence chain with an Ed25519 key",
		Long: `Sign the head of a run's evidence chain.

The chain proves nothing was edited. The signature proves the chain is the one
that was produced, including its length: truncating the last records would
otherwise leave a perfectly valid shorter chain.

Writes signature.sig next to the records. "drrehearsal verify --pub" checks it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := filepath.Join(g.evidenceDir, args[0])
			if _, err := os.Stat(dir); err != nil {
				return fmt.Errorf("evidence for run %s not found at %s", args[0], dir)
			}
			raw, err := os.ReadFile(keyPath)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("no key at %s; run \"drrehearsal keygen\" first", keyPath)
				}
				return err
			}
			priv, err := signature.LoadPrivate(raw)
			if err != nil {
				return err
			}
			if signer == "" {
				signer = operatorName()
			}
			f, err := signature.Sign(dir, args[0], signer, priv)
			if err != nil {
				return err
			}
			path, err := signature.Write(dir, f)
			if err != nil {
				return err
			}
			fmt.Printf("signed  %s\n", path)
			fmt.Printf("        %d records, head %s\n", f.Records, shortHash(f.Head))
			fmt.Printf("        by %s at %s\n", f.Signer, f.SignedAt.Format("2006-01-02 15:04:05 MST"))
			return nil
		},
	}
	cmd.Flags().StringVar(&keyPath, "key", defaultKeyPath(), "private key to sign with")
	cmd.Flags().StringVar(&signer, "signer", "", "name recorded in the signature (default: current user)")
	return cmd
}

// operatorName is the attribution used when the user does not give one.
func operatorName() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u
	}
	return "operator"
}

func shortHash(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12] + "…"
}

// verifySignature is called by "verify" after the chain itself checks out.
// It never upgrades "the file is self-consistent" into "the run is authentic":
// only a caller-supplied public key can do that.
func verifySignature(dir string, trustedPath string, out *strings.Builder) error {
	f, err := signature.Read(dir)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(out, "no signature (run \"drrehearsal sign %s\" to add one)\n", filepath.Base(dir))
		return nil
	}
	if err != nil {
		return err
	}

	var trusted []byte
	if trustedPath != "" {
		trusted, err = os.ReadFile(trustedPath)
		if err != nil {
			return fmt.Errorf("read public key: %w", err)
		}
	}

	if trustedPath == "" {
		if _, err := signature.Check(dir, f, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "signature present  %s  %d records  head %s\n", f.Signer, f.Records, shortHash(f.Head))
		fmt.Fprintln(out, "                   self-consistent, not anchored: pass --pub <key.pub> to verify identity")
		return nil
	}

	pub, err := signature.LoadPublic(trusted)
	if err != nil {
		return err
	}
	v, err := signature.Check(dir, f, pub)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "signature verified  %s  %d records  head %s  (%s)\n",
		v.Signer, v.Records, shortHash(v.Head), signature.Fingerprint(pub))
	return nil
}
