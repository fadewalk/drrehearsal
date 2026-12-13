package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

func mustParse(t *testing.T, src string) *spec.Drill {
	t.Helper()
	d, err := spec.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse drill: %v", err)
	}
	return d
}

const passingDrill = `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: passing
  title: passing drill
spec:
  targets:
    sh:
      executor: local
  objectives:
    rto: 30s
  steps:
    - id: switch
      name: switch
      target: sh
      phase: switch
      run: sleep 0.1 && echo switched
    - id: verify
      name: verify
      target: sh
      phase: verify
      run: echo 200
      expect:
        equals: "200"
`

const failingDrill = `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: failing
spec:
  targets:
    sh:
      executor: local
  steps:
    - id: switch
      name: switch
      target: sh
      phase: switch
      run: echo switched
      rollback: echo undone
    - id: verify
      name: verify
      target: sh
      phase: verify
      run: echo 500
      expect:
        equals: "200"
`

func TestRunPassesAndMeasuresRTO(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	e := New(Options{EvidenceRoot: dir, Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), mustParse(t, passingDrill))
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out.String())
	}
	if !sum.Passed() {
		t.Fatalf("expected pass, status=%s\n%s", sum.Status, out.String())
	}
	if sum.RTO <= 0 {
		t.Fatalf("RTO not measured: %v", sum.RTO)
	}
	if sum.RTO > sum.RTOObjective {
		t.Fatalf("RTO %v exceeded objective %v", sum.RTO, sum.RTOObjective)
	}
	if err := evidence.Verify(filepath.Join(dir, sum.RunID)); err != nil {
		t.Fatalf("evidence chain: %v", err)
	}
}

func TestFailureTriggersReverseRollback(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	e := New(Options{EvidenceRoot: dir, Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), mustParse(t, failingDrill))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusRollback {
		t.Fatalf("status = %s, want %s\n%s", sum.Status, StatusRollback, out.String())
	}
	if sum.Passed() {
		t.Fatal("a rolled-back drill must not report success")
	}

	var rollbackSeen bool
	for _, o := range sum.Outcomes {
		if o.Step.Phase == spec.PhaseRollback {
			rollbackSeen = true
			if o.Status != StatusPassed {
				t.Fatalf("rollback step failed: %v", o.Err)
			}
		}
	}
	if !rollbackSeen {
		t.Fatal("no rollback step was executed")
	}

	// The rollback record must exist on disk and keep the chain intact.
	if err := evidence.Verify(filepath.Join(dir, sum.RunID)); err != nil {
		t.Fatalf("evidence chain after rollback: %v", err)
	}
}

func TestPreflightFailureTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	src := strings.Replace(passingDrill,
		"steps:",
		`preflight:
    - id: gate
      name: gate
      target: sh
      run: exit 1
  steps:`, 1)

	e := New(Options{EvidenceRoot: dir, Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), mustParse(t, src))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusAborted {
		t.Fatalf("status = %s, want aborted", sum.Status)
	}
	for _, o := range sum.Outcomes {
		if o.Step.Phase == spec.PhaseRollback {
			t.Fatal("preflight failure must not trigger rollback")
		}
	}
}

func TestPlanTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	e := New(Options{EvidenceRoot: dir, Out: &out, DryRun: true})
	if _, err := e.Run(context.Background(), mustParse(t, passingDrill)); err != nil {
		t.Fatalf("plan: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("plan wrote %d entries to the evidence dir", len(entries))
	}
	if !strings.Contains(out.String(), "nothing was executed") {
		t.Fatalf("plan output missing notice:\n%s", out.String())
	}
}
