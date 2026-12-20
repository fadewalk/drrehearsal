package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/policy"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/text"
)

func newPolicyCmd(g *globalOptions) *cobra.Command {
	var policyPath, format string
	cmd := &cobra.Command{
		Use:   "policy <drill.yaml>",
		Short: "Fail a pipeline when a drill's recent evidence does not meet a policy",
		Long: `Grade a drill's recent runs against a policy and exit non-zero on a violation.

A drill proves one rehearsal happened. A policy says how much evidence a gate
needs before it trusts the system: a passing run inside a window, the latest
run clean, RTO inside the objective, a verify step present, signed evidence,
guards in place.

Without --policy the built-in default applies: a passing run in the last 30
days, the latest run passing, RTO within the drill objective, and at least one
passing verify step. Run it in CI before a deploy:

  drrehearsal policy drills/site-switch.yaml --policy drills/production.yaml`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := spec.Load(args[0])
			if err != nil {
				return err
			}
			p := policy.Default()
			if policyPath != "" {
				p, err = policy.Load(policyPath)
				if err != nil {
					return err
				}
			}
			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			res, err := policy.Evaluate(st, d, p, time.Now())
			if err != nil {
				return err
			}
			switch format {
			case "json":
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				if err := enc.Encode(res); err != nil {
					return err
				}
			case "text", "":
				printPolicy(os.Stdout, res, d)
			default:
				return fmt.Errorf("unknown format %q: use text or json", format)
			}
			if !res.OK() {
				var rules []string
				for _, f := range res.Failed() {
					rules = append(rules, f.Rule)
				}
				return fmt.Errorf("policy %s failed for drill %s: %s", res.Policy, res.Drill, strings.Join(rules, ", "))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&policyPath, "policy", "", "policy YAML file (default: built-in 30d gate)")
	cmd.Flags().StringVar(&format, "format", "text", "output format: text or json")
	return cmd
}

func printPolicy(out *os.File, res policy.Result, d *spec.Drill) {
	title := res.Drill
	if d.Metadata.Title != "" {
		title = fmt.Sprintf("%s (%s)", res.Drill, d.Metadata.Title)
	}
	fmt.Fprintf(out, "policy    %s\n", res.Policy)
	fmt.Fprintf(out, "drill     %s\n", title)
	fmt.Fprintf(out, "window    %s since %s  (%d %s, %d passed)\n\n",
		res.Window, res.Since.Format("2006-01-02 15:04"),
		res.RunsInWindow, plural(res.RunsInWindow, "run", "runs"), res.PassedInWindow)
	for _, f := range res.Findings {
		mark := "ok  "
		if !f.OK {
			mark = "FAIL"
		}
		fmt.Fprintf(out, "  %s  %s %s\n", mark, text.Pad(f.Rule, 18), f.Detail)
	}
	fmt.Fprintln(out)
	if res.OK() {
		fmt.Fprintf(out, "policy %s: PASS (%d %s)\n", res.Policy, len(res.Findings), plural(len(res.Findings), "rule", "rules"))
	} else {
		fmt.Fprintf(out, "policy %s: FAIL (%d of %d rules failed)\n", res.Policy, len(res.Failed()), len(res.Findings))
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
