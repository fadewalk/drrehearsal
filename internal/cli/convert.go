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
		Confidence:   sum.Confidence,
		Assumptions:  sum.Assumptions,
	}
	for _, s := range sum.Segments {
		r.Segments = append(r.Segments, report.Segment{Name: s.Name, Duration: s.Duration, Target: s.Target})
	}
	for _, c := range sum.Compliance {
		r.Compliance = append(r.Compliance, report.Compliance{Framework: c.Framework, Level: c.Level})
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

// reportFromStore rebuilds a report from persisted history, including the
// RTO breakdown and drill metadata recorded at run time.
func reportFromStore(st *store.Store, run store.Run, steps []store.Step) report.Report {
	segs, err := st.GetSegments(run.ID)
	if err != nil {
		segs = nil
	}
	meta, err := st.GetRunMeta(run.ID)
	if err != nil {
		meta = store.RunMeta{}
	}
	return report.FromStore(run, steps, report.Extra{Segments: segs, Meta: meta})
}

func durationFromMillis(ms int64) time.Duration {
	if ms < 0 {
		return -1
	}
	return time.Duration(ms) * time.Millisecond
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
