// Package engine executes a drill.
//
// The engine is deliberately small and sequential. It owns the parts that are
// easy to get wrong: timeouts, approval gates, rollback ordering, abort
// handling, and the measurement of RTO and RPO against the stated objectives.
package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/text"

	"github.com/fadewalk/drrehearsal/internal/assert"
	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/store"
)

// Status values for a step or a run.
const (
	StatusPassed   = "passed"
	StatusFailed   = "failed"
	StatusError    = "error"
	StatusSkipped  = "skipped"
	StatusRunning  = "running"
	StatusAborted  = "aborted"
	StatusRollback = "rolled-back"
)

// Options configures one engine.
type Options struct {
	Store        *store.Store
	EvidenceRoot string
	Out          io.Writer
	DryRun       bool
	AutoApprove  bool
}

// Engine runs drills.
type Engine struct {
	opts Options
}

// New builds an engine.
func New(opts Options) *Engine {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	return &Engine{opts: opts}
}

// Outcome is what happened to one step.
type Outcome struct {
	Step      spec.Step
	Target    spec.Target
	Status    string
	Result    executor.Result
	Err       error
	StartedAt time.Time
	Evidence  string
	MeasuredRPO time.Duration
}

// Summary is the result of a run.
type Summary struct {
	RunID        string
	DrillName    string
	DrillTitle   string
	Status       string
	StartedAt    time.Time
	FinishedAt   time.Time
	RTO          time.Duration
	RTOObjective time.Duration
	RPO          time.Duration // negative when not measured
	RPOObjective time.Duration
	Outcomes     []Outcome
	EvidenceDir  string
}

// Passed reports whether the drill met its objectives.
func (s *Summary) Passed() bool {
	if s.Status != StatusPassed {
		return false
	}
	if s.RTOObjective > 0 && s.RTO > s.RTOObjective {
		return false
	}
	if s.RPOObjective > 0 && s.RPO >= 0 && s.RPO > s.RPOObjective {
		return false
	}
	return true
}

// Run executes a drill end to end.
func (e *Engine) Run(ctx context.Context, d *spec.Drill) (*Summary, error) {
	if e.opts.DryRun {
		return e.Plan(d)
	}

	runID := newRunID()
	started := time.Now()

	ev, err := evidence.NewWriter(e.opts.EvidenceRoot, runID, d.Metadata.Name)
	if err != nil {
		return nil, err
	}

	sum := &Summary{
		RunID:        runID,
		DrillName:    d.Metadata.Name,
		DrillTitle:   d.Metadata.Title,
		StartedAt:    started,
		RTOObjective: d.Spec.Objectives.RTO.Std(),
		RPOObjective: d.Spec.Objectives.RPO.Std(),
		RPO:          -1,
		EvidenceDir:  ev.Dir(),
	}

	if e.opts.Store != nil {
		if err := e.opts.Store.CreateRun(store.Run{
			ID: runID, DrillName: d.Metadata.Name, DrillTitle: d.Metadata.Title,
			Status: StatusRunning, StartedAt: started, EvidenceDir: ev.Dir(),
		}); err != nil {
			return nil, err
		}
	}

	fmt.Fprintf(e.opts.Out, "run %s  %s\n", runID, displayTitle(d))
	fmt.Fprintf(e.opts.Out, "evidence  %s\n\n", ev.Dir())

	// Preflight: a gate, not a rehearsal. Nothing has changed yet, so a
	// failure here aborts without rollback.
	for _, s := range d.Spec.Preflight {
		o := e.executeStep(ctx, d, s, ev, runID)
		sum.Outcomes = append(sum.Outcomes, o)
		if o.Status != StatusPassed {
			if s.ContinueOnError {
				continue
			}
			sum.Status = StatusAborted
			return e.finish(sum, d, ev)
		}
	}

	// Body.
	failedAt := -1
	lastAttempted := -1
	aborted := false
	for i, s := range d.Spec.Steps {
		if ctx.Err() != nil {
			aborted = true
			break
		}
		lastAttempted = i
		o := e.executeStep(ctx, d, s, ev, runID)
		sum.Outcomes = append(sum.Outcomes, o)
		if o.Status != StatusPassed && !s.ContinueOnError {
			failedAt = i
			break
		}
	}

	if failedAt >= 0 || aborted {
		sum.Status = StatusFailed
		if aborted {
			sum.Status = StatusAborted
		}
		if d.Spec.Rollback.Strategy == "reverse" && lastAttempted >= 0 {
			e.rollback(d, sum, ev, runID, lastAttempted)
			sum.Status = StatusRollback
			if aborted {
				sum.Status = StatusAborted
			}
		}
	} else {
		sum.Status = StatusPassed
	}

	sum.RTO, sum.RPO = measure(sum)
	return e.finish(sum, d, ev)
}

