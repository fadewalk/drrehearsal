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

	"github.com/fadewalk/drrehearsal/internal/engine"
	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/render"
	"github.com/fadewalk/drrehearsal/internal/report"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/store"
	"github.com/fadewalk/drrehearsal/internal/text"
)

// Version is injected at build time via -ldflags.
var Version = "dev"

type globalOptions struct {
	dbPath      string
	evidenceDir string
	yes         bool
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

	root.PersistentFlags().StringVar(&g.dbPath, "db", defaultDB(), "run index database")
	root.PersistentFlags().StringVar(&g.evidenceDir, "evidence-dir", defaultEvidenceDir(), "evidence output directory")
	root.PersistentFlags().BoolVarP(&g.yes, "yes", "y", false, "auto-approve every gate (non-interactive)")

	root.AddCommand(
		newValidateCmd(),
		newPlanCmd(),
		newRunCmd(&g),
		newListCmd(&g),
		newReportCmd(&g),
		newVerifyCmd(&g),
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

func openStore(path string) (*store.Store, error) {
	return store.Open(path)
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

func newPlanCmd() *cobra.Command {
	var format string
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
policy check can fail a build before anything is executed.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := spec.Load(args[0])
			if err != nil {
				return err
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
	return cmd
}

func newRunCmd(g *globalOptions) *cobra.Command {
	var dryRun bool
	var maxParallel int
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

			st, err := openStore(g.dbPath)
			if err != nil {
				return err
			}
			defer st.Close()

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ctx = executor.WithAutoApprove(ctx, g.yes)

			e := engine.New(engine.Options{
				Store:        st,
				EvidenceRoot: g.evidenceDir,
				Out:          os.Stdout,
				DryRun:       dryRun,
				AutoApprove:  g.yes,
				MaxParallel:  maxParallel,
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
	return cmd
}

func newListCmd(g *globalOptions) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List recent runs",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore(g.dbPath)
			if err != nil {
				return err
			}
			defer st.Close()

			runs, err := st.ListRuns(limit)
			if err != nil {
				return err
			}
			if len(runs) == 0 {
				fmt.Println("no runs yet")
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
		htmlOut string
		list    bool
	)
	cmd := &cobra.Command{
		Use:   "report [run-id]",
		Short: "Render a run as text or a self-contained HTML file",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if list {
				return fmt.Errorf("--list is not implemented; use `drdrrehearsal list`")
			}
			if len(args) == 0 {
				return errors.New("run id is required (see `drdrrehearsal list`)")
			}
			st, err := openStore(g.dbPath)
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

			r := reportFromStore(run, steps)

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
	return cmd
}

func newVerifyCmd(g *globalOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "verify <run-id>",
		Short: "Re-hash the evidence chain and detect tampering",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := filepath.Join(g.evidenceDir, args[0])
			if _, err := os.Stat(dir); err != nil {
				return fmt.Errorf("evidence for run %s not found at %s", args[0], dir)
			}
			if err := evidenceVerify(dir); err != nil {
				return err
			}
			fmt.Printf("ok  evidence chain intact  %s\n", dir)
			return nil
		},
	}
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
