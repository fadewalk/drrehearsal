package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/store"
)

func fixture(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ev := filepath.Join(dir, "evidence")
	runID := "20261214-120000-abcd"
	run := store.Run{
		ID: runID, DrillName: "hello-drill", DrillTitle: "三分钟跑通第一个演练",
		Status: "passed", StartedAt: time.Now().Add(-2 * time.Minute),
		EvidenceDir: filepath.Join(ev, runID),
	}
	if err := st.CreateRun(run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := st.AddStep(store.Step{RunID: runID, StepID: "switch", Phase: "switch",
		Target: "local", Status: "passed", StartedAt: time.Now(), DurationMs: 500}); err != nil {
		t.Fatalf("add step: %v", err)
	}
	run.FinishedAt = time.Now()
	run.Total, run.Passed, run.RTOMs = 1, 1, 900
	if err := st.FinishRun(run); err != nil {
		t.Fatalf("finish: %v", err)
	}

	if err := os.MkdirAll(run.EvidenceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run.EvidenceDir, "000-switch.json"), []byte(`{"stepId":"switch"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	return &Server{Store: st, EvidenceRoot: ev, Version: "test"}, ev
}

func get(t *testing.T, s *Server, path string) (*http.Response, string) {
	t.Helper()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp, b.String()
}

func TestPagesRender(t *testing.T) {
	s, _ := fixture(t)

	resp, body := get(t, s, "/")
	if resp.StatusCode != 200 || !strings.Contains(body, "hello-drill") {
		t.Fatalf("index: %d, drill present %v", resp.StatusCode, strings.Contains(body, "hello-drill"))
	}

	resp, body = get(t, s, "/runs/20261214-120000-abcd")
	if resp.StatusCode != 200 || !strings.Contains(body, "switch") {
		t.Fatalf("run page: %d", resp.StatusCode)
	}
	if !strings.Contains(body, "Check chain") {
		t.Fatal("run page has no chain link")
	}

	resp, _ = get(t, s, "/runs/20261214-120000-abcd/report")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("report: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	resp, body = get(t, s, "/runs/20261214-120000-abcd/verify")
	if resp.StatusCode != 200 || !strings.Contains(body, "No signature") {
		t.Fatalf("verify page: %d", resp.StatusCode)
	}
}

func TestUnknownRunIsNotFound(t *testing.T) {
	s, _ := fixture(t)
	resp, _ := get(t, s, "/runs/does-not-exist")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestConsoleRejectsWrites(t *testing.T) {
	s, _ := fixture(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	res, err := http.Post(srv.URL+"/", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", res.StatusCode)
	}
}

func TestEvidencePathTraversalFails(t *testing.T) {
	s, _ := fixture(t)
	// The mux normalises the path, so the interesting case is a file name
	// that is syntactically a path rather than a name.
	resp, _ := get(t, s, "/runs/20261214-120000-abcd/evidence/..%2findex.db")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("traversal status = %d, want 404", resp.StatusCode)
	}

	resp, body := get(t, s, "/runs/20261214-120000-abcd/evidence/000-switch.json")
	if resp.StatusCode != 200 || !strings.Contains(body, "switch") {
		t.Fatalf("record: %d", resp.StatusCode)
	}
}