func (e *Engine) finish(sum *Summary, d *spec.Drill, ev *evidence.Writer) (*Summary, error) {
	sum.FinishedAt = time.Now()

	passed, failed, total := 0, 0, 0
	for _, o := range sum.Outcomes {
		if o.Step.Phase == spec.PhaseRollback {
			continue
		}
		total++
		switch o.Status {
		case StatusPassed:
			passed++
		default:
			failed++
		}
	}

	if e.opts.Store != nil {
		if err := e.opts.Store.FinishRun(store.Run{
			ID: sum.RunID, Status: sum.Status, FinishedAt: sum.FinishedAt,
			RTOMs: sum.RTO.Milliseconds(), RPOMs: rpoMillis(sum.RPO),
			Total: total, Passed: passed, Failed: failed,
		}); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

func (e *Engine) executeStep(parent context.Context, d *spec.Drill, s spec.Step, ev *evidence.Writer, runID string) Outcome {
	return e.executeOn(parent, d, s, d.Spec.Targets[s.Target], ev, runID)
}

// executeOn is executeStep with the target supplied by the caller. Rollback
// uses it to redirect an HTTP undo to the local shell, because reusing the
// original Method/Path/Body would replay the change instead of undoing it.
func (e *Engine) executeOn(parent context.Context, d *spec.Drill, s spec.Step, target spec.Target, ev *evidence.Writer, runID string) Outcome {
	out := Outcome{Step: s, Target: target, StartedAt: time.Now()}

	label := fmt.Sprintf("[%s] %s", s.Phase, s.Name)

	if s.Approval && !executor.AutoApprove(parent) && s.Risk != spec.RiskLow {
		fmt.Fprintf(e.opts.Out, "  %s approval required (%s risk)\n", text.Pad(label, 46), s.Risk)
		ok, err := executor.Confirm("Proceed with: " + s.Name + "?")
		if err != nil {
			out.Status = StatusError
			out.Err = err
			e.record(ev, runID, out)
			return out
		}
		if !ok {
			out.Status = StatusSkipped
			out.Err = fmt.Errorf("declined by operator")
			fmt.Fprintf(e.opts.Out, "  %s skipped (declined)\n", text.Pad(label, 46))
			e.record(ev, runID, out)
			return out
		}
	}

	exec, err := executor.Get(target.Executor)
	if err != nil {
		out.Status = StatusError
		out.Err = err
		e.record(ev, runID, out)
		return out
	}

	timeout := s.Timeout.Std()
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	fmt.Fprintf(e.opts.Out, "  %s running…\n", text.Pad(label, 46))
	res, err := exec.Execute(ctx, target, s)
	out.Result = res

	if err != nil {
		out.Status = StatusError
		out.Err = err
	} else if checkErr := assert.Check(s, res); checkErr != nil {
		out.Status = StatusFailed
		out.Err = checkErr
	} else {
		out.Status = StatusPassed
	}

	if rpo, ok := assert.MeasureRPO(s, res); ok {
		out.MeasuredRPO = time.Duration(rpo * float64(time.Second))
	}

	line := fmt.Sprintf("  %s %s  %s", text.Pad(label, 46), symbol(out.Status), round(res.Duration))
	if out.Err != nil {
		line += "  " + out.Err.Error()
	}
	fmt.Fprintln(e.opts.Out, line)

	e.record(ev, runID, out)
	return out
}

func (e *Engine) record(ev *evidence.Writer, runID string, out Outcome) {
	path, err := ev.Append(out.Step, out.Target, out.Result, out.Status, out.Err)
	if err != nil {
		fmt.Fprintf(e.opts.Out, "  ! evidence write failed: %v\n", err)
	}
	out.Evidence = path
	if e.opts.Store != nil {
		_ = e.opts.Store.AddStep(store.Step{
			RunID: runID, StepID: out.Step.ID, Phase: out.Step.Phase, Target: out.Step.Target,
			Status: out.Status, StartedAt: out.StartedAt,
			DurationMs: out.Result.Duration.Milliseconds(), ExitCode: out.Result.ExitCode,
			Error: errString(out.Err), EvidencePath: path,
		})
	}
}

// rollback unwinds completed steps in reverse order, starting at the last step
// the engine actually attempted. Steps that were never reached are not touched.
// It deliberately ignores approval gates: restoring the previous state must
// never wait on a prompt, and it runs on a fresh context so a cancelled drill
// can still recover.
func (e *Engine) rollback(d *spec.Drill, sum *Summary, ev *evidence.Writer, runID string, last int) {
	fmt.Fprintf(e.opts.Out, "\nrollback (reverse)\n")
	if last < 0 {
		return
	}

	for i := last; i >= 0; i-- {
		s := d.Spec.Steps[i]
		if s.Rollback == "" {
			continue
		}
		target := d.Spec.Targets[s.Target]
		if target.Executor == "manual" {
			fmt.Fprintf(e.opts.Out, "  - undo %s skipped (manual step, nothing to execute)\n", s.Name)
			continue
		}

		rb := s
		rb.Phase = spec.PhaseRollback
		rb.ID = s.ID + ":rollback"
		rb.Name = "undo " + s.Name
		rb.Approval = false
		rb.ContinueOnError = false
		rb.Risk = spec.RiskMedium
		rb.Run = s.Rollback
		rb.Expect = nil
		rb.Measure = nil

		if target.Executor == "http" {
			// An undo for an HTTP step is almost never the same endpoint with
			// an inverted payload, so it is written as a shell command (curl
			// and friends). Keeping the original Method/Path/Body would replay
			// the request that changed production.
			rb.Method = ""
			rb.Path = ""
			rb.Body = ""
			rb.Headers = nil
			target = spec.Target{Executor: "local"}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		o := e.executeOn(ctx, d, rb, target, ev, runID)
		cancel()
		sum.Outcomes = append(sum.Outcomes, o)
		if o.Status != StatusPassed {
			fmt.Fprintf(e.opts.Out, "  ! rollback step %s failed: %v\n", s.ID, o.Err)
		}
	}
}

// Plan prints what a run would do without touching anything.
func (e *Engine) Plan(d *spec.Drill) (*Summary, error) {
	sum := &Summary{
		DrillName:    d.Metadata.Name,
		DrillTitle:   d.Metadata.Title,
		RTOObjective: d.Spec.Objectives.RTO.Std(),
		RPOObjective: d.Spec.Objectives.RPO.Std(),
		RPO:          -1,
		Status:       StatusSkipped,
	}

	fmt.Fprintf(e.opts.Out, "drill     %s\n", displayTitle(d))
	if d.Metadata.Owner != "" {
		fmt.Fprintf(e.opts.Out, "owner     %s\n", d.Metadata.Owner)
	}
	fmt.Fprintf(e.opts.Out, "objectives  RTO %s / RPO %s\n", orDash(sum.RTOObjective), orDash(sum.RPOObjective))
	fmt.Fprintf(e.opts.Out, "rollback  %s\n\n", d.Spec.Rollback.Strategy)

	groups := []struct {
		label string
		steps []spec.Step
	}{
		{"preflight", d.Spec.Preflight},
		{"steps", d.Spec.Steps},
	}
	n := 0
	for _, g := range groups {
		if len(g.steps) == 0 {
			continue
		}
		fmt.Fprintf(e.opts.Out, "%s\n", g.label)
		for _, s := range g.steps {
			n++
			target := d.Spec.Targets[s.Target]
			addr := targetAddress(target)
			flags := ""
			if s.Risk == spec.RiskHigh {
				flags += " [high-risk]"
			}
			if s.Approval {
				flags += " [approval]"
			}
			fmt.Fprintf(e.opts.Out, "  %s %s %s %s %s%s\n",
				text.Pad(fmt.Sprintf("%2d.", n), 5),
				text.Pad(text.Truncate(s.ID, 28), 28),
				text.Pad(s.Phase, 10),
				text.Pad(text.Truncate(addr, 18), 18),
				commandPreview(stepCommand(s), 64), flags)
		}
		fmt.Fprintln(e.opts.Out)
	}
	fmt.Fprintf(e.opts.Out, "nothing was executed (plan mode)\n")
	return sum, nil
}

// measure derives RTO and RPO from the recorded outcomes.
//
// RTO is wall clock from the first switch action to the first passing verify.
// That is the number an operator actually promises, not the sum of step times.
func measure(sum *Summary) (rto, rpo time.Duration) {
	var switchStart, recovered time.Time
	rpo = -1

	for _, o := range sum.Outcomes {
		if o.Step.Phase == spec.PhaseRollback {
			continue
		}
		if o.Step.Phase == spec.PhaseSwitch && switchStart.IsZero() {
			switchStart = o.StartedAt
		}
		if o.Step.Phase == spec.PhaseVerify && o.Status == StatusPassed && recovered.IsZero() {
			recovered = o.StartedAt.Add(o.Result.Duration)
		}
		if o.MeasuredRPO > rpo {
			rpo = o.MeasuredRPO
		}
	}
	if !switchStart.IsZero() && !recovered.IsZero() && recovered.After(switchStart) {
		rto = recovered.Sub(switchStart)
	}
	return rto, rpo
}

func newRunID() string {
	buf := make([]byte, 2)
	_, _ = rand.Read(buf)
	return time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(buf)
}

func displayTitle(d *spec.Drill) string {
	if d.Metadata.Title != "" {
		return fmt.Sprintf("%s (%s)", d.Metadata.Name, d.Metadata.Title)
	}
	return d.Metadata.Name
}

func stepCommand(s spec.Step) string {
	if s.Run != "" {
		return s.Run
	}
	return s.Method + " " + s.Path
}

func targetAddress(t spec.Target) string {
	switch t.Executor {
	case "ssh":
		return t.Host
	case "http":
		return t.BaseURL
	case "sql":
		return t.Driver
	default:
		return t.Executor
	}
}

func symbol(status string) string {
	switch status {
	case StatusPassed:
		return "✓"
	case StatusFailed:
		return "✗"
	case StatusError:
		return "!"
	case StatusSkipped:
		return "-"
	default:
		return "·"
	}
}

func round(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return d.Round(100 * time.Millisecond).String()
}

func orDash(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	return d.String()
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// commandPreview shortens a command for plan output so a long shell one-liner
// does not wrap the terminal.
func commandPreview(s string, max int) string {
	compact := strings.Join(strings.Fields(s), " ")
	if len(compact) <= max {
		return compact
	}
	return compact[:max-1] + "…"
}

func rpoMillis(d time.Duration) int64 {
	if d < 0 {
		return -1
	}
	return d.Milliseconds()
}
