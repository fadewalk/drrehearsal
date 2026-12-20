// Package report renders a run for humans: a terminal summary and a
// single-file HTML artifact that can be attached to a change ticket or handed
// to an auditor.
package report

import (
	"fmt"
	"html/template"
	"io"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/store"
	"github.com/fadewalk/drrehearsal/internal/text"
)

// Report is the transport-neutral view of a run. Both the live engine and the
// store can produce one, so there is exactly one renderer.
type Report struct {
	RunID        string
	DrillName    string
	DrillTitle   string
	Status       string
	StartedAt    time.Time
	FinishedAt   time.Time
	RTO          time.Duration
	RTOObjective time.Duration
	RPO          time.Duration
	RPOObjective time.Duration
	EvidenceDir  string
	Steps        []Step
	// Notifications records outbound delivery: the report should show
	// whether the channel was actually told, not assume it.
	Notifications []Notification
	// Segments is the RTO breakdown (prepare, authorize, switch, verify).
	Segments []Segment
	// Metadata recorded with the run: the owner's confidence rating, what the
	// drill assumes, and which frameworks it was mapped to.
	Confidence  string
	Assumptions []string
	Compliance  []Compliance
}

// Segment is one row of the RTO breakdown.
type Segment struct {
	Name     string
	Duration time.Duration
	Target   time.Duration
}

// Verdict grades a segment against its optional target.
func (s Segment) Verdict() string { return verdict(s.Duration, s.Target, false) }

// SegmentsMax is the longest segment, used to scale the HTML bars.
func (r Report) SegmentsMax() time.Duration {
	var max time.Duration
	for _, s := range r.Segments {
		if s.Duration > max {
			max = s.Duration
		}
	}
	if max <= 0 {
		max = time.Second
	}
	return max
}

// Compliance is one framework mapping declared by the drill.
type Compliance struct {
	Framework string
	Level     string
}

// Notification is one webhook delivery shown in the report.
type Notification struct {
	Name       string
	Status     string
	HTTPStatus int
	Error      string
}

// Step is one row of the report.
type Step struct {
	ID       string
	Name     string
	Phase    string
	Target   string
	Status   string
	Duration time.Duration
	ExitCode int
	Error    string
	Evidence string
}

// Extra carries the run's stored segments and metadata. It is optional so a
// run indexed by an older build still renders.
type Extra struct {
	Segments []store.Segment
	Meta     store.RunMeta
}

// FromStore rebuilds a report from the index.
func FromStore(run store.Run, steps []store.Step, extras ...Extra) Report {
	r := Report{
		RunID:       run.ID,
		DrillName:   run.DrillName,
		DrillTitle:  run.DrillTitle,
		Status:      run.Status,
		StartedAt:   run.StartedAt,
		FinishedAt:  run.FinishedAt,
		RTO:         msToDuration(run.RTOMs),
		RPO:         msToDuration(run.RPOMs),
		EvidenceDir: run.EvidenceDir,
	}
	if len(extras) > 0 {
		x := extras[0]
		for _, s := range x.Segments {
			r.Segments = append(r.Segments, Segment{
				Name:     s.Name,
				Duration: msToDuration(s.DurationMs),
				Target:   time.Duration(s.TargetMs) * time.Millisecond,
			})
		}
		r.Confidence = x.Meta.Confidence
		r.Assumptions = x.Meta.Assumptions
		for _, c := range x.Meta.Compliance {
			r.Compliance = append(r.Compliance, Compliance{Framework: c.Framework, Level: c.Level})
		}
		if r.RTOObjective <= 0 && x.Meta.RTOObjectiveMs > 0 {
			r.RTOObjective = time.Duration(x.Meta.RTOObjectiveMs) * time.Millisecond
		}
		if r.RPOObjective <= 0 && x.Meta.RPOObjectiveMs > 0 {
			r.RPOObjective = time.Duration(x.Meta.RPOObjectiveMs) * time.Millisecond
		}
	}
	for _, s := range steps {
		r.Steps = append(r.Steps, Step{
			ID:       s.StepID,
			Name:     s.StepID,
			Phase:    s.Phase,
			Target:   s.Target,
			Status:   s.Status,
			Duration: msToDuration(s.DurationMs),
			ExitCode: s.ExitCode,
			Error:    s.Error,
			Evidence: s.EvidencePath,
		})
	}
	return r
}

