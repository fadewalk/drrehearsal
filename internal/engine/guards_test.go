package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

// guardDrill writes a marker file in switchOne; the guard requires the marker
// to exist, so the second switch step must be refused after switchOne deletes it.
func guardDrill(t *testing.T, marker, log string) string {
	t.Helper()
	return fmt.Sprintf(`apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: guarded
spec:
  targets:
    sh:
      executor: local
  objectives:
    rto: 30s
  guards:
    - id: one-alive
      description: at least one site stays active
      target: sh
      run: test -f %s && echo ok
      expect:
        equals: ok
  steps:
    - id: switch-one
      name: first switch
      target: sh
      phase: switch
      run: echo one >> %s && rm -f %s
      rollback: touch %s
    - id: switch-two
      name: second switch
      target: sh
      phase: switch
      run: echo two >> %s
    - id: verify
      name: verify
      target: sh
      phase: verify
      run: echo 200
      expect:
        equals: "200"
`, marker, log, marker, marker, log)
}

func readEvidence(t *testing.T, dir string) []evidence.Record {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out []evidence.Record
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var rec evidence.Record
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		out = append(out, rec)
	}
	return out
}

func TestGuardRefusesNextSwitchAndRollsBack(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "alive")
	log := filepath.Join(dir, "log")
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	e := New(Options{EvidenceRoot: dir, Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), mustParse(t, guardDrill(t, marker, log)))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusRollback {
		t.Fatalf("status = %s, want %s\n%s", sum.Status, StatusRollback, out.String())
	}
	body, _ := os.ReadFile(log)
	if strings.Contains(string(body), "two") {
		t.Fatalf("second switch ran despite a failed guard: %q", body)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("rollback did not restore the marker: %v", err)
	}

	// The failed guard must be in the evidence chain, under its own phase.
	recs := readEvidence(t, filepath.Join(dir, sum.RunID))
	var guardRec *evidence.Record
	for i := range recs {
		if recs[i].Phase == spec.PhaseGuard {
			guardRec = &recs[i]
		}
	}
	if guardRec == nil {
		t.Fatalf("no guard record in evidence")
	}
	if guardRec.Status != StatusFailed || guardRec.Meta["guard"] != "one-alive" {
		t.Fatalf("guard record = %+v", guardRec)
	}
	if err := evidence.Verify(filepath.Join(dir, sum.RunID)); err != nil {
		t.Fatalf("evidence chain: %v", err)
	}
}

func TestGuardOverrideIsRecorded(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "alive")
	log := filepath.Join(dir, "log")
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	e := New(Options{EvidenceRoot: dir, Out: &out, AutoApprove: true, GuardOverrides: []string{"one-alive"}})
	sum, err := e.Run(context.Background(), mustParse(t, guardDrill(t, marker, log)))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusPassed {
		t.Fatalf("status = %s, want passed\n%s", sum.Status, out.String())
	}
	body, _ := os.ReadFile(log)
	if !strings.Contains(string(body), "two") {
		t.Fatalf("second switch did not run under override: %q", body)
	}
	var overridden int
	for _, rec := range readEvidence(t, filepath.Join(dir, sum.RunID)) {
		if rec.Phase == spec.PhaseGuard && rec.Status == StatusFailed && rec.Meta["overridden"] == "true" {
			overridden++
		}
	}
	if overridden == 0 {
		t.Fatal("override was not recorded in evidence")
	}
}

func TestGuardFailsBeforeFirstSwitchTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "missing")
	log := filepath.Join(dir, "log")
	var out bytes.Buffer
	e := New(Options{EvidenceRoot: dir, Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), mustParse(t, guardDrill(t, marker, log)))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusFailed {
		t.Fatalf("status = %s, want failed\n%s", sum.Status, out.String())
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("a switch step ran even though the first guard failed")
	}
}
