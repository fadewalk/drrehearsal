package cli

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

func newBriefCmd() *cobra.Command {
	var window string
	cmd := &cobra.Command{
		Use:   "brief <drill.yaml>",
		Short: "Print a shareable announcement without the step bodies",
		Long: `Print what an on-call rotation needs before an unannounced drill (L3):
what drill, who owns it, when the window opens, which targets it touches, how
many changes and approvals to expect — without the commands themselves.

Use it to announce the window. Keep the drill file and its evidence away from
participants until the window opens. Brief is structural, so it runs without
credentials even when the drill references ${VAR} secrets.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := spec.LoadStatic(args[0])
			if err != nil {
				return err
			}
			printBrief(os.Stdout, d, window)
			return nil
		},
	}
	cmd.Flags().StringVar(&window, "window", "", "execution window to announce (e.g. \"2026-12-21 02:00-04:00 CST\")")
	return cmd
}

// printBrief deliberately prints counts and scopes, never step commands,
// paths, bodies or URLs: an unannounced drill is only useful if the people on
// call cannot read ahead.
func printBrief(out *os.File, d *spec.Drill, window string) {
	title := d.Metadata.Name
	if d.Metadata.Title != "" {
		title = fmt.Sprintf("%s — %s", d.Metadata.Name, d.Metadata.Title)
	}
	fmt.Fprintf(out, "drill     %s\n", title)
	fmt.Fprintf(out, "owner     %s\n", dashIfEmpty(d.Metadata.Owner))
	if d.Metadata.DrillLevel != "" {
		fmt.Fprintf(out, "level     %s (%s)\n", d.Metadata.DrillLevel, spec.LevelName(d.Metadata.DrillLevel))
	} else {
		fmt.Fprintf(out, "level     -\n")
	}
	if window == "" {
		fmt.Fprintf(out, "window    (not set; pass --window)\n")
	} else {
		fmt.Fprintf(out, "window    %s\n", window)
	}
	if rto := d.Spec.Objectives.RTO.Std(); rto > 0 {
		fmt.Fprintf(out, "objective RTO %s\n", rto)
	}

	names := make([]string, 0, len(d.Spec.Targets))
	for name := range d.Spec.Targets {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s (%s)", name, d.Spec.Targets[name].Executor))
	}
	fmt.Fprintf(out, "targets   %d: %s\n", len(names), strings.Join(parts, ", "))

	var switches, verifies, approvals, approvalCount int
	for _, s := range d.Spec.Steps {
		switch s.Phase {
		case spec.PhaseSwitch:
			switches++
		case spec.PhaseVerify:
			verifies++
		}
		if s.Approval {
			approvals++
			approvalCount += max(1, s.RequiredApprovals)
		}
	}
	fmt.Fprintf(out, "scope     %d preflight · %d steps (%d switch, %d verify) · %d guards\n",
		len(d.Spec.Preflight), len(d.Spec.Steps), switches, verifies, len(d.Spec.Guards))
	if approvals > 0 {
		fmt.Fprintf(out, "approvals %d %s need sign-off (%d %s)\n",
			approvals, plural(approvals, "step", "steps"), approvalCount, plural(approvalCount, "person", "people"))
	} else {
		fmt.Fprintf(out, "approvals none\n")
	}
	if list := d.Metadata.Assumptions; len(list) > 0 {
		fmt.Fprintf(out, "assumes   %s\n", strings.Join(list, "; "))
	}
	fmt.Fprintf(out, "\nstep commands are withheld: share this notice before the window, not the drill file.\n")
}
