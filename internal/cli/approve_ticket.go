package cli

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/approval"
	"github.com/fadewalk/drrehearsal/internal/engine"
	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

// newApprovalCmd groups the out-of-band approval flow: one person requests,
// another person signs elsewhere, the run verifies before it starts.
func newApprovalCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approve",
		Short: "Collect out-of-band signatures for approval gates",
		Long: `Collect signatures for approval gates away from the run machine.

The v0.4 gate asked for two names at the terminal. Whoever runs the drill can
type both, so that is one person and two keystrokes. A ticket moves the
signature to the approver's own machine:

  drrehearsal approve request drill.yaml --step switch --by 文总
  # send switch.ticket.json to alice
  drrehearsal approve sign switch.ticket.json --key alice.key --name alice --out alice.json
  # the change board registers alice's fingerprint in approvers.txt
  drrehearsal run drill.yaml --approval alice.json --approval bob.json --trust approvers.txt

The ticket binds the step to the exact SHA-256 of the drill file. The run
refuses a signature whose key is not on the trust list, so separation of duty
is a key fact, not a typed name.`,
	}
	cmd.AddCommand(newApprovalRequestCmd(), newApprovalSignCmd(), newApprovalVerifyCmd())
	return cmd
}

func newApprovalRequestCmd() *cobra.Command {
	var (
		step string
		by   string
		ttl  time.Duration
		out  string
	)
	cmd := &cobra.Command{
		Use:   "request <drill.yaml>",
		Short: "Write a ticket for one approval gate",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := spec.LoadStatic(args[0])
			if err != nil {
				return err
			}
			var target *spec.Step
			for i := range d.Spec.Steps {
				if d.Spec.Steps[i].ID == step {
					target = &d.Spec.Steps[i]
					break
				}
			}
			if target == nil {
				return fmt.Errorf("step %q not found; steps are: %s", step, stepIDs(d.Spec.Steps))
			}
			if !target.Approval {
				return fmt.Errorf("step %q is not an approval gate; set approval: true", step)
			}
			if target.Risk == spec.RiskLow {
				return fmt.Errorf("step %q is low risk, and the engine does not gate low-risk steps; raise risk or remove the approval flag", step)
			}
			if by == "" {
				by = operatorName()
			}
			if out == "" {
				out = step + ".ticket.json"
			}
			tk, err := approval.NewTicket(args[0], d.Metadata.Name, target.ID, target.Name, by, ttl, time.Now())
			if err != nil {
				return err
			}
			if err := approval.WriteFile(out, tk); err != nil {
				return err
			}
			required := target.RequiredApprovals
			if required < 1 {
				required = 1
			}
			fmt.Printf("ticket     %s\n", out)
			fmt.Printf("drill      %s  sha256 %s…\n", d.Metadata.Name, tk.SpecDigest[:12])
			fmt.Printf("step       %s (%s)\n", target.ID, target.Name)
			fmt.Printf("expires    %s\n", tk.ExpiresAt.Local().Format(time.RFC3339))
			fmt.Printf("signatures %d distinct approvers:\n", required)
			fmt.Printf("  drrehearsal approve sign %s --key <approver.key> --name <approver> --out <approver>.json\n", out)
			return nil
		},
	}
	cmd.Flags().StringVar(&step, "step", "", "step id to approve (required)")
	cmd.Flags().StringVar(&by, "by", "", "who is requesting the approval (default: current user)")
	cmd.Flags().DurationVar(&ttl, "ttl", 24*time.Hour, "how long the ticket stays valid")
	cmd.Flags().StringVar(&out, "out", "", "ticket file (default <step>.ticket.json)")
	_ = cmd.MarkFlagRequired("step")
	return cmd
}

