package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBindPostgres(t *testing.T) {
	cases := map[string]string{
		"SELECT 1":                                            "SELECT 1",
		"SELECT * FROM runs WHERE id=?":                       "SELECT * FROM runs WHERE id=$1",
		"INSERT INTO steps VALUES (?, ?, ?)":                  "INSERT INTO steps VALUES ($1, $2, $3)",
		"UPDATE runs SET a=?, b=? WHERE id=?":                 "UPDATE runs SET a=$1, b=$2 WHERE id=$3",
		"SELECT * FROM runs ORDER BY started_at DESC LIMIT ?": "SELECT * FROM runs ORDER BY started_at DESC LIMIT $1",
	}
	for in, want := range cases {
		if got := bindPostgres(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestSQLiteRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	if s.Backend() != "sqlite" {
		t.Fatalf("backend = %s, want sqlite", s.Backend())
	}

	started := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	run := Run{ID: "20261201-100000-abcd", DrillName: "mysql-failover", DrillTitle: "MySQL 切换",
		Status: "running", StartedAt: started, EvidenceDir: "/tmp/ev"}
	if err := s.CreateRun(run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := s.AddStep(Step{RunID: run.ID, StepID: "preflight", Phase: "preflight", Target: "db",
		Status: "passed", StartedAt: started, DurationMs: 120, EvidencePath: "/tmp/ev/000.json"}); err != nil {
		t.Fatalf("add step: %v", err)
	}
	run.Status = "passed"
	run.RTOMs = 4200
	run.Total, run.Passed = 1, 1
	if err := s.FinishRun(run); err != nil {
		t.Fatalf("finish run: %v", err)
	}

	got, err := s.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != "passed" || got.RTOMs != 4200 || got.Passed != 1 {
		t.Fatalf("round trip lost fields: %+v", got)
	}
	if !got.StartedAt.Equal(started) {
		t.Fatalf("startedAt = %s, want %s", got.StartedAt, started)
	}

	steps, err := s.GetSteps(run.ID)
	if err != nil {
		t.Fatalf("get steps: %v", err)
	}
	if len(steps) != 1 || steps[0].StepID != "preflight" || steps[0].DurationMs != 120 {
		t.Fatalf("steps = %+v", steps)
	}

	// Re-adding the same step must upsert rather than duplicate.
	if err := s.AddStep(Step{RunID: run.ID, StepID: "preflight", Phase: "preflight", Target: "db",
		Status: "failed", StartedAt: started, DurationMs: 999}); err != nil {
		t.Fatalf("upsert step: %v", err)
	}
	steps, _ = s.GetSteps(run.ID)
	if len(steps) != 1 || steps[0].Status != "failed" || steps[0].DurationMs != 999 {
		t.Fatalf("upsert did not replace: %+v", steps)
	}

	runs, err := s.ListRuns(5)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("list = %+v", runs)
	}
}

func TestOpenRejectsBadPostgres(t *testing.T) {
	// Port 1 is never a database; the point is that the DSN is routed to the
	// PostgreSQL backend rather than treated as a file path.
	_, err := Open("postgres://user:pass@127.0.0.1:1/nope?sslmode=disable&connect_timeout=1")
	if err == nil {
		t.Fatal("expected a connection error")
	}
	if !strings.Contains(err.Error(), "postgres") && !strings.Contains(err.Error(), "connect") {
		t.Fatalf("error should mention the connection: %v", err)
	}
}

func TestOpenAcceptsSQLiteScheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	s, err := Open("sqlite://" + path)
	if err != nil {
		t.Fatalf("Open(sqlite://): %v", err)
	}
	defer s.Close()

	if got := s.Backend(); got != "sqlite" {
		t.Fatalf("backend = %q, want sqlite", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file was not created at %s: %v", path, err)
	}
}
