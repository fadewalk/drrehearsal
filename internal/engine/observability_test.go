package engine

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// promServer answers /api/v1/query with one vector sample carrying value.
func obsPromServer(t *testing.T, value string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1700000000,%q]}]}}`, value)
	}))
}

// observabilityDrill gates its only switch step on a Prometheus assertion. No
// run/method on the guard: the assertion is the whole check.
func observabilityDrill(promURL, marker string) string {
	return fmt.Sprintf(`apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: obs-gated
  drillLevel: L3
spec:
  targets:
    sh:
      executor: local
  objectives:
    rto: 30s
  guards:
    - id: error-budget-ok
      description: 5xx ratio under 5%%
      target: sh
      expect:
        prometheus:
          url: %s
          query: sum(rate(http_requests_total{code=~"5.."}[5m])) / sum(rate(http_requests_total[5m]))
          compare: lt
          value: 0.05
  steps:
    - id: switch
      name: switch traffic
      target: sh
      phase: switch
      run: echo switched > %s
    - id: verify
      name: verify
      target: sh
      phase: verify
      run: echo 200
      expect:
        equals: "200"
`, promURL, marker)
}

func TestPrometheusOnlyGuardPassesWhenHealthy(t *testing.T) {
	srv := obsPromServer(t, "0.01")
	defer srv.Close()
	marker := filepath.Join(t.TempDir(), "switched")
	var out bytes.Buffer
	e := New(Options{EvidenceRoot: t.TempDir(), Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), mustParse(t, observabilityDrill(srv.URL, marker)))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusPassed {
		t.Fatalf("status = %s, want passed\n%s", sum.Status, out.String())
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("switch step did not run: %v", err)
	}
	if len(sum.Outcomes) < 3 || sum.Outcomes[0].Step.Phase != spec.PhaseGuard || sum.Outcomes[0].Status != StatusPassed {
		t.Fatalf("outcomes = %+v", sum.Outcomes)
	}
}

func TestPrometheusOnlyGuardBlocksSwitchWhenBurning(t *testing.T) {
	srv := obsPromServer(t, "0.42")
	defer srv.Close()
	marker := filepath.Join(t.TempDir(), "switched")
	var out bytes.Buffer
	e := New(Options{EvidenceRoot: t.TempDir(), Out: &out, AutoApprove: true})
	sum, err := e.Run(context.Background(), mustParse(t, observabilityDrill(srv.URL, marker)))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status == StatusPassed {
		t.Fatalf("burning error budget should block the drill\n%s", out.String())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("switch step ran despite the failed observability gate")
	}
	if !strings.Contains(out.String(), "error-budget-ok") {
		t.Fatalf("output does not name the failed guard:\n%s", out.String())
	}
}

func TestPrometheusOnlyGuardCanBeOverridden(t *testing.T) {
	srv := obsPromServer(t, "0.42")
	defer srv.Close()
	marker := filepath.Join(t.TempDir(), "switched")
	var out bytes.Buffer
	e := New(Options{EvidenceRoot: t.TempDir(), Out: &out, AutoApprove: true, GuardOverrides: []string{"error-budget-ok"}})
	sum, err := e.Run(context.Background(), mustParse(t, observabilityDrill(srv.URL, marker)))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != StatusPassed {
		t.Fatalf("override should let the drill pass, got %s\n%s", sum.Status, out.String())
	}
}
