package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// TestHTTPRollbackDoesNotReplayRequest guards a failure mode that would be
// catastrophic in production: if rollback reused the step's Method/Path/Body,
// unwinding a failed GSLB switch would send the same switch request again.
func TestHTTPRollbackDoesNotReplayRequest(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d := mustParse(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: http-rollback
spec:
  targets:
    api:
      executor: http
      baseURL: `+srv.URL+`
  steps:
    - id: shift-traffic
      name: shift traffic
      target: api
      phase: switch
      method: POST
      path: /switch
      expect:
        status: 500
      rollback: echo undone
`)

	eng := New(Options{EvidenceRoot: t.TempDir()})
	sum, err := eng.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("server received %d requests, want exactly 1: rollback must not replay the switch request", got)
	}

	var undo *Outcome
	for i := range sum.Outcomes {
		if sum.Outcomes[i].Step.Phase == spec.PhaseRollback {
			undo = &sum.Outcomes[i]
		}
	}
	if undo == nil {
		t.Fatalf("no rollback outcome recorded, outcomes: %+v", sum.Outcomes)
	}
	if undo.Status != StatusPassed {
		t.Fatalf("rollback status = %s (%v), want passed", undo.Status, undo.Err)
	}
	if undo.Target.Executor != "local" {
		t.Fatalf("rollback target executor = %q, want local", undo.Target.Executor)
	}
}
