// Package store keeps the index of drill runs.
//
// SQLite (pure Go, no cgo) is a deliberate choice: `go install` must produce a
// working binary on a laptop, a jump host and a build agent with no database
// to provision. Teams that need shared history can point the store at
// PostgreSQL in a later version; the interface here is small enough to swap.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

const schema = `
CREATE TABLE IF NOT EXISTS runs (
	id           TEXT PRIMARY KEY,
	drill_name   TEXT NOT NULL,
	drill_title  TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL,
	started_at   TEXT NOT NULL,
	finished_at  TEXT NOT NULL DEFAULT '',
	rto_ms       INTEGER NOT NULL DEFAULT 0,
	rpo_ms       INTEGER NOT NULL DEFAULT -1,
	total        INTEGER NOT NULL DEFAULT 0,
	passed       INTEGER NOT NULL DEFAULT 0,
	failed       INTEGER NOT NULL DEFAULT 0,
	evidence_dir TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS steps (
	run_id        TEXT NOT NULL,
	step_id       TEXT NOT NULL,
	phase         TEXT NOT NULL,
	target        TEXT NOT NULL,
	status        TEXT NOT NULL,
	started_at    TEXT NOT NULL,
	duration_ms   INTEGER NOT NULL DEFAULT 0,
	exit_code     INTEGER NOT NULL DEFAULT 0,
	error         TEXT NOT NULL DEFAULT '',
	evidence_path TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (run_id, step_id)
);

CREATE INDEX IF NOT EXISTS idx_runs_started ON runs(started_at DESC);
`

// Store is the run index.
type Store struct {
	db *sql.DB
}

// Run is one execution of one drill.
type Run struct {
	ID          string    `json:"id"`
	DrillName   string    `json:"drillName"`
	DrillTitle  string    `json:"drillTitle"`
	Status      string    `json:"status"`
	StartedAt   time.Time `json:"startedAt"`
	FinishedAt  time.Time `json:"finishedAt"`
	RTOMs       int64     `json:"rtoMs"`
	RPOMs       int64     `json:"rpoMs"`
	Total       int       `json:"total"`
	Passed      int       `json:"passed"`
	Failed      int       `json:"failed"`
	EvidenceDir string    `json:"evidenceDir"`
}

// Step is one recorded step outcome.
type Step struct {
	RunID        string    `json:"runId"`
	StepID       string    `json:"stepId"`
	Phase        string    `json:"phase"`
	Target       string    `json:"target"`
	Status       string    `json:"status"`
	StartedAt    time.Time `json:"startedAt"`
	DurationMs   int64     `json:"durationMs"`
	ExitCode     int       `json:"exitCode"`
	Error        string    `json:"error"`
	EvidencePath string    `json:"evidencePath"`
}

// Open opens or creates the store at path.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create store dir: %w", err)
		}
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// CreateRun inserts a run in the "running" state.
func (s *Store) CreateRun(r Run) error {
	_, err := s.db.Exec(
		`INSERT INTO runs (id, drill_name, drill_title, status, started_at, evidence_dir)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		r.ID, r.DrillName, r.DrillTitle, r.Status, ts(r.StartedAt), r.EvidenceDir,
	)
	if err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	return nil
}

// FinishRun records the outcome and counters.
func (s *Store) FinishRun(r Run) error {
	_, err := s.db.Exec(
		`UPDATE runs SET status=?, finished_at=?, rto_ms=?, rpo_ms=?, total=?, passed=?, failed=?
		 WHERE id=?`,
		r.Status, ts(r.FinishedAt), r.RTOMs, r.RPOMs, r.Total, r.Passed, r.Failed, r.ID,
	)
	if err != nil {
		return fmt.Errorf("finish run: %w", err)
	}
	return nil
}

// AddStep records one step outcome.
func (s *Store) AddStep(st Step) error {
	_, err := s.db.Exec(
		`INSERT INTO steps (run_id, step_id, phase, target, status, started_at, duration_ms, exit_code, error, evidence_path)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(run_id, step_id) DO UPDATE SET
		   phase=excluded.phase, target=excluded.target, status=excluded.status,
		   started_at=excluded.started_at, duration_ms=excluded.duration_ms,
		   exit_code=excluded.exit_code, error=excluded.error, evidence_path=excluded.evidence_path`,
		st.RunID, st.StepID, st.Phase, st.Target, st.Status, ts(st.StartedAt),
		st.DurationMs, st.ExitCode, st.Error, st.EvidencePath,
	)
	if err != nil {
		return fmt.Errorf("add step: %w", err)
	}
	return nil
}

// ListRuns returns the most recent runs, newest first.
func (s *Store) ListRuns(limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(
		`SELECT id, drill_name, drill_title, status, started_at, finished_at,
		        rto_ms, rpo_ms, total, passed, failed, evidence_dir
		 FROM runs ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRun loads one run by id.
func (s *Store) GetRun(id string) (Run, error) {
	row := s.db.QueryRow(
		`SELECT id, drill_name, drill_title, status, started_at, finished_at,
		        rto_ms, rpo_ms, total, passed, failed, evidence_dir
		 FROM runs WHERE id=?`, id)
	return scanRun(row)
}

// GetSteps loads every step for a run in execution order.
func (s *Store) GetSteps(runID string) ([]Step, error) {
	rows, err := s.db.Query(
		`SELECT run_id, step_id, phase, target, status, started_at, duration_ms, exit_code, error, evidence_path
		 FROM steps WHERE run_id=? ORDER BY started_at ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Step
	for rows.Next() {
		var st Step
		var started string
		if err := rows.Scan(&st.RunID, &st.StepID, &st.Phase, &st.Target, &st.Status,
			&started, &st.DurationMs, &st.ExitCode, &st.Error, &st.EvidencePath); err != nil {
			return nil, err
		}
		st.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
		out = append(out, st)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRun(sc scanner) (Run, error) {
	var r Run
	var started, finished string
	if err := sc.Scan(&r.ID, &r.DrillName, &r.DrillTitle, &r.Status, &started, &finished,
		&r.RTOMs, &r.RPOMs, &r.Total, &r.Passed, &r.Failed, &r.EvidenceDir); err != nil {
		return r, err
	}
	r.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
	if finished != "" {
		r.FinishedAt, _ = time.Parse(time.RFC3339Nano, finished)
	}
	return r, nil
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}
