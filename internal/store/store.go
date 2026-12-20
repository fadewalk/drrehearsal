// Package store keeps the index of drill runs.
//
// SQLite (pure Go, no cgo) is a deliberate choice: `go install` must produce a
// working binary on a laptop, a jump host and a build agent with no database
// to provision. Teams that need shared history can point the store at
// PostgreSQL in a later version; the interface here is small enough to swap.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver
	_ "modernc.org/sqlite"             // registers the "sqlite" driver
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

CREATE TABLE IF NOT EXISTS run_segments (
	run_id      TEXT NOT NULL,
	seq         INTEGER NOT NULL,
	name        TEXT NOT NULL,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	target_ms   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (run_id, seq)
);

CREATE TABLE IF NOT EXISTS run_meta (
	run_id           TEXT PRIMARY KEY,
	confidence       TEXT NOT NULL DEFAULT '',
	assumptions      TEXT NOT NULL DEFAULT '',
	compliance       TEXT NOT NULL DEFAULT '',
	rto_objective_ms INTEGER NOT NULL DEFAULT 0,
	rpo_objective_ms INTEGER NOT NULL DEFAULT 0
);
`

// Store is the run index.
//
// One binary, two backends: a file for a laptop and a PostgreSQL database for
// a team. The queries below are written with ? placeholders and rebound for
// PostgreSQL at call time, so the two paths cannot drift apart.
type Store struct {
	db   *sql.DB
	bind func(string) string
}

// Backend names the storage in use, for `list --verbose` style output.
func (s *Store) Backend() string {
	if s.bind == nil {
		return "sqlite"
	}
	return "postgres"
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

// Segment is one phase of the RTO breakdown, with its optional objective.
type Segment struct {
	Name       string `json:"name"`
	DurationMs int64  `json:"durationMs"`
	TargetMs   int64  `json:"targetMs,omitempty"`
}

// RunMeta is the drill-level metadata a report needs after the YAML is gone:
// who vouched for the assumptions, how confident they were, which frameworks
// the drill was mapped to, and the objectives the run is graded against.
type RunMeta struct {
	Confidence     string       `json:"confidence,omitempty"`
	Assumptions    []string     `json:"assumptions,omitempty"`
	Compliance     []Compliance `json:"compliance,omitempty"`
	RTOObjectiveMs int64        `json:"rtoObjectiveMs,omitempty"`
	RPOObjectiveMs int64        `json:"rpoObjectiveMs,omitempty"`
}

// Compliance is one framework mapping stored with a run.
type Compliance struct {
	Framework string `json:"framework"`
	Level     string `json:"level,omitempty"`
}

// Open opens or creates the store. A postgres:// or postgresql:// DSN goes to
// PostgreSQL; anything else is treated as a SQLite file path.
func Open(dsn string) (*Store, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		return openPostgres(dsn)
	}
	path := strings.TrimPrefix(dsn, "sqlite://")
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create store dir: %w", err)
		}
	}
	dsnPath := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsnPath)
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

// openPostgres connects to a shared run index.
func openPostgres(dsn string) (*Store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	// A team shares one database; ten connections is enough for the handful
	// of concurrent CLI processes a drill day produces, and small enough that
	// a forgotten laptop cannot exhaust the server.
	db.SetMaxOpenConns(10)
	ctx, cancel := contextWithTimeout(10 * time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return &Store{db: db, bind: bindPostgres}, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// sql rebinds the query for the active backend.
func (s *Store) sql(query string) string {
	if s.bind == nil {
		return query
	}
	return s.bind(query)
}

// bindPostgres turns ? placeholders into $1, $2, … which is what
// database/sql expects from pgx. Every query in this package is a plain
// statement with no ? inside string literals, so a left-to-right scan is exact.
func bindPostgres(query string) string {
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteString("$")
			b.WriteString(fmt.Sprint(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CreateRun inserts a run in the "running" state.
func (s *Store) CreateRun(r Run) error {
	_, err := s.db.Exec(
		s.sql(`INSERT INTO runs (id, drill_name, drill_title, status, started_at, evidence_dir)
		 VALUES (?, ?, ?, ?, ?, ?)`),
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
		s.sql(`UPDATE runs SET status=?, finished_at=?, rto_ms=?, rpo_ms=?, total=?, passed=?, failed=?
		 WHERE id=?`),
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
		s.sql(`INSERT INTO steps (run_id, step_id, phase, target, status, started_at, duration_ms, exit_code, error, evidence_path)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(run_id, step_id) DO UPDATE SET
		   phase=excluded.phase, target=excluded.target, status=excluded.status,
		   started_at=excluded.started_at, duration_ms=excluded.duration_ms,
		   exit_code=excluded.exit_code, error=excluded.error, evidence_path=excluded.evidence_path`),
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
		s.sql(`SELECT id, drill_name, drill_title, status, started_at, finished_at,
		        rto_ms, rpo_ms, total, passed, failed, evidence_dir
		 FROM runs ORDER BY started_at DESC LIMIT ?`), limit)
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
		s.sql(`SELECT id, drill_name, drill_title, status, started_at, finished_at,
		        rto_ms, rpo_ms, total, passed, failed, evidence_dir
		 FROM runs WHERE id=?`), id)
	return scanRun(row)
}

// GetSteps loads every step for a run in execution order.
func (s *Store) GetSteps(runID string) ([]Step, error) {
	rows, err := s.db.Query(
		s.sql(`SELECT run_id, step_id, phase, target, status, started_at, duration_ms, exit_code, error, evidence_path
		 FROM steps WHERE run_id=? ORDER BY started_at ASC`), runID)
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

// SetSegments replaces the RTO breakdown stored for a run.
func (s *Store) SetSegments(runID string, segs []Segment) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(s.sql(`DELETE FROM run_segments WHERE run_id=?`), runID); err != nil {
		return fmt.Errorf("clear segments: %w", err)
	}
	for i, seg := range segs {
		if _, err := tx.Exec(
			s.sql(`INSERT INTO run_segments (run_id, seq, name, duration_ms, target_ms) VALUES (?, ?, ?, ?, ?)`),
			runID, i, seg.Name, seg.DurationMs, seg.TargetMs,
		); err != nil {
			return fmt.Errorf("add segment: %w", err)
		}
	}
	return tx.Commit()
}

// GetSegments returns a run's RTO breakdown in order.
func (s *Store) GetSegments(runID string) ([]Segment, error) {
	rows, err := s.db.Query(
		s.sql(`SELECT name, duration_ms, target_ms FROM run_segments WHERE run_id=? ORDER BY seq ASC`), runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Segment
	for rows.Next() {
		var seg Segment
		if err := rows.Scan(&seg.Name, &seg.DurationMs, &seg.TargetMs); err != nil {
			return nil, err
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// SetRunMeta stores the drill metadata and objectives recorded at run time.
func (s *Store) SetRunMeta(runID string, m RunMeta) error {
	assumptions, err := json.Marshal(m.Assumptions)
	if err != nil {
		return err
	}
	compliance, err := json.Marshal(m.Compliance)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		s.sql(`INSERT INTO run_meta (run_id, confidence, assumptions, compliance, rto_objective_ms, rpo_objective_ms)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(run_id) DO UPDATE SET
		   confidence=excluded.confidence, assumptions=excluded.assumptions, compliance=excluded.compliance,
		   rto_objective_ms=excluded.rto_objective_ms, rpo_objective_ms=excluded.rpo_objective_ms`),
		runID, m.Confidence, string(assumptions), string(compliance), m.RTOObjectiveMs, m.RPOObjectiveMs,
	)
	if err != nil {
		return fmt.Errorf("set run meta: %w", err)
	}
	return nil
}

// GetRunMeta loads a run's metadata. A run recorded by an older build has no
// row; that is an empty RunMeta, not an error.
func (s *Store) GetRunMeta(runID string) (RunMeta, error) {
	var m RunMeta
	var assumptions, compliance string
	err := s.db.QueryRow(
		s.sql(`SELECT confidence, assumptions, compliance, rto_objective_ms, rpo_objective_ms FROM run_meta WHERE run_id=?`), runID,
	).Scan(&m.Confidence, &assumptions, &compliance, &m.RTOObjectiveMs, &m.RPOObjectiveMs)
	if errors.Is(err, sql.ErrNoRows) {
		return RunMeta{}, nil
	}
	if err != nil {
		return RunMeta{}, err
	}
	if assumptions != "" && assumptions != "null" {
		_ = json.Unmarshal([]byte(assumptions), &m.Assumptions)
	}
	if compliance != "" && compliance != "null" {
		_ = json.Unmarshal([]byte(compliance), &m.Compliance)
	}
	return m, nil
}

// LatestRun returns the most recent run of a drill, whatever its status.
func (s *Store) LatestRun(drillName string) (Run, bool, error) {
	return s.latestRun(`SELECT id, drill_name, drill_title, status, started_at, finished_at,
	        rto_ms, rpo_ms, total, passed, failed, evidence_dir
	 FROM runs WHERE drill_name=? ORDER BY started_at DESC LIMIT 1`, drillName)
}

// LatestPassedRun returns the most recent passing run of a drill. This is the
// "last verified" stamp a status check is built on.
func (s *Store) LatestPassedRun(drillName string) (Run, bool, error) {
	return s.latestRun(`SELECT id, drill_name, drill_title, status, started_at, finished_at,
	        rto_ms, rpo_ms, total, passed, failed, evidence_dir
	 FROM runs WHERE drill_name=? AND status='passed' ORDER BY started_at DESC LIMIT 1`, drillName)
}

// RunsSince returns a drill's runs started at or after t, newest first. A
// policy gate grades the recent history as a whole, not one hand-picked run.
func (s *Store) RunsSince(drillName string, since time.Time) ([]Run, error) {
	rows, err := s.db.Query(
		s.sql(`SELECT id, drill_name, drill_title, status, started_at, finished_at,
		        rto_ms, rpo_ms, total, passed, failed, evidence_dir
		 FROM runs WHERE drill_name=? AND started_at >= ? ORDER BY started_at DESC`), drillName, ts(since))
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

// LaterPassedRun reports whether a drill passed again after the given time,
// which is what "remediation was re-tested" looks like in the index.
func (s *Store) LaterPassedRun(drillName string, after time.Time) (Run, bool, error) {
	return s.latestRun(`SELECT id, drill_name, drill_title, status, started_at, finished_at,
	        rto_ms, rpo_ms, total, passed, failed, evidence_dir
	 FROM runs WHERE drill_name=? AND status='passed' AND started_at > ? ORDER BY started_at ASC LIMIT 1`, drillName, ts(after))
}

func (s *Store) latestRun(query string, args ...any) (Run, bool, error) {
	row := s.db.QueryRow(s.sql(query), args...)
	r, err := scanRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, false, nil
	}
	if err != nil {
		return Run{}, false, err
	}
	return r, true, nil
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

func contextWithTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}
