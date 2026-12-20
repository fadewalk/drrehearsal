// Package cli wires the command line surface.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/approval"
	"github.com/fadewalk/drrehearsal/internal/compliance"
	"github.com/fadewalk/drrehearsal/internal/diff"
	"github.com/fadewalk/drrehearsal/internal/engine"
	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/render"
	"github.com/fadewalk/drrehearsal/internal/report"
	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/store"
	"github.com/fadewalk/drrehearsal/internal/text"
)

// Version is injected at build time via -ldflags.
var Version = "dev"

type globalOptions struct {
	dbPath      string
	storeDSN    string
	evidenceDir string
	yes         bool
	approvers   []string
}

// storeTarget is the DSN the commands hand to store.Open: a PostgreSQL URL
// when --store is set, otherwise the local SQLite file.
func (g *globalOptions) storeTarget() string {
	if g.storeDSN != "" {
		return g.storeDSN
	}
	return g.dbPath
}

// Execute runs the CLI and returns a process exit code.
func Execute() int {
	var g globalOptions

	root := &cobra.Command{
		Use:   "drrehearsal",
		Short: "Disaster recovery drills as code, with evidence you can audit",
		Long: `Rehearsal runs disaster recovery drills described in YAML.

It switches, verifies, measures RTO and RPO, and writes a hash-chained
evidence record for every step. Nothing about your environment is assumed:
SSH, HTTP, SQL and shell cover the long tail without a bespoke connector.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       Version,
	}

	root.PersistentFlags().StringVar(&g.dbPath, "db", defaultDB(), "run index database (SQLite file)")
	root.PersistentFlags().StringVar(&g.storeDSN, "store", defaultStore(), "run index DSN; overrides --db (postgres://… for a shared index)")
	root.PersistentFlags().StringVar(&g.evidenceDir, "evidence-dir", defaultEvidenceDir(), "evidence output directory")
	root.PersistentFlags().BoolVarP(&g.yes, "yes", "y", false, "auto-approve every gate (non-interactive)")
	root.PersistentFlags().StringSliceVar(&g.approvers, "approver", nil, "names to offer at approval gates, in order (repeatable, comma-separated)")

	root.AddCommand(
		newValidateCmd(),
		newApprovalCmd(),
		newPlanCmd(&g),
		newRunCmd(&g),
		newListCmd(&g),
		newStatusCmd(&g),
		newBriefCmd(),
		newPolicyCmd(&g),
		newReportCmd(&g),
		newVerifyCmd(&g),
		newDiffCmd(&g),
		newExportCmd(&g),
		newVerifyAttestationCmd(),
		newKeygenCmd(),
		newSignCmd(&g),
		newServeCmd(&g),
		newExecutorCmd(),
		newVersionCmd(),
	)
	root.SetVersionTemplate("drrehearsal {{.Version}}\n")

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func openStore(g *globalOptions) (*store.Store, error) {
	return store.Open(g.storeTarget())
}

func newValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate <drill.yaml>",
		Short: "Check a drill document without running it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Validation is structural: it must work in CI with no credentials.
			d, err := spec.LoadStatic(args[0])
			if err != nil {
				return err
			}
			fmt.Printf("ok  %s  (%d targets, %d preflight, %d steps)\n",
				d.Metadata.Name, len(d.Spec.Targets), len(d.Spec.Preflight), len(d.Spec.Steps))
			return nil
		},
	}
}

func newPlanCmd(g *globalOptions) *cobra.Command {
	var format string
	var live bool
	cmd := &cobra.Command{
		Use:   "plan <drill.yaml>",
		Short: "Show what a run would do, touching nothing",
		Long: `Show what a run would do, touching nothing.

--format mermaid renders the drill as a flowchart: phases as blocks, one node
per step, risk and expectations on the node, failure paths dashed.
--format mermaid-seq renders it as a sequence diagram, which answers the
question a change board asks first: which systems get touched, in what order.

Both are plain text. Paste them into a PR, a wiki page or a change ticket and
GitHub renders them natively, no extra tooling.

--format json emits a stable document for pipelines: phase, target, risk,
approval gates and host key policy, with credentials redacted. It exists so a
policy check can fail a build before anything is executed.

--live runs only the preflight steps. Preflight is read-only by contract, so
this is the drift check: it tells you whether the environment still matches
what the drill assumes without switching anything.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := spec.Load(args[0])
			if err != nil {
				return err
			}

			if live {
				if format != "" && format != "text" {
					return errors.New("--live cannot be combined with --format " + format)
				}
				if len(d.Spec.Preflight) == 0 {
					fmt.Println("no preflight steps in this drill; nothing to check")
					return nil
				}
				fmt.Println("live preflight (read-only): only spec.preflight runs; spec.steps is not executed")
				ctx := executor.WithAutoApprove(context.Background(), g.yes)
				e := engine.New(engine.Options{Out: os.Stdout, AutoApprove: g.yes})
				outs, ok := e.Preflight(ctx, d)
				passed := 0
				for _, o := range outs {
					if o.Status == engine.StatusPassed {
						passed++
					}
				}
				fmt.Printf("\npreflight %d/%d passed\n", passed, len(d.Spec.Preflight))
				if !ok {
					return errors.New("preflight failed: the environment has drifted from what the drill assumes")
				}
				return nil
			}

			switch format {
			case "", "text":
				e := engine.New(engine.Options{Out: os.Stdout, DryRun: true})
				_, err = e.Plan(d)
				return err
			case "mermaid":
				fmt.Print(render.MermaidFlow(d))
				return nil
			case "mermaid-seq":
				fmt.Print(render.MermaidSequence(d))
				return nil
			case "json":
				out, err := render.PlanJSON(d)
				if err != nil {
					return err
				}
				fmt.Print(out)
				return nil
			default:
				return fmt.Errorf("unknown format %q: use text, mermaid, mermaid-seq or json", format)
			}
		},
	}
	cmd.Flags().StringVar(&format, "format", "text", "output format: text, mermaid, mermaid-seq, json")
	cmd.Flags().BoolVar(&live, "live", false, "run only the read-only preflight steps to check for drift")
	return cmd
}

