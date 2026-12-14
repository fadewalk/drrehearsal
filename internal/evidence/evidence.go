// Package evidence writes the tamper-evident record of what a drill actually
// did.
//
// The premise is uncomfortable but true: "we ran the drill" is a claim, not
// evidence. Every step produces a JSON record with the exact command, the
// exact output, the exit code, the timing and a SHA-256 digest over the
// payload. Records are append-only files on disk; the digest chain makes an
// edited record detectable.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

// Record is one step's immutable account of itself.
type Record struct {
	RunID     string `json:"runId"`
	DrillName string `json:"drillName"`
	StepID    string `json:"stepId"`
	StepName  string `json:"stepName"`
	Phase     string `json:"phase"`
	Target    string `json:"target"`
	Executor  string `json:"executor"`
	Risk      string `json:"risk"`

	Status    string            `json:"status"` // passed | failed | skipped | error
	Command   string            `json:"command,omitempty"`
	Stdout    string            `json:"stdout,omitempty"`
	Stderr    string            `json:"stderr,omitempty"`
	ExitCode  int               `json:"exitCode"`
	Meta      map[string]string `json:"meta,omitempty"`
	Error     string            `json:"error,omitempty"`
	StartedAt time.Time         `json:"startedAt"`
	Duration  time.Duration     `json:"durationNs"`

	// PreviousHash and Hash chain this record to the one before it.
	PreviousHash string `json:"previousHash"`
	Hash         string `json:"hash"`
}

// Writer appends records for one run.
//
// Parallel verify steps append from several goroutines at once. The mutex
// covers both the chain head and the file numbering, so two records can never
// claim the same sequence number or the same predecessor.
type Writer struct {
	runID     string
	drillName string
	dir       string
	lastHash  string
	mu        sync.Mutex
}

// NewWriter prepares an evidence directory for a run.
func NewWriter(root, runID, drillName string) (*Writer, error) {
	dir := filepath.Join(root, runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create evidence dir: %w", err)
	}
	return &Writer{runID: runID, drillName: drillName, dir: dir}, nil
}

// Dir returns the run's evidence directory.
func (w *Writer) Dir() string { return w.dir }

// Append writes one record and returns its path.
func (w *Writer) Append(step spec.Step, target spec.Target, res executor.Result, status string, stepErr error) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	rec := Record{
		RunID:        w.runID,
		DrillName:    w.drillName,
		StepID:       step.ID,
		StepName:     step.Name,
		Phase:        step.Phase,
		Target:       step.Target,
		Executor:     target.Executor,
		Risk:         step.Risk,
		Status:       status,
		Command:      step.Run,
		Stdout:       res.Stdout,
		Stderr:       res.Stderr,
		ExitCode:     res.ExitCode,
		Meta:         res.Meta,
		StartedAt:    time.Now().Add(-res.Duration),
		Duration:     res.Duration,
		PreviousHash: w.lastHash,
	}
	if stepErr != nil {
		rec.Error = stepErr.Error()
	}

	hash, err := digest(rec)
	if err != nil {
		return "", err
	}
	rec.Hash = hash

	path := filepath.Join(w.dir, fmt.Sprintf("%03d-%s.json", countFiles(w.dir), step.ID))
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return "", fmt.Errorf("write evidence: %w", err)
	}
	w.lastHash = hash
	return path, nil
}

// Verify re-hashes every record in a directory and checks the chain.
func Verify(dir string) error {
	entries, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	prev := ""
	for _, path := range entries {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var rec Record
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		if rec.PreviousHash != prev {
			return fmt.Errorf("%s: chain broken, expected previousHash %q got %q", filepath.Base(path), prev, rec.PreviousHash)
		}
		want, err := digest(rec)
		if err != nil {
			return err
		}
		if rec.Hash != want {
			return fmt.Errorf("%s: record modified (hash mismatch)", filepath.Base(path))
		}
		prev = rec.Hash
	}
	return nil
}

// Head summarises a chain: how many records, the last hash, and the drill.
//
// Callers that anchor a chain (signatures, exports) need the tail, because
// Verify alone cannot tell a shortened chain from a complete one.
func Head(dir string) (int, string, string, error) {
	entries, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return 0, "", "", err
	}
	if len(entries) == 0 {
		return 0, "", "", nil
	}
	first, err := readRecord(entries[0])
	if err != nil {
		return 0, "", "", err
	}
	last, err := readRecord(entries[len(entries)-1])
	if err != nil {
		return 0, "", "", err
	}
	return len(entries), last.Hash, first.DrillName, nil
}

func readRecord(path string) (Record, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Record{}, err
	}
	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Record{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return rec, nil
}

// digest hashes the record with its own Hash field cleared.
func digest(rec Record) (string, error) {
	rec.Hash = ""
	raw, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func countFiles(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			n++
		}
	}
	return n
}
