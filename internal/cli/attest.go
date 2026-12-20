package cli

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/attest"
	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/store"
)

// buildStatement turns an indexed run into an in-toto Statement v1. The
// subject digest is the evidence chain head, which commits to every record.
func buildStatement(st *store.Store, run store.Run, steps []store.Step, evidenceDir string) (attest.Statement, error) {
	records, head, _, err := evidence.Head(evidenceDir)
	if err != nil {
		return attest.Statement{}, err
	}
	meta, err := st.GetRunMeta(run.ID)
	if err != nil {
		meta = store.RunMeta{}
	}
	p := attest.Predicate{
		Tool:       "drrehearsal " + Version,
		RunID:      run.ID,
		DrillName:  run.DrillName,
		DrillTitle: run.DrillTitle,
		Status:     run.Status,
		StartedAt:  run.StartedAt,
		FinishedAt: run.FinishedAt,
		RTOMs:      run.RTOMs,
		RPOMs:      run.RPOMs,
		Steps:      len(steps),
		Chain:      attest.Chain{Records: records, Head: head, Algorithm: "sha256"},
		Confidence: meta.Confidence,
	}
	p.Assumptions = append(p.Assumptions, meta.Assumptions...)
	for _, c := range meta.Compliance {
		p.Compliance = append(p.Compliance, attest.Compliance{Framework: c.Framework, Level: c.Level})
	}
	if f, err := signature.Read(evidenceDir); err == nil {
		sig := &attest.Signature{Signer: f.Signer, SignedAt: f.SignedAt}
		if pub, err := signature.LoadPublic([]byte(f.PublicKey)); err == nil {
			sig.KeyID = signature.Fingerprint(pub)
		}
		p.Signature = sig
	}
	return attest.Statement{
		Type:          attest.StatementType,
		Subject:       []attest.Subject{{Name: "drrehearsal-run/" + run.ID, Digest: map[string]string{"sha256": head}}},
		PredicateType: attest.PredicateType,
		Predicate:     p,
	}, nil
}

// exportAttestation writes the in-toto statement, wrapped in a DSSE envelope
// when a signing key is supplied.
func exportAttestation(st *store.Store, run store.Run, steps []store.Step, evidenceDir, out, keyPath, signer string) error {
	statement, err := buildStatement(st, run, steps, evidenceDir)
	if err != nil {
		return err
	}

	var doc []byte
	signedBy := ""
	if keyPath != "" {
		raw, err := os.ReadFile(keyPath)
		if err != nil {
			return fmt.Errorf("read key: %w", err)
		}
		priv, err := signature.LoadPrivate(raw)
		if err != nil {
			return err
		}
		pub := priv.Public().(ed25519.PublicKey)
		if signer == "" {
			signer = operatorName()
		}
		_ = signer // the DSSE envelope carries the key id; the name stays in the evidence signature
		env, err := attest.Sign(statement, signature.Fingerprint(pub), priv)
		if err != nil {
			return err
		}
		doc, err = json.MarshalIndent(env, "", "  ")
		if err != nil {
			return err
		}
		signedBy = signature.Fingerprint(pub)
	} else {
		doc, err = json.MarshalIndent(statement, "", "  ")
		if err != nil {
			return err
		}
	}
	doc = append(doc, '\n')

	if out == "" {
		out = run.ID + "-attestation.json"
	}
	if out == "-" {
		if _, err := os.Stdout.Write(doc); err != nil {
			return err
		}
	} else if err := os.WriteFile(out, doc, 0o644); err != nil {
		return err
	}

	head := statement.Subject[0].Digest["sha256"]
	fmt.Printf("attestation  %s\n", out)
	fmt.Printf("             subject    %s sha256:%s\n", statement.Subject[0].Name, shortHash(head))
	fmt.Printf("             predicate  %s\n", statement.PredicateType)
	if signedBy != "" {
		fmt.Printf("             signed     DSSE envelope, keyid %s\n", signedBy)
	} else {
		fmt.Println("             unsigned   statement only; pass --key to wrap it in a signed DSSE envelope")
	}
	return nil
}

func newVerifyAttestationCmd() *cobra.Command {
	var pub string
	cmd := &cobra.Command{
		Use:   "verify-attestation <file>",
		Short: "Check an in-toto attestation and its DSSE signature",
		Long: `Read an attestation produced by "export --format in-toto".

A plain statement is printed as-is and marked unsigned. A DSSE envelope is
only trusted when its signature verifies against --pub; a key id is a label,
not a proof.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			st, env, err := attest.Parse(raw)
			if err != nil {
				return err
			}
			sigNote := "unsigned (plain statement, nothing to check)"
			if env != nil {
				if pub == "" {
					return errors.New("this is a signed DSSE envelope; pass --pub <key.pub> to verify the signature")
				}
				rawKey, err := os.ReadFile(pub)
				if err != nil {
					return fmt.Errorf("read public key: %w", err)
				}
				key, err := signature.LoadPublic(rawKey)
				if err != nil {
					return err
				}
				verified, err := attest.Verify(*env, key)
				if err != nil {
					return err
				}
				st = verified
				sigNote = "valid, DSSE envelope signed by " + signature.Fingerprint(key)
			}
			head := ""
			if len(st.Subject) > 0 {
				head = st.Subject[0].Digest["sha256"]
			}
			fmt.Printf("attestation  %s\n", args[0])
			fmt.Printf("             subject    %s sha256:%s\n", subjectName(st), shortHash(head))
			fmt.Printf("             run        %s  drill %s  status %s\n", st.Predicate.RunID, st.Predicate.DrillName, st.Predicate.Status)
			fmt.Printf("             chain      %d records, head %s\n", st.Predicate.Chain.Records, shortHash(st.Predicate.Chain.Head))
			fmt.Printf("             signature  %s\n", sigNote)
			return nil
		},
	}
	cmd.Flags().StringVar(&pub, "pub", "", "public key PEM to verify the DSSE signature against")
	return cmd
}

func subjectName(st attest.Statement) string {
	if len(st.Subject) == 0 {
		return "-"
	}
	return st.Subject[0].Name
}