func newRunCmd(g *globalOptions) *cobra.Command {
	var (
		dryRun      bool
		maxParallel int
		approvals   []string
		trustPath   string
		overrides   []string
	)
	cmd := &cobra.Command{
		Use:   "run <drill.yaml>",
		Short: "Execute a drill",
		Long: `Execute a drill end to end.

Preflight steps gate the run: if one fails nothing is touched and no rollback
happens. If a body step fails, completed steps are undone in reverse order and
the run is marked rolled-back. Ctrl-C aborts and triggers the same rollback.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := spec.Load(args[0])
			if err != nil {
				return err
			}

			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			approver := terminalApprover(g.approvers)
			if len(approvals) > 0 {
				if g.yes {
					return errors.New("--yes bypasses gates; it cannot be combined with signed approvals")
				}
				if trustPath == "" {
					return errors.New("--approval needs --trust approvers.txt: a signature alone does not say who signed")
				}
				tr, err := approval.LoadTrust(trustPath)
				if err != nil {
					return err
				}
				digest, err := approval.Digest(args[0])
				if err != nil {
					return err
				}
				set, err := approval.LoadSet(approvals, digest, tr, time.Now())
				if err != nil {
					return err
				}
				if err := requireApprovalCoverage(d, set); err != nil {
					return err
				}
				approver = ticketApprover(set)
				fmt.Printf("approvals  %d signed, drill sha256 %s…\n", len(approvals), digest[:12])
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ctx = executor.WithAutoApprove(ctx, g.yes)

			e := engine.New(engine.Options{
				Store:          st,
				EvidenceRoot:   g.evidenceDir,
				Out:            os.Stdout,
				DryRun:         dryRun,
				AutoApprove:    g.yes,
				MaxParallel:    maxParallel,
				Approve:        approver,
				GuardOverrides: overrides,
			})

			sum, err := e.Run(ctx, d)
			if err != nil {
				return err
			}
			if dryRun {
				return nil
			}

			r := toReport(sum)
			if err := report.WriteText(os.Stdout, r); err != nil {
				return err
			}

			if !sum.Passed() {
				return fmt.Errorf("drill did not meet its objectives")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the plan instead of executing")
	cmd.Flags().IntVar(&maxParallel, "max-parallel", 4, "how many parallel verify steps may run at once")
	cmd.Flags().StringSliceVar(&approvals, "approval", nil, "signed approval file (repeatable); replaces the terminal prompt")
	cmd.Flags().StringVar(&trustPath, "trust", "", "trust list of approver name + key fingerprint (needed with --approval)")
	cmd.Flags().StringSliceVar(&overrides, "override-guard", nil, "guard id that may fail without stopping the drill (repeatable); recorded in evidence")
	return cmd
}

func newListCmd(g *globalOptions) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List recent runs",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			runs, err := st.ListRuns(limit)
			if err != nil {
				return err
			}
			if len(runs) == 0 {
				fmt.Printf("no runs yet  (%s)\n", st.Backend())
				return nil
			}
			fmt.Printf("%s %s %s %s %s\n",
				text.Pad("RUN", 24), text.Pad("DRILL", 26), text.Pad("STATUS", 9),
				text.Pad("RTO", 8), "STARTED")
			for _, r := range runs {
				rto := "-"
				if r.RTOMs > 0 {
					rto = time.Duration(r.RTOMs * int64(time.Millisecond)).String()
				}
				fmt.Printf("%s %s %s %s %s\n",
					text.Pad(r.ID, 24),
					text.Pad(text.Truncate(r.DrillName, 26), 26),
					text.Pad(r.Status, 9),
					text.Pad(rto, 8),
					r.StartedAt.Format("2006-01-02 15:04:05"))
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "number of runs to show")
	return cmd
}

func newReportCmd(g *globalOptions) *cobra.Command {
	var (
		htmlOut   string
		list      bool
		framework string
	)
	cmd := &cobra.Command{
		Use:   "report [run-id]",
		Short: "Render a run as text or a self-contained HTML file",
		Long: `Render a run from the index as text, or as a self-contained HTML file.

--framework dora|fca|nist-csf adds a requirement-by-requirement mapping of
this run onto a resilience framework: what the run evidences, what is only
partial, and what is missing. The mapping is an indicator, not legal advice.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if list {
				return fmt.Errorf("--list is not implemented; use `drrehearsal list`")
			}
			if len(args) == 0 {
				return errors.New("run id is required (see `drrehearsal list`)")
			}
			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			run, err := st.GetRun(args[0])
			if err != nil {
				return fmt.Errorf("run %s: %w", args[0], err)
			}
			steps, err := st.GetSteps(args[0])
			if err != nil {
				return err
			}

			r := reportFromStore(st, run, steps)

			if framework != "" {
				if htmlOut != "" {
					return errors.New("--framework renders text; drop --html")
				}
				profile, ok := compliance.Get(framework)
				if !ok {
					var ids []string
					for _, p := range compliance.Profiles() {
						ids = append(ids, p.ID)
					}
					return fmt.Errorf("unknown framework %q (available: %s)", framework, strings.Join(ids, ", "))
				}
				facts := compliance.Facts{}
				if sig, err := signature.Read(run.EvidenceDir); err == nil {
					facts.SignedBy = sig.Signer
				}
				if retest, ok, err := st.LaterPassedRun(run.DrillName, run.StartedAt); err == nil && ok {
					at := retest.FinishedAt
					if at.IsZero() {
						at = retest.StartedAt
					}
					facts.RetestedAt = &at
					facts.RetestRunID = retest.ID
				}
				return compliance.WriteText(os.Stdout, profile, r, facts)
			}

			if htmlOut != "" {
				f, err := os.Create(htmlOut)
				if err != nil {
					return err
				}
				defer f.Close()
				if err := report.WriteHTML(f, r); err != nil {
					return err
				}
				fmt.Printf("wrote %s\n", htmlOut)
				return nil
			}
			return report.WriteText(os.Stdout, r)
		},
	}
	cmd.Flags().StringVar(&htmlOut, "html", "", "write a self-contained HTML report to this path")
	cmd.Flags().BoolVar(&list, "list", false, "list runs instead")
	cmd.Flags().StringVar(&framework, "framework", "", "map the run onto a framework: dora, fca, nist-csf")
	return cmd
}