func newApprovalSignCmd() *cobra.Command {
	var (
		key  string
		name string
		out  string
	)
	cmd := &cobra.Command{
		Use:   "sign <ticket.json>",
		Short: "Sign someone else's ticket with your key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tk, err := approval.ReadTicket(args[0])
			if err != nil {
				return err
			}
			if key == "" {
				key = defaultKeyPath()
			}
			raw, err := os.ReadFile(key)
			if err != nil {
				return fmt.Errorf("private key %s: %w (create one with `drrehearsal keygen`)", key, err)
			}
			priv, err := signature.LoadPrivate(raw)
			if err != nil {
				return err
			}
			if name == "" {
				name = operatorName()
			}
			if !tk.ExpiresAt.IsZero() && !time.Now().Before(tk.ExpiresAt) {
				return fmt.Errorf("ticket expired at %s; ask the requester for a fresh one", tk.ExpiresAt.Local().Format(time.RFC3339))
			}
			signed, err := approval.Sign(tk, name, priv, time.Now())
			if err != nil {
				return err
			}
			if out == "" {
				out = tk.Step + "." + fileName(name) + ".approval.json"
			}
			if err := approval.WriteFile(out, signed); err != nil {
				return err
			}
			pub, ok := priv.Public().(ed25519.PublicKey)
			if !ok {
				return fmt.Errorf("private key has no ed25519 public half")
			}
			fp := signature.Fingerprint(pub)
			fmt.Printf("signed     %s\n", out)
			fmt.Printf("approver   %s  key %s\n", name, fp)
			fmt.Printf("ticket     step %s, drill sha256 %s…\n", tk.Step, tk.SpecDigest[:12])
			fmt.Printf("send       %s back to the requester\n", out)
			fmt.Printf("register   %s %s in the trust list the run will use\n", name, fp)
			return nil
		},
	}
	cmd.Flags().StringVar(&key, "key", "", "private key (default ~/.drrehearsal/drrehearsal.key)")
	cmd.Flags().StringVar(&name, "name", "", "your name as it appears in the trust list")
	cmd.Flags().StringVar(&out, "out", "", "approval file (default <step>.<name>.approval.json)")
	return cmd
}

func newApprovalVerifyCmd() *cobra.Command {
	var (
		drill     string
		trustPath string
	)
	cmd := &cobra.Command{
		Use:   "verify <approval.json>...",
		Short: "Check approvals against a drill file and a trust list",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if trustPath == "" {
				return fmt.Errorf("--trust approvers.txt is required: a signature alone does not say who signed")
			}
			tr, err := approval.LoadTrust(trustPath)
			if err != nil {
				return err
			}
			digest, err := approval.Digest(drill)
			if err != nil {
				return err
			}
			set, err := approval.LoadSet(args, digest, tr, time.Now())
			if err != nil {
				return err
			}
			d, err := spec.LoadStatic(drill)
			if err != nil {
				return err
			}
			gates := 0
			for _, s := range d.Spec.Steps {
				if !s.Approval || s.Risk == spec.RiskLow {
					continue
				}
				gates++
				required := s.RequiredApprovals
				if required < 1 {
					required = 1
				}
				have := set.Count(s.ID)
				if have < required {
					return fmt.Errorf("step %q needs %d approvals, %d supplied", s.ID, required, have)
				}
				fmt.Printf("ok  %-16s %d/%d  %s\n", s.ID, have, required, strings.Join(set.Names(s.ID), ", "))
			}
			fmt.Printf("%d signed approvals cover %d gates, drill sha256 %s…\n", len(args), gates, digest[:12])
			return nil
		},
	}
	cmd.Flags().StringVar(&drill, "drill", "", "drill file the tickets must match (required)")
	cmd.Flags().StringVar(&trustPath, "trust", "", "trust list of name + fingerprint (required)")
	_ = cmd.MarkFlagRequired("drill")
	return cmd
}

// requireApprovalCoverage refuses a run before anything is touched when a gate
// does not have all the signatures it asks for. Checking lazily would mean
// discovering a missing second signature after the first switch already ran.
func requireApprovalCoverage(d *spec.Drill, set *approval.Set) error {
	var missing []string
	for _, s := range d.Spec.Steps {
		if !s.Approval || s.Risk == spec.RiskLow {
			continue
		}
		required := s.RequiredApprovals
		if required < 1 {
			required = 1
		}
		if have := set.Count(s.ID); have < required {
			missing = append(missing, fmt.Sprintf("%s needs %d, has %d", s.ID, required, have))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("signed approvals do not cover this drill: %s", strings.Join(missing, "; "))
	}
	return nil
}

// ticketApprover feeds pre-verified signatures to the engine in order.
func ticketApprover(set *approval.Set) engine.Approver {
	return func(s spec.Step, index, total int) (engine.Approval, bool, error) {
		a, ok := set.Take(s.ID)
		if !ok {
			return engine.Approval{}, false, fmt.Errorf(
				"step %q needs %d signed approvals, %d supplied; see `drrehearsal approve request`",
				s.ID, total, set.Count(s.ID))
		}
		return engine.Approval{
			By:          a.Approver,
			At:          a.ApprovedAt,
			Fingerprint: a.Fingerprint,
			Via:         "ticket",
		}, true, nil
	}
}

func stepIDs(steps []spec.Step) string {
	ids := make([]string, len(steps))
	for i, s := range steps {
		ids[i] = s.ID
	}
	return strings.Join(ids, ", ")
}

// fileName keeps a human name usable as a file name without mangling it: path
// separators become dashes, spaces become dashes, everything else stays.
func fileName(name string) string {
	r := strings.NewReplacer("/", "-", "\\", "-", " ", "-")
	out := strings.TrimSpace(r.Replace(name))
	if out == "" {
		return "approver"
	}
	return out
}
