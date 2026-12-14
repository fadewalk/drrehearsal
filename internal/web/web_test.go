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

func authFixture(t *testing.T) (*Server, string) {
	t.Helper()
	s, _ := fixture(t)
	s.Tokens = map[string]string{
		"viewer-token-0123456":  "viewer",
		"auditor-token-0123456": "auditor",
	}
	audit := filepath.Join(t.TempDir(), "audit.jsonl")
	s.AuditPath = audit
	return s, audit
}

func getAs(t *testing.T, s *Server, path, token string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec.Result(), rec.Body.String()
}

func TestAuthRolesAndAudit(t *testing.T) {
	s, audit := authFixture(t)

	resp, _ := getAs(t, s, "/", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", resp.StatusCode)
	}
	resp, body := getAs(t, s, "/", "viewer-token-0123456")
	if resp.StatusCode != 200 || !strings.Contains(body, "viewer") {
		t.Fatalf("viewer index: %d, role shown %v", resp.StatusCode, strings.Contains(body, "viewer"))
	}
	resp, _ = getAs(t, s, "/runs/20261214-120000-abcd/verify", "viewer-token-0123456")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer verify: %d", resp.StatusCode)
	}
	resp, _ = getAs(t, s, "/runs/20261214-120000-abcd/verify", "auditor-token-0123456")
	if resp.StatusCode != 200 {
		t.Fatalf("auditor verify: %d", resp.StatusCode)
	}
	resp, _ = getAs(t, s, "/runs/20261214-120000-abcd/report", "viewer-token-0123456")
	if resp.StatusCode != 200 {
		t.Fatalf("viewer report: %d", resp.StatusCode)
	}

	raw, err := os.ReadFile(audit)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 5 {
		t.Fatalf("audit lines = %d: %s", len(lines), raw)
	}
	if !strings.Contains(string(raw), `"status":401`) || !strings.Contains(string(raw), `"status":403`) {
		t.Fatalf("audit does not record denials: %s", raw)
	}
}

func TestQueryTokenBecomesCookieAndLeavesURL(t *testing.T) {
	s, _ := authFixture(t)
	path := "/?token=viewer-token-0123456&limit=10"
	req, _ := http.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	res := rec.Result()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("query token: %d", res.StatusCode)
	}
	if loc := res.Header.Get("Location"); loc != "/?limit=10" {
		t.Fatalf("location = %q", loc)
	}
	cookie := res.Cookies()[0]
	if cookie.Name != "dr_session" || !cookie.HttpOnly {
		t.Fatalf("cookie = %+v", cookie)
	}
	req, _ = http.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("cookie session: %d", rec.Code)
	}
}
