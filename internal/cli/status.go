package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/text"
)

// statusRow is one line of the drill backlog: what it is, who owns it, when it
// last passed, and whether that is recent enough.
type statusRow struct {
	Drill         string     `json:"drill"`
	Owner         string     `json:"owner,omitempty"`
	File          string     `json:"file"`
	LastPassed    *time.Time `json:"lastPassed,omitempty"`
	LastRunStatus string     `json:"lastRunStatus,omitempty"`
	AgeSeconds    *int64     `json:"ageSeconds,omitempty"`
	MaxAgeSeconds int64      `json:"maxAgeSeconds"`
	State         string     `json:"state"` // fresh | stale | never
}

func newStatusCmd(g *globalOptions) *cobra.Command {
	var maxAgeStr, format string
	var failOnStale bool
	cmd := &cobra.Command{
		Use:   "status <drill.yaml|dir>...",
		Short: "List which drills are overdue for a passing run",
		Long: `Compare each drill's last passing run with a freshness window.

A drill that has never passed, or whose last pass is older than --max-age,
shows up as never/stale. Run it from cron or a weekly workflow with
--fail-on-stale and the backlog cannot quietly grow: a runbook whose last
verified stamp is a year old is a rumour, not a procedure.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			maxAge, err := parseMaxAge(maxAgeStr)
			if err != nil {
				return fmt.Errorf("--max-age: %w", err)
			}
			st, err := openStore(g)
			if err != nil {
				return err
			}
			defer st.Close()

			files, err := expandDrillPaths(args)
			if err != nil {
				return err
			}
			now := time.Now()
			var rows []statusRow
			for _, f := range files {
				d, err := spec.Load(f)
				if err != nil {
					return fmt.Errorf("%s: %w", f, err)
				}
				row := statusRow{
					Drill:         d.Metadata.Name,
					Owner:         d.Metadata.Owner,
					File:          f,
					MaxAgeSeconds: int64(maxAge / time.Second),
					State:         "never",
				}
				if latest, ok, err := st.LatestRun(d.Metadata.Name); err == nil && ok {
					row.LastRunStatus = latest.Status
				}
				if passed, ok, err := st.LatestPassedRun(d.Metadata.Name); err != nil {
					return err
				} else if ok {
					at := passed.FinishedAt
					if at.IsZero() {
						at = passed.StartedAt
					}
					age := int64(now.Sub(at) / time.Second)
					if age < 0 {
						age = 0
					}
					row.LastPassed = &at
					row.AgeSeconds = &age
					row.State = "fresh"
					if now.Sub(at) > maxAge {
						row.State = "stale"
					}
				}
				rows = append(rows, row)
			}

			if format == "json" {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				if err := enc.Encode(rows); err != nil {
					return err
				}
			} else {
				fmt.Fprintf(os.Stdout, "%-24s %-10s %-20s %-8s %s\n",
					"DRILL", "OWNER", "LAST PASSED", "AGE", "STATE")
				for _, r := range rows {
					last, age := "never", "-"
					if r.LastPassed != nil {
						last = r.LastPassed.Format("2006-01-02 15:04")
						age = humanAge(time.Duration(*r.AgeSeconds) * time.Second)
					}
					fmt.Fprintf(os.Stdout, "%-24s %-10s %-20s %-8s %s\n",
						text.Pad(text.Truncate(r.Drill, 24), 24),
						text.Pad(dashIfEmpty(r.Owner), 10),
						text.Pad(last, 20),
						text.Pad(age, 8),
						r.State)
				}
				fresh, stale, never := 0, 0, 0
				for _, r := range rows {
					switch r.State {
					case "fresh":
						fresh++
					case "stale":
						stale++
					default:
						never++
					}
				}
				fmt.Printf("\n%d drills: %d fresh, %d stale, %d never passed  (window %s)\n",
					len(rows), fresh, stale, never, maxAgeStr)
			}

			if failOnStale {
				var overdue []string
				for _, r := range rows {
					if r.State != "fresh" {
						overdue = append(overdue, r.Drill)
					}
				}
				if len(overdue) > 0 {
					return fmt.Errorf("%d drill(s) are stale or never passed: %s", len(overdue), strings.Join(overdue, ", "))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&maxAgeStr, "max-age", "90d", "freshness window: Go duration or Nd / Nw (e.g. 90d)")
	cmd.Flags().BoolVar(&failOnStale, "fail-on-stale", false, "exit non-zero when any drill is stale or never passed")
	cmd.Flags().StringVar(&format, "format", "text", "output format: text or json")
	return cmd
}

// parseMaxAge accepts Go durations plus the day and week shorthands people
// actually type (90d, 2w).
func parseMaxAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	unit := s[len(s)-1]
	if unit == 'd' || unit == 'w' {
		n, err := strconv.Atoi(s[:len(s)-1])
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		if unit == 'd' {
			return time.Duration(n) * 24 * time.Hour, nil
		}
		return time.Duration(n) * 7 * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	if d < 0 {
		return 0, fmt.Errorf("duration cannot be negative")
	}
	return d, nil
}

func humanAge(d time.Duration) string {
	days := int(d / (24 * time.Hour))
	if days >= 1 {
		return fmt.Sprintf("%dd", days)
	}
	hours := int(d / time.Hour)
	if hours >= 1 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dm", int(d/time.Minute))
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// expandDrillPaths takes files and directories and returns a sorted list of
// drill files; directories are walked for .yaml/.yml.
func expandDrillPaths(args []string) ([]string, error) {
	var files []string
	for _, a := range args {
		info, err := os.Stat(a)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			files = append(files, a)
			continue
		}
		err = filepath.WalkDir(a, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if name != "." && (strings.HasPrefix(name, ".") || name == "node_modules") {
					return filepath.SkipDir
				}
				return nil
			}
			switch strings.ToLower(filepath.Ext(path)) {
			case ".yaml", ".yml":
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	return files, nil
}
