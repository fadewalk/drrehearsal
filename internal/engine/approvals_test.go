package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

const approvalDrill = `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: two-person-rule
spec:
  targets:
    sh:
      executor: local
  steps:
    - id: gate
      name: promote the standby
      target: sh
      phase: switch
      risk: high
      approval: true
      requiredApprovals: 2
      run: echo promoted
    - id: after
      name: check it took
      target: sh
      phase: verify
      run: echo ok
`

func approvalEngine(t *testing.T, names []string, consent bool) (*Engine, *bytes.Buffer, string) {
	t.Helper()
	dir := t.TempDir()
	var out bytes.Buffer
	e := New(Options{
		EvidenceRoot: dir,
		Out:          &out,
		Approve: func(s spec.Step, i, n int) (Approval, bool, error) {
			if i-1 >= len(names) {
				return Approval{By: "extra", At: time.Now()}, consent, nil
			}
			return Approval{By: names[i-1], At: time.Now()}, consent, nil
		},
	})
	return e, &out, dir
}

func TestTwoDistinctApprovals(t *testing.T) {
	d := mustParse(t, approvalDrill)
	e, _, dir := approvalEngine(t, []string{"alice", "bob"}, true)
	sum, err := e.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusPassed {
		t.Fatalf("status = %s, want passed (%s)", sum.Status, sum.Outcomes[0].Err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, sum.RunID, "000-gate.json"))
	if err != nil {
		t.Fatalf("read record: %v", err)
	}
	var rec evidence.Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Meta["approvals"] != "2" {
		t.Fatalf("approvals meta = %q", rec.Meta["approvals"])
	}
	if rec.Meta["approval.1.by"] != "alice" || rec.Meta["approval.2.by"] != "bob" {
		t.Fatalf("approver meta = %v", rec.Meta)
	}
	if rec.Meta["approval.1.at"] == "" {
		t.Fatal("approval timestamp missing")
	}
}

func TestSamePersonTwiceIsRefused(t *testing.T) {
	d := mustParse(t, approvalDrill)
	e, _, _ := approvalEngine(t, []string{"alice", "alice"}, true)
	sum, err := e.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status == StatusPassed {
		t.Fatal("run passed with one person signing twice")
	}
	if sum.Outcomes[0].Status != StatusError {
		t.Fatalf("gate status = %s, want error", sum.Outcomes[0].Status)
	}
}

func TestDeclinedApprovalSkipsTheStep(t *testing.T) {
	d := mustParse(t, approvalDrill)
	e, out, _ := approvalEngine(t, []string{"alice"}, false)
	sum, err := e.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Outcomes[0].Status != StatusSkipped {
		t.Fatalf("gate status = %s, want skipped", sum.Outcomes[0].Status)
	}
	if sum.Status == StatusPassed {
		t.Fatal("run passed although the change was declined")
	}
	if !bytes.Contains(out.Bytes(), []byte("skipped (declined)")) {
		t.Fatalf("output does not say declined:\n%s", out.String())
	}
}