func newVerifyCmd(g *globalOptions) *cobra.Command {
	var pub string
	cmd := &cobra.Command{
		Use:   "verify <run-id>",
		Short: "Re-hash the evidence chain and check its signature",
		Long: `Re-hash every record and check the chain.

If the run was signed, the signature is checked as well. Without --pub the
embedded key is used, which proves the file is self-consistent but not who
produced it; pass the public key you trust to make that claim.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := filepath.Join(g.evidenceDir, args[0])
			if _, err := os.Stat(dir); err != nil {
				return fmt.Errorf("evidence for run %s not found at %s", args[0], dir)
			}
			if err := evidenceVerify(dir); err != nil {
				return err
			}
			fmt.Printf("ok  evidence chain intact  %s\n", dir)
			var b strings.Builder
			if err := verifySignature(dir, pub, &b); err != nil {
				return err
			}
			fmt.Print(b.String())
			return nil
		},
	}
	cmd.Flags().StringVar(&pub, "pub", "", "public key to verify the signature against")
	return cmd
}

func newDiffCmd(g *globalOptions) *cobra.Command {
	var (
		format   string
		failOnRg bool
	)
	cmd := &cobra.Command{
		Use:   "diff <run-a> <run-b>",
		Short: "Compare two runs: what got slower, what changed status",
		Long: `Compare two runs of the same drill, step by step.

A drill that passes twice still has a story: which step drifted, which
assertion started flapping, whether the retry budget is being spent. The
command reads the run index, not the evidence directories, so it works
from a laptop against a shared PostgreSQL index.

--fail-on-regression turns the comparison into a gate: exit status 1 when a
step got materially slower, changed status for the worse, or appeared.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			a, err := st.GetRun(args[0])
			if err != nil {
				return fmt.Errorf("run %s: %w", args[0], err)
			}
			b, err := st.GetRun(args[1])
			if err != nil {
				return fmt.Errorf("run %s: %w", args[1], err)
			}
			aSteps, err := st.GetSteps(args[0])
			if err != nil {
				return err
			}
			bSteps, err := st.GetSteps(args[1])
			if err != nil {
				return err
			}

			res := diff.Compare(a, b, aSteps, bSteps)
			switch format {
			case "", "text":
				if err := diff.WriteText(os.Stdout, res); err != nil {
					return err
				}
			case "json":
				if err := diff.WriteJSON(os.Stdout, res); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unknown format %q: use text or json", format)
			}

			if failOnRg && res.Regressions > 0 {
				return fmt.Errorf("%d regressions between %s and %s", res.Regressions, args[0], args[1])
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "text", "output format: text or json")
	cmd.Flags().BoolVar(&failOnRg, "fail-on-regression", false, "exit 1 when a step regresses")
	return cmd
}

func newExecutorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "executors",
		Short: "List available executors",
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, n := range executor.Names() {
				fmt.Println(n)
			}
			return nil
		},
	}
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("drrehearsal %s\n", Version)
		},
	}
}

func defaultDB() string {
	return filepath.Join(homeDir(), ".drrehearsal", "rehearsal.db")
}

func defaultStore() string {
	if dsn := os.Getenv("DRREHEARSAL_STORE"); dsn != "" {
		return dsn
	}
	return ""
}

func defaultEvidenceDir() string {
	return filepath.Join(homeDir(), ".drrehearsal", "evidence")
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

var _ = strings.TrimSpace
