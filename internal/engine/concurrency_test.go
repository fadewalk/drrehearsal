package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

// A step that only succeeds on its third run is the everyday case retries
// exist for: a replica that has not finished catching up yet.
func TestRetrySucceedsOnLaterAttempt(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "n")

	d := mustParse(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: retry
spec:
  targets:
    sh:
      executor: local
  steps:
    - id: probe
      name: wait for replica
      target: sh
      phase: verify
      idempotent: true
      retries: 2
      retryDelay: 50ms
      run: |
        n=$(cat `+counter+` 2>/dev/null || echo 0); n=$((n+1)); echo $n > `+counter+`; echo $n
      expect:
        equals: "3"
`)

	var out bytes.Buffer
	e := New(Options{EvidenceRoot: t.TempDir(), Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	op := sum.Outcomes[0]
	if op.Status != StatusPassed {
		t.Fatalf("expected passed, got %s (%v)", op.Status, op.Err)
	}
	if op.Attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", op.Attempts)
	}
	if !strings.Contains(out.String(), "after 3 attempts") {
		t.Fatalf("terminal output should say how many attempts ran:\n%s", out.String())
	}
}

func TestRetryExhausted(t *testing.T) {
	d := mustParse(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: retry-exhausted
spec:
  targets:
    sh:
      executor: local
  steps:
    - id: probe
      name: never ready
      target: sh
      phase: verify
      idempotent: true
      retries: 1
      retryDelay: 20ms
      run: echo never
      expect:
        equals: "ready"
`)

	var out bytes.Buffer
	e := New(Options{EvidenceRoot: t.TempDir(), Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Outcomes[0].Attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", sum.Outcomes[0].Attempts)
	}
	if sum.Status != StatusRollback {
		t.Fatalf("expected rolled-back, got %s", sum.Status)
	}
}

// Retrying a step that is not declared idempotent must not even parse: that
// is the difference between a drill and an outage.
func TestRetryRequiresIdempotent(t *testing.T) {
	_, err := spec.Parse([]byte(`
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: bad-retry
spec:
  targets:
    sh:
      executor: local
  steps:
    - id: switch
      name: flip primary
      target: sh
      phase: switch
      retries: 3
      run: echo flip
`))
	if err == nil {
		t.Fatal("expected validation error for retries without idempotent")
	}
	if !strings.Contains(err.Error(), "idempotent") {
		t.Fatalf("error should explain idempotent, got %v", err)
	}
}

// Four independent probes of 300ms each should finish in roughly 300ms, not
// 1200ms, and the outcomes must still come back in declaration order.
func TestParallelVerifyBatch(t *testing.T) {
	d := mustParse(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: parallel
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
    - id: v1
      name: check api
      target: sh
      phase: verify
      parallel: true
      run: sleep 0.3 && echo ok
      expect:
        equals: ok
    - id: v2
      name: check db
      target: sh
      phase: verify
      parallel: true
      run: sleep 0.3 && echo ok
      expect:
        equals: ok
    - id: v3
      name: check cache
      target: sh
      phase: verify
      parallel: true
      run: sleep 0.3 && echo ok
      expect:
        equals: ok
    - id: v4
      name: check queue
      target: sh
      phase: verify
      parallel: true
      run: sleep 0.3 && echo ok
      expect:
        equals: ok
    - id: after
      name: serial step
      target: sh
      phase: verify
      run: echo done
`)

	dir := t.TempDir()
	var out bytes.Buffer
	e := New(Options{EvidenceRoot: dir, Out: &out, AutoApprove: true, MaxParallel: 4})

	start := time.Now()
	sum, err := e.Run(context.Background(), d)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusPassed {
		t.Fatalf("expected passed, got %s", sum.Status)
	}

	// 4 x 300ms serial would be 1.2s; the loose upper bound keeps this from
	// flaking on a loaded CI box while still proving they overlapped.
	if elapsed > 900*time.Millisecond {
		t.Fatalf("batch did not overlap: took %s", elapsed)
	}

	var order []string
	for _, o := range sum.Outcomes {
		order = append(order, o.Step.ID)
	}
	want := []string{"switch", "v1", "v2", "v3", "v4", "after"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("outcomes out of declaration order: %v", order)
	}

	if err := evidence.Verify(sum.EvidenceDir); err != nil {
		t.Fatalf("evidence chain broken by concurrent writes: %v", err)
	}

	// One record per step, no duplicates from the retry or parallel paths.
	entries, err := os.ReadDir(sum.EvidenceDir)
	if err != nil {
		t.Fatalf("read evidence dir: %v", err)
	}
	if len(entries) != len(want) {
		t.Fatalf("expected %d evidence records, got %d", len(want), len(entries))
	}
}

func TestParallelOnlyOnVerify(t *testing.T) {
	_, err := spec.Parse([]byte(`
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: bad-parallel
spec:
  targets:
    sh:
      executor: local
  steps:
    - id: switch
      name: flip
      target: sh
      phase: switch
      parallel: true
      run: echo flip
`))
	if err == nil {
		t.Fatal("expected validation error for parallel on a switch step")
	}
}