// msToDuration keeps the "not measured" sentinel (-1) intact instead of
// turning it into one negative millisecond.
func msToDuration(ms int64) time.Duration {
	if ms < 0 {
		return -1
	}
	return time.Duration(ms) * time.Millisecond
}

func (r Report) Title() string {
	if r.DrillTitle != "" {
		return fmt.Sprintf("%s (%s)", r.DrillName, r.DrillTitle)
	}
	return r.DrillName
}

// PassRate returns passed steps over graded steps.
func (r Report) PassRate() string {
	total, passed := 0, 0
	for _, s := range r.Steps {
		if s.Phase == "rollback" {
			continue
		}
		total++
		if s.Status == "passed" {
			passed++
		}
	}
	if total == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d", passed, total)
}

// RMetrics holds formatted objective comparisons.
func (r Report) Metrics() []Metric {
	return []Metric{
		{
			Label:    "RTO",
			Measured: fmtDuration(r.RTO),
			Target:   optionalDuration(r.RTOObjective),
			Verdict:  verdict(r.RTO, r.RTOObjective, false),
		},
		{
			Label:    "RPO",
			Measured: fmtDurationOpt(r.RPO),
			Target:   optionalDuration(r.RPOObjective),
			Verdict:  verdict(r.RPO, r.RPOObjective, true),
		},
		{
			Label:    "Steps",
			Measured: r.PassRate(),
		},
	}
}

// Metric is a measured-versus-target pair.
type Metric struct {
	Label    string
	Measured string
	Target   string
	Verdict  string
}

// WriteText renders the terminal view.
func WriteText(w io.Writer, r Report) error {
	fmt.Fprintf(w, "\n%s\n", strings.Repeat("─", 72))
	fmt.Fprintf(w, "run       %s\n", r.RunID)
	fmt.Fprintf(w, "drill     %s\n", r.Title())
	fmt.Fprintf(w, "status    %s\n", strings.ToUpper(r.Status))
	fmt.Fprintf(w, "window    %s → %s  (%s)\n",
		r.StartedAt.Format("2006-01-02 15:04:05"),
		r.FinishedAt.Format("15:04:05"),
		fmtDuration(r.FinishedAt.Sub(r.StartedAt)))
	fmt.Fprintf(w, "RTO       %s%s\n", fmtDuration(r.RTO), objectiveNote(r.RTO, r.RTOObjective, false))
	fmt.Fprintf(w, "RPO       %s%s\n", fmtDurationOpt(r.RPO), objectiveNote(r.RPO, r.RPOObjective, true))
	if len(r.Segments) > 0 {
		parts := make([]string, 0, len(r.Segments))
		for _, s := range r.Segments {
			part := s.Name + " " + fmtSegment(s.Duration)
			if s.Target > 0 {
				part += "/" + fmtSegment(s.Target)
			}
			parts = append(parts, part)
		}
		fmt.Fprintf(w, "  split   %s\n", strings.Join(parts, " · "))
	}
	fmt.Fprintf(w, "steps     %s passed\n", r.PassRate())
	if r.Confidence != "" {
		fmt.Fprintf(w, "confidence %s\n", r.Confidence)
	}
	for i, a := range r.Assumptions {
		label := "assumes   "
		if i > 0 {
			label = "          "
		}
		fmt.Fprintf(w, "%s%s\n", label, a)
	}
	if len(r.Compliance) > 0 {
		parts := make([]string, 0, len(r.Compliance))
		for _, c := range r.Compliance {
			if c.Level != "" {
				parts = append(parts, c.Framework+" "+c.Level)
			} else {
				parts = append(parts, c.Framework)
			}
		}
		fmt.Fprintf(w, "mapped    %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintf(w, "evidence  %s\n", r.EvidenceDir)
	for _, n := range r.Notifications {
		line := fmt.Sprintf("notify    %s  %s", n.Name, n.Status)
		if n.HTTPStatus != 0 {
			line += fmt.Sprintf("  (%d)", n.HTTPStatus)
		}
		if n.Error != "" {
			line += "  " + n.Error
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "%s\n", strings.Repeat("─", 72))

	if len(r.Steps) > 0 {
		fmt.Fprintf(w, "%s %s %s %s %s %s %s\n",
			text.Pad("#", 4), text.Pad("STEP", 26), text.Pad("PHASE", 10),
			text.Pad("TARGET", 16), text.Pad("STATUS", 9), text.Pad("TIME", 8), "NOTE")
		for i, s := range r.Steps {
			note := s.Error
			if len(note) > 48 {
				note = note[:47] + "…"
			}
			fmt.Fprintf(w, "%s %s %s %s %s %s %s\n",
				text.Pad(fmt.Sprint(i+1), 4),
				text.Pad(text.Truncate(s.Name, 26), 26),
				text.Pad(s.Phase, 10),
				text.Pad(text.Truncate(s.Target, 16), 16),
				text.Pad(s.Status, 9),
				text.Pad(round(s.Duration), 8),
				note)
		}
	}
	fmt.Fprintf(w, "%s\n", strings.Repeat("─", 72))
	return nil
}

var htmlTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"dur":     fmtDuration,
	"durOpt":  fmtDurationOpt,
	"segDur":  fmtSegment,
	"round":   round,
	"status":  statusClass,
	"metricV": metricClass,
	"time":    func(t time.Time) string { return t.Format("2006-01-02 15:04:05") },
	"inc":     func(i int) int { return i + 1 },
	"notifyC": notifyClass,
	"pct": func(d, max time.Duration) int {
		if max <= 0 {
			return 0
		}
		p := int(d * 100 / max)
		if p < 2 && d > 0 {
			p = 2 // keep a visible sliver for short segments
		}
		return p
	},
}).Parse(htmlSource))

