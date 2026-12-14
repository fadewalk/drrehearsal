package cli

import (
	"time"

	"github.com/fadewalk/drrehearsal/internal/engine"
	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/report"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/store"
)

// toReport converts a live run into the shared report shape.
func toReport(sum *engine.Summary) report.Report {
	r := report.Report{
		RunID:        sum.RunID,
		DrillName:    sum.DrillName,
		DrillTitle:   sum.DrillTitle,
		Status:       sum.Status,
		StartedAt:    sum.StartedAt,
		FinishedAt:   sum.FinishedAt,
		RTO:          sum.RTO,
		RTOObjective: sum.RTOObjective,
		RPO:          sum.RPO,
		RPOObjective: sum.RPOObjective,
		EvidenceDir:  sum.EvidenceDir,
	}
	for _, n := range sum.Notifications {
		r.Notifications = append(r.Notifications, report.Notification{
			Name: n.Name, Status: n.Status, HTTPStatus: n.HTTPStatus, Error: n.Error,
		})
	}
	for _, o := range sum.Outcomes {
		errText := ""
		if o.Err != nil {
			errText = o.Err.Error()
		}
		r.Steps = append(r.Steps, report.Step{
			ID:       o.Step.ID,
			Name:     o.Step.Name,
			Phase:    o.Step.Phase,
			Target:   targetLabel(o.Target),
			Status:   o.Status,
			Duration: o.Result.Duration,
			ExitCode: o.Result.ExitCode,
			Error:    errText,
			Evidence: o.Evidence,
		})
	}
	return r
}

// reportFromStore rebuilds a report from persisted history.
func reportFromStore(run store.Run, steps []store.Step) report.Report {
	r := report.Report{
		RunID:       run.ID,
		DrillName:   run.DrillName,
		DrillTitle:  run.DrillTitle,
		Status:      run.Status,
		StartedAt:   run.StartedAt,
		FinishedAt:  run.FinishedAt,
		RTO:         durationFromMillis(run.RTOMs),
		RPO:         durationFromMillis(run.RPOMs),
		EvidenceDir: run.EvidenceDir,
	}
	for _, s := range steps {
		r.Steps = append(r.Steps, report.Step{
			ID:       s.StepID,
			Name:     s.StepID,
			Phase:    s.Phase,
			Target:   s.Target,
			Status:   s.Status,
			Duration: durationFromMillis(s.DurationMs),
			ExitCode: s.ExitCode,
			Error:    s.Error,
			Evidence: s.EvidencePath,
		})
	}
	return r
}

// targetLabel renders a target the way an operator thinks about it: the
// address first, because that is what they will paste into a terminal.
func targetLabel(t spec.Target) string {
	switch t.Executor {
	case "ssh":
		if t.Host != "" {
			return t.Host
		}
	case "http":
		if t.BaseURL != "" {
			return t.BaseURL
		}
	case "sql":
		if t.Driver != "" {
			return t.Driver
		}
	}
	if t.Executor != "" {
		return t.Executor
	}
	return "-"
}

func evidenceVerify(dir string) error {
	return evidence.Verify(dir)
}

// durationFromMillis converts stored milliseconds back to a duration.
// A negative value means "not measured" and is preserved.
func durationFromMillis(ms int64) time.Duration {
	if ms < 0 {
		return -1
	}
	return time.Duration(ms) * time.Millisecond
}
