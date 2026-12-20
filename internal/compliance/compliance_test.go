package compliance

import (
	"strings"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/report"
)

func sampleReport() report.Report {
	return report.Report{
		RunID:        "20261220-100000-abcd",
		DrillName:    "site-switch",
		Status:       "passed",
		RTO:          42 * time.Second,
		RTOObjective: 60 * time.Second,
		Confidence:   "high",
		Assumptions:  []string{"standby capacity equals production"},
		Steps: []report.Step{
			{ID: "guard:alive", Phase: "guard", Status: "passed"},
			{ID: "sw", Phase: "switch", Status: "passed"},
			{ID: "vf", Phase: "verify", Status: "passed"},
		},
	}
}

func statusOf(results []Result, id string) Result {
	for _, r := range results {
		if r.ID == id {
			return r
		}
	}
	return Result{}
}

func TestDORAProfileGradesRun(t *testing.T) {
	p, ok := Get("dora")
	if !ok {
		t.Fatal("dora profile missing")
	}
	results := p.Check(sampleReport(), Facts{})
	if got := statusOf(results, "DORA-25.4-scenario").Status; got != Evidenced {
		t.Fatalf("scenario = %s", got)
	}
	if got := statusOf(results, "DORA-25.5-integrity").Status; got != Partial {
		t.Fatalf("unsigned integrity = %s, want partial", got)
	}
	signed := p.Check(sampleReport(), Facts{SignedBy: "alice"})
	if got := statusOf(signed, "DORA-25.5-integrity").Status; got != Evidenced {
		t.Fatalf("signed integrity = %s, want evidenced", got)
	}

	failed := sampleReport()
	failed.Status = "rolled-back"
	failed.RTO = 90 * time.Second
	results = p.Check(failed, Facts{})
	if got := statusOf(results, "DORA-25.4-scenario").Status; got != Partial {
		t.Fatalf("failed scenario = %s, want partial", got)
	}
	if got := statusOf(results, "DORA-25.4-rto").Status; got != Partial {
		t.Fatalf("over-budget rto = %s, want partial", got)
	}
}

func TestFCAProfileNeedsConfidenceAndRetest(t *testing.T) {
	p, _ := Get("fca")
	r := sampleReport()
	r.Confidence = ""
	results := p.Check(r, Facts{})
	if got := statusOf(results, "FCA-confidence").Status; got != Missing {
		t.Fatalf("confidence = %s, want missing", got)
	}
	if got := statusOf(results, "FCA-retest").Status; got != Partial {
		t.Fatalf("retest = %s, want partial", got)
	}
	at := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	results = p.Check(r, Facts{RetestedAt: &at, RetestRunID: "run-2"})
	if got := statusOf(results, "FCA-retest").Status; got != Evidenced {
		t.Fatalf("retest with later run = %s, want evidenced", got)
	}
}

func TestUnknownFramework(t *testing.T) {
	if _, ok := Get("sox"); ok {
		t.Fatal("unknown framework resolved")
	}
	var b strings.Builder
	p, _ := Get("nist-csf")
	if err := WriteText(&b, p, sampleReport(), Facts{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "RC.RP-03") {
		t.Fatalf("render missing requirement:\n%s", b.String())
	}
}