// fmtSegment renders a segment duration, where zero is "0s" rather than the
// dash fmtDuration uses for an unmeasured RTO.
func fmtSegment(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	return fmtDuration(d)
}

// WriteHTML renders a self-contained HTML document with no external assets.
func WriteHTML(w io.Writer, r Report) error {
	return htmlTemplate.Execute(w, r)
}

// notifyClass maps a delivery status onto the shared CSS classes.
func notifyClass(s string) string {
	switch s {
	case "delivered":
		return "ok"
	case "failed":
		return "bad"
	case "skipped":
		return "skip"
	}
	return ""
}

func fmtDuration(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}

// optionalDuration renders a target, or an empty string when none was set.
func optionalDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return fmtDuration(d)
}

func fmtDurationOpt(d time.Duration) string {
	if d < 0 {
		return "not measured"
	}
	// A measured RPO of exactly zero is the best possible outcome (no data
	// lost), not a missing value. fmtDuration renders zero as "-", which would
	// read as "unknown" next to a "met" verdict.
	if d == 0 {
		return "0s"
	}
	return fmtDuration(d)
}

func verdict(measured, target time.Duration, optional bool) string {
	if measured < 0 && optional {
		return "unknown"
	}
	if target <= 0 {
		return ""
	}
	if measured <= target {
		return "met"
	}
	return "missed"
}

func suffix(v string) string {
	if v == "" {
		return ""
	}
	return "  [" + v + "]"
}

// objectiveNote renders " (target 5m) [met]" only when a target exists, so a
// drill without an RPO objective does not print a meaningless dash.
func objectiveNote(measured, target time.Duration, optional bool) string {
	if target <= 0 {
		return ""
	}
	return fmt.Sprintf("  (target %s)%s", fmtDuration(target), suffix(verdict(measured, target, optional)))
}

func statusClass(s string) string {
	switch s {
	case "passed":
		return "ok"
	case "failed":
		return "bad"
	case "error":
		return "err"
	case "skipped":
		return "skip"
	case "rolled-back", "aborted":
		return "warn"
	default:
		return ""
	}
}

func metricClass(v string) string {
	switch v {
	case "met":
		return "ok"
	case "missed":
		return "bad"
	case "unknown":
		return "skip"
	}
	return ""
}

func round(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return d.Round(100 * time.Millisecond).String()
}
