package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

func runDrill(t *testing.T, doc string) (*Summary, string, *strings.Builder) {
	t.Helper()
	d, err := spec.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := &strings.Builder{}
	root := t.TempDir()
	e := New(Options{EvidenceRoot: root, Out: out})
	sum, err := e.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return sum, root, out
}

func promServer(t *testing.T, value string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != "sum(up)" {
			t.Errorf("unexpected query %q", r.URL.Query().Get("query"))
		}
		body := `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1700000000,"` + value + `"]}]}}`
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
}

func TestPrometheusAssertionPasses(t *testing.T) {
	srv := promServer(t, "3")
	defer srv.Close()

	sum, _, out := runDrill(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata: {name: prom-drill}
spec:
  targets:
    local: {executor: local}
  steps:
    - id: replicas
      phase: verify
      target: local
      run: echo checked
      expect:
        prometheus:
          url: `+srv.URL+`
          query: sum(up)
          compare: gte
          value: 2
`)

	if !sum.Passed() {
		t.Fatalf("expected pass, got %s: %v", sum.Status, sum.Outcomes[0].Err)
	}
	if !strings.Contains(out.String(), "prometheus.value") && !strings.Contains(out.String(), "replicas") {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
}

func TestPrometheusAssertionFails(t *testing.T) {
	srv := promServer(t, "1")
	defer srv.Close()

	sum, _, _ := runDrill(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata: {name: prom-fail}
spec:
  targets:
    local: {executor: local}
  steps:
    - id: replicas
      phase: verify
      target: local
      run: echo checked
      expect:
        prometheus:
          url: `+srv.URL+`
          query: sum(up)
          compare: gte
          value: 2
`)
	if sum.Outcomes[0].Status != StatusFailed {
		t.Fatalf("status = %s, want failed", sum.Outcomes[0].Status)
	}
	if sum.Outcomes[0].Err == nil || !strings.Contains(sum.Outcomes[0].Err.Error(), "want gte 2") {
		t.Fatalf("error should explain the threshold, got %v", sum.Outcomes[0].Err)
	}
}

func TestPrometheusUnreachableFails(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing is listening now

	sum, _, _ := runDrill(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata: {name: prom-down}
spec:
  targets:
    local: {executor: local}
  steps:
    - id: replicas
      phase: verify
      target: local
      run: echo checked
      expect:
        prometheus: {url: `+url+`, query: sum(up)}
`)
	if sum.Outcomes[0].Status != StatusFailed {
		t.Fatalf("status = %s, want failed", sum.Outcomes[0].Status)
	}
	if sum.Outcomes[0].Err == nil || !strings.Contains(sum.Outcomes[0].Err.Error(), "prometheus") {
		t.Fatalf("error should name prometheus, got %v", sum.Outcomes[0].Err)
	}
}

func TestNotificationDeliveredAndRecorded(t *testing.T) {
	var calls int32
	var payload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &payload)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	sum, root, out := runDrill(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata: {name: notify-drill}
spec:
  targets:
    local: {executor: local}
  notify:
    - name: chat
      url: `+srv.URL+`/hook?token=secret
  steps:
    - id: noop
      phase: verify
      target: local
      run: "true"
`)
	if sum.Notifications[0].Status != "delivered" {
		t.Fatalf("notification = %+v, want delivered", sum.Notifications[0])
	}
	if payload["runId"] != sum.RunID || payload["status"] != StatusPassed {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(out.String(), "notify  chat") {
		t.Fatalf("console should mention the webhook:\n%s", out.String())
	}

	// The token must not appear anywhere in the evidence.
	dir := root + "/" + sum.RunID
	if err := evidence.Verify(dir); err != nil {
		t.Fatalf("chain should stay intact with a notify record: %v", err)
	}
	raw := readAll(t, dir)
	if strings.Contains(raw, "token=secret") {
		t.Fatal("the webhook token leaked into the evidence")
	}
}

func TestNotificationFailureIsNotFatal(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()

	sum, _, _ := runDrill(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata: {name: notify-down}
spec:
  targets:
    local: {executor: local}
  notify:
    - name: chat
      url: `+url+`
      timeout: 2s
  steps:
    - id: noop
      phase: verify
      target: local
      run: "true"
`)
	if sum.Status != StatusPassed {
		t.Fatalf("a failed webhook must not fail the drill, got %s", sum.Status)
	}
	if sum.Notifications[0].Status != "failed" {
		t.Fatalf("notification = %+v, want failed", sum.Notifications[0])
	}
}

func TestNotificationFilteredByStatus(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()

	sum, _, _ := runDrill(t, `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata: {name: notify-filter}
spec:
  targets:
    local: {executor: local}
  notify:
    - name: oncall
      url: `+srv.URL+`
      on: [failed]
  steps:
    - id: noop
      phase: verify
      target: local
      run: "true"
`)
	if sum.Notifications[0].Status != "skipped" {
		t.Fatalf("notification = %+v, want skipped", sum.Notifications[0])
	}
	if calls != 0 {
		t.Fatalf("webhook was called %d times, want 0", calls)
	}
}

func readAll(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read evidence dir: %v", err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(dir + "/" + e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		b.Write(data)
	}
	return b.String()
}
