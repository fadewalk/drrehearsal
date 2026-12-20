// Package engine executes a drill.
//
// The engine is deliberately small and sequential. It owns the parts that are
// easy to get wrong: timeouts, approval gates, rollback ordering, abort
// handling, and the measurement of RTO and RPO against the stated objectives.
package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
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
	// MaxParallel caps how many independent verify steps may run at once.
	// Zero means 4: enough to overlap a handful of probes without turning
	// a drill into a load test against production.
	MaxParallel int
	// Approve collects one approval for an approval gate. Nil falls back to a
	// terminal yes/no prompt and the name "operator".
	Approve Approver
	// GuardOverrides lists guard ids that may fail without stopping the drill.
	// An override is always recorded in the guard's evidence record, because a
	// deliberate exception that leaves no trace is just an accident later.
	GuardOverrides []string
}

// Approver asks one person to sign off. index and total are 1-based, so a
// caller can prompt "2 of 3". The returned Approval carries the time and key
// fingerprint when the sign-off came from a signed ticket rather than a prompt.
type Approver func(s spec.Step, index, total int) (Approval, bool, error)

// Engine runs drills.
type Engine struct {
	opts Options
	// guards is the override set, built once so a parallel batch cannot race
	// on the Options slice.
	guards map[string]bool
	// mu serialises evidence and store writes when verify steps run in
	// parallel. The evidence writer has its own lock; this one also keeps
	// the run index consistent.
	mu sync.Mutex
}

// New builds an engine.
func New(opts Options) *Engine {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	g := &Engine{opts: opts, guards: map[string]bool{}}
	for _, id := range opts.GuardOverrides {
		if id = strings.TrimSpace(id); id != "" {
			g.guards[id] = true
		}
	}
	return g
}

// Outcome is what happened to one step.
type Outcome struct {
	Step       spec.Step
	Target     spec.Target
	Status     string
	Result     executor.Result
	Err        error
	StartedAt  time.Time
	FinishedAt time.Time
	// ApprovalWait is how long the step sat waiting for a sign-off before the
	// executor was allowed to touch anything. It is part of RTO (the clock
	// does not stop while a human decides) and separated out in the report.
	ApprovalWait time.Duration
	Evidence     string
	MeasuredRPO  time.Duration
	// Attempts is how many times the step ran. 1 for the common case.
	Attempts int
	// Approvals records who signed off before the step ran.
	Approvals []Approval
	// Notes are extra evidence meta attached by the engine (guard ids,
	// overrides). They land in the record's meta map, not on stdout.
	Notes map[string]string
}

// Approval is one person's sign-off on a gate.
type Approval struct {
	By          string
	At          time.Time
	Fingerprint string // set when the approval was a signed ticket
	Via         string // "terminal" or "ticket"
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
	// Notifications records what was posted where, so "the team was told"
	// is a fact in the report rather than a hope.
	Notifications []NotificationResult
	// Segments is the RTO breakdown: prepare, authorize, switch, verify.
	Segments []Segment
	// Drill-level metadata carried into the report and stored with the run.
	Confidence  string
	Assumptions []string
	Compliance  []spec.Compliance
}

// Segment is one measured phase of the RTO clock. The four segments add up to
// the measured RTO, so a report can show where the minutes actually went.
type Segment struct {
	Name     string
	Duration time.Duration
	Target   time.Duration
}

// NotificationResult is one webhook delivery attempt.
type NotificationResult struct {
	Name       string
	Target     string
	Status     string // delivered | failed | skipped
	HTTPStatus int
	Error      string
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
		Confidence:   d.Metadata.Confidence,
		Assumptions:  d.Metadata.Assumptions,
		Compliance:   d.Metadata.Compliance,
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
	guardBlocked := false
	for i := 0; i < len(d.Spec.Steps); {
		if ctx.Err() != nil {
			aborted = true
			break
		}

		// A guard is an invariant that must still hold before the next change.
		// It runs before every switch step; a failure refuses that change.
		if len(d.Spec.Guards) > 0 && d.Spec.Steps[i].Phase == spec.PhaseSwitch {
			outs, ok := e.checkGuards(ctx, d, ev, runID)
			sum.Outcomes = append(sum.Outcomes, outs...)
			if !ok {
				guardBlocked = true
				break
			}
		}

		// Consecutive verify steps marked parallel form one batch. Switch
		// steps are never batched: each one creates the precondition for
		// the next, so their order is the drill.
		if isParallelVerify(d.Spec.Steps[i]) {
			j := i
			for j < len(d.Spec.Steps) && isParallelVerify(d.Spec.Steps[j]) {
				j++
			}
			batch := d.Spec.Steps[i:j]
			lastAttempted = j - 1

			bad := -1
			for k, o := range e.runBatch(ctx, d, batch, ev, runID) {
				sum.Outcomes = append(sum.Outcomes, o)
				if o.Status != StatusPassed && !batch[k].ContinueOnError && bad < 0 {
					bad = k
				}
			}
			if bad >= 0 {
				failedAt = i + bad
				break
			}
			i = j
			continue
		}

		lastAttempted = i
		o := e.executeStep(ctx, d, d.Spec.Steps[i], ev, runID)
		sum.Outcomes = append(sum.Outcomes, o)
		if o.Status != StatusPassed && !d.Spec.Steps[i].ContinueOnError {
			failedAt = i
			break
		}
		i++
	}

	if failedAt >= 0 || aborted || guardBlocked {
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
	sum.Segments = segments(sum, d)
	return e.finish(sum, d, ev)
}

func (e *Engine) finish(sum *Summary, d *spec.Drill, ev *evidence.Writer) (*Summary, error) {
	sum.FinishedAt = time.Now()

	passed, failed, total := 0, 0, 0
	for _, o := range sum.Outcomes {
		if o.Step.Phase == spec.PhaseRollback || o.Step.Phase == spec.PhaseGuard {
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
		segs := make([]store.Segment, 0, len(sum.Segments))
		for _, s := range sum.Segments {
			segs = append(segs, store.Segment{Name: s.Name, DurationMs: s.Duration.Milliseconds(), TargetMs: s.Target.Milliseconds()})
		}
		if err := e.opts.Store.SetSegments(sum.RunID, segs); err != nil {
			return sum, err
		}
		meta := store.RunMeta{
			Confidence:     d.Metadata.Confidence,
			Assumptions:    d.Metadata.Assumptions,
			RTOObjectiveMs: sum.RTOObjective.Milliseconds(),
			RPOObjectiveMs: sum.RPOObjective.Milliseconds(),
		}
		for _, c := range d.Metadata.Compliance {
			meta.Compliance = append(meta.Compliance, store.Compliance{Framework: c.Framework, Level: c.Level})
		}
		if err := e.opts.Store.SetRunMeta(sum.RunID, meta); err != nil {
			return sum, err
		}
	}

	e.notify(d, sum, ev, passed, failed, total)
	return sum, nil
}

func (e *Engine) executeStep(parent context.Context, d *spec.Drill, s spec.Step, ev *evidence.Writer, runID string) Outcome {
	return e.executeOn(parent, d, s, d.Spec.Targets[s.Target], ev, runID, e.opts.Out)
}

func isParallelVerify(s spec.Step) bool {
	return s.Phase == spec.PhaseVerify && s.Parallel
}

// runBatch executes a group of independent verify steps concurrently and
// returns their outcomes in declaration order, so the report reads the same
// whether the batch ran in parallel or not.
func (e *Engine) runBatch(parent context.Context, d *spec.Drill, batch []spec.Step, ev *evidence.Writer, runID string) []Outcome {
	limit := e.opts.MaxParallel
	if limit <= 0 {
		limit = 4
	}
	if limit > len(batch) {
		limit = len(batch)
	}

	fmt.Fprintf(e.opts.Out, "  parallel  %d verify steps, at most %d at a time\n", len(batch), limit)

	outcomes := make([]Outcome, len(batch))
	buffers := make([]bytes.Buffer, len(batch))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup

	for i := range batch {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			outcomes[i] = e.executeOn(parent, d, batch[i], d.Spec.Targets[batch[i].Target], ev, runID, &buffers[i])
		}(i)
	}
	wg.Wait()

	// Interleaved progress lines from four goroutines are unreadable, so
	// each step writes into its own buffer and the batch prints in order.
	for i := range buffers {
		fmt.Fprint(e.opts.Out, buffers[i].String())
	}
	return outcomes
}

// checkGuards evaluates every safety invariant. Each guard is a read-only
// probe recorded like a step under phase "guard". A failed guard stops the
// drill before the next change unless its id was explicitly overridden; the
// failed record stays in the chain either way.
func (e *Engine) checkGuards(ctx context.Context, d *spec.Drill, ev *evidence.Writer, runID string) ([]Outcome, bool) {
	var outs []Outcome
	for _, g := range d.Spec.Guards {
		name := "guard: " + g.ID
		if g.Description != "" {
			name = "guard: " + g.Description
		}
		run := g.Run
		// A pure observability gate has no probe of its own: the assertion is
		// the whole check, so the probe is a no-op that always succeeds.
		if run == "" && g.Method == "" {
			run = "true"
		}
		s := spec.Step{
			ID:      "guard:" + g.ID,
			Name:    name,
			Phase:   spec.PhaseGuard,
			Target:  g.Target,
			Risk:    spec.RiskLow,
			Run:     run,
			Method:  g.Method,
			Path:    g.Path,
			Body:    g.Body,
			Headers: g.Headers,
			Expect:  g.Expect,
			Timeout: g.Timeout,
		}
		o := e.executeOn(ctx, d, s, d.Spec.Targets[g.Target], ev, runID, e.opts.Out)
		outs = append(outs, o)
		if o.Status != StatusPassed {
			if e.guards[g.ID] {
				fmt.Fprintf(e.opts.Out, "  ! guard %s failed; continuing on --override-guard\n", g.ID)
				continue
			}
			fmt.Fprintf(e.opts.Out, "  ! guard %s failed; refusing the next switch step\n", g.ID)
			return outs, false
		}
	}
	return outs, true
}

// executeOn is executeStep with the target supplied by the caller. Rollback
// uses it to redirect an HTTP undo to the local shell, because reusing the
// original Method/Path/Body would replay the change instead of undoing it.
func (e *Engine) executeOn(parent context.Context, d *spec.Drill, s spec.Step, target spec.Target, ev *evidence.Writer, runID string, out io.Writer) (outcome Outcome) {
	outcome = Outcome{Step: s, Target: target, StartedAt: time.Now()}
	defer func() { outcome.FinishedAt = time.Now() }()
	if s.Phase == spec.PhaseGuard {
		id := strings.TrimPrefix(s.ID, "guard:")
		outcome.Notes = map[string]string{"guard": id}
		if e.guards[id] {
			outcome.Notes["overridden"] = "true"
		}
	}

	label := fmt.Sprintf("[%s] %s", s.Phase, s.Name)

	if s.Approval && !executor.AutoApprove(parent) && s.Risk != spec.RiskLow {
		required := s.RequiredApprovals
		if required < 1 {
			required = 1
		}
		approvalStart := time.Now()
		fmt.Fprintf(out, "  %s approval required (%s risk, %d %s)\n",
			text.Pad(label, 46), s.Risk, required, plural(required, "person", "people"))
		seen := map[string]bool{}
		seenKey := map[string]bool{}
		for i := 1; i <= required; i++ {
			a, ok, err := e.approve(s, i, required)
			if err != nil {
				outcome.ApprovalWait = time.Since(approvalStart)
				outcome.Status = StatusError
				outcome.Err = err
				e.record(ev, runID, outcome)
				return outcome
			}
			if !ok {
				outcome.ApprovalWait = time.Since(approvalStart)
				outcome.Status = StatusSkipped
				outcome.Err = errors.New("declined by operator")
				fmt.Fprintf(out, "  %s skipped (declined)\n", text.Pad(label, 46))
				e.record(ev, runID, outcome)
				return outcome
			}
			if a.By == "" {
				a.By = "operator"
			}
			if a.At.IsZero() {
				a.At = time.Now()
			}
			if a.Via == "" {
				a.Via = "terminal"
			}
			if seen[a.By] {
				// Two entries from one person is one approval wearing a
				// disguise; recording it as two would falsify the record.
				outcome.ApprovalWait = time.Since(approvalStart)
				outcome.Status = StatusError
				outcome.Err = fmt.Errorf("approval %d/%d: %q already approved this step; approvers must be distinct", i, required, a.By)
				e.record(ev, runID, outcome)
				return outcome
			}
			if a.Fingerprint != "" && seenKey[a.Fingerprint] {
				outcome.ApprovalWait = time.Since(approvalStart)
				outcome.Status = StatusError
				outcome.Err = fmt.Errorf("approval %d/%d: key %s already signed this step; approvers must be distinct", i, required, a.Fingerprint)
				e.record(ev, runID, outcome)
				return outcome
			}
			seen[a.By] = true
			if a.Fingerprint != "" {
				seenKey[a.Fingerprint] = true
			}
			outcome.Approvals = append(outcome.Approvals, a)
			fmt.Fprintf(out, "  %s approved by %s (%d/%d)\n", text.Pad(label, 46), a.By, i, required)
		}
		outcome.ApprovalWait = time.Since(approvalStart)
	}

	exec, err := executor.Get(target.Executor)
	if err != nil {
		outcome.Status = StatusError
		outcome.Err = err
		e.record(ev, runID, outcome)
		return outcome
	}

	timeout := s.Timeout.Std()
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}

	waitFor := s.WaitFor.Std()
	attempts := s.Retries + 1
	if attempts < 1 {
		attempts = 1
	}
	delay := s.RetryDelay.Std()
	if delay <= 0 {
		if waitFor > 0 {
			delay = 5 * time.Second
		} else {
			delay = 3 * time.Second
		}
	}
	var waitDeadline time.Time
	if waitFor > 0 {
		waitDeadline = time.Now().Add(waitFor)
	}

	fmt.Fprintf(out, "  %s running…\n", text.Pad(label, 46))

	var total time.Duration
	status := StatusError
	var stepErr error

	// retries is a fixed budget of attempts; waitFor is a time window that
	// keeps polling until the assertion holds. The body is the same, the
	// exit condition is not.
loop:
	for attempt := 1; ; attempt++ {
		outcome.Attempts = attempt

		// Each attempt gets its own timeout. Sharing one deadline across
		// retries would make the last attempt inherit whatever the first
		// attempt wasted, which is not what "three tries of 30s" means.
		ctx, cancel := context.WithTimeout(parent, timeout)
		r, execErr := exec.Execute(ctx, target, s)
		cancel()

		total += r.Duration
		r.Duration = total
		outcome.Result = r

		switch {
		case execErr != nil:
			status, stepErr = StatusError, execErr
		default:
			if perr := e.collectPrometheus(parent, s, &r); perr != nil {
				status, stepErr = StatusFailed, perr
			} else if checkErr := assert.Check(s, r); checkErr != nil {
				status, stepErr = StatusFailed, checkErr
			} else {
				status, stepErr = StatusPassed, nil
			}
		}

		if status == StatusPassed {
			break
		}

		if waitFor > 0 {
			if !time.Now().Before(waitDeadline) {
				break
			}
			remaining := time.Until(waitDeadline)
			pause := delay
			if pause > remaining {
				pause = remaining
			}
			fmt.Fprintf(out, "  %s still not ready (%s), next check in %s\n",
				text.Pad(label, 46), brief(stepErr), round(pause))
			select {
			case <-parent.Done():
				stepErr = fmt.Errorf("wait cancelled: %w", parent.Err())
				status = StatusAborted
				break loop
			case <-time.After(pause):
			}
			continue
		}

		if attempt >= attempts {
			break
		}

		fmt.Fprintf(out, "  %s attempt %d/%d failed (%s), retrying in %s\n",
			text.Pad(label, 46), attempt, attempts, brief(stepErr), delay)

		select {
		case <-parent.Done():
			stepErr = fmt.Errorf("retry cancelled: %w", parent.Err())
			status = StatusAborted
			break loop
		case <-time.After(delay):
		}
	}

	outcome.Status = status
	outcome.Err = stepErr

	if rpo, ok := assert.MeasureRPO(s, outcome.Result); ok {
		outcome.MeasuredRPO = time.Duration(rpo * float64(time.Second))
	}

	line := fmt.Sprintf("  %s %s  %s", text.Pad(label, 46), symbol(outcome.Status), round(outcome.Result.Duration))
	if outcome.Attempts > 1 {
		line += fmt.Sprintf("  after %d attempts", outcome.Attempts)
	}
	if outcome.Err != nil {
		line += "  " + outcome.Err.Error()
	}
	fmt.Fprintln(out, line)

	e.record(ev, runID, outcome)
	return outcome
}

// approve collects one sign-off, falling back to the terminal when the caller
// did not supply an Approver.
func (e *Engine) approve(s spec.Step, i, n int) (Approval, bool, error) {
	if e.opts.Approve != nil {
		return e.opts.Approve(s, i, n)
	}
	ok, err := executor.Confirm(fmt.Sprintf("Approval %d/%d for %q", i, n, s.Name))
	return Approval{By: "operator", At: time.Now(), Via: "terminal"}, ok, err
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// brief keeps a retry line readable: the first line of the error, truncated.
func brief(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if len(msg) > 96 {
		msg = msg[:95] + "…"
	}
	return msg
}

func (e *Engine) record(ev *evidence.Writer, runID string, out Outcome) {
	res := out.Result
	if len(out.Approvals) > 0 || out.Attempts > 1 || len(out.Notes) > 0 {
		meta := make(map[string]string, len(res.Meta)+2*len(out.Approvals)+2+len(out.Notes))
		for k, v := range res.Meta {
			meta[k] = v
		}
		for k, v := range out.Notes {
			meta[k] = v
		}
		// A polled step that only passed on attempt 12 should say so in the
		// evidence, not just in terminal scrollback.
		if out.Attempts > 1 {
			meta["attempts"] = fmt.Sprintf("%d", out.Attempts)
		}
		if len(out.Approvals) > 0 {
			meta["approvals"] = fmt.Sprintf("%d", len(out.Approvals))
			for i, a := range out.Approvals {
				meta[fmt.Sprintf("approval.%d.by", i+1)] = a.By
				meta[fmt.Sprintf("approval.%d.at", i+1)] = a.At.UTC().Format(time.RFC3339)
				if a.Fingerprint != "" {
					meta[fmt.Sprintf("approval.%d.key", i+1)] = a.Fingerprint
				}
				if a.Via != "" {
					meta[fmt.Sprintf("approval.%d.via", i+1)] = a.Via
				}
			}
		}
		res.Meta = meta
	}
	path := ""
	if ev != nil {
		var err error
		path, err = ev.Append(out.Step, out.Target, res, out.Status, out.Err)
		if err != nil {
			fmt.Fprintf(e.opts.Out, "  ! evidence write failed: %v\n", err)
		}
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
		o := e.executeOn(ctx, d, rb, target, ev, runID, e.opts.Out)
		cancel()
		sum.Outcomes = append(sum.Outcomes, o)
		if o.Status != StatusPassed {
			fmt.Fprintf(e.opts.Out, "  ! rollback step %s failed: %v\n", s.ID, o.Err)
		}
	}
}

// Preflight runs only the drill's preflight steps. Preflight is a read-only
// gate by contract, so this is the "has the environment drifted" check: it
// writes no evidence, no run record, and touches nothing in spec.steps.
func (e *Engine) Preflight(ctx context.Context, d *spec.Drill) ([]Outcome, bool) {
	var outs []Outcome
	for _, s := range d.Spec.Preflight {
		if ctx.Err() != nil {
			return outs, false
		}
		o := e.executeOn(ctx, d, s, d.Spec.Targets[s.Target], nil, "", e.opts.Out)
		outs = append(outs, o)
		if o.Status != StatusPassed && !s.ContinueOnError {
			return outs, false
		}
	}
	return outs, true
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
	if d.Metadata.DrillLevel != "" {
		fmt.Fprintf(e.opts.Out, "level     %s (%s)\n", d.Metadata.DrillLevel, spec.LevelName(d.Metadata.DrillLevel))
	}
	fmt.Fprintf(e.opts.Out, "objectives  RTO %s / RPO %s\n", orDash(sum.RTOObjective), orDash(sum.RPOObjective))
	fmt.Fprintf(e.opts.Out, "rollback  %s\n\n", d.Spec.Rollback.Strategy)

	if len(d.Spec.Guards) > 0 {
		fmt.Fprintf(e.opts.Out, "guards (%d, checked before every switch step)\n", len(d.Spec.Guards))
		for _, g := range d.Spec.Guards {
			cmd := g.Run
			if cmd == "" {
				cmd = strings.TrimSpace(g.Method + " " + g.Path)
			}
			if cmd == "" && g.Expect != nil && g.Expect.Prometheus != nil {
				cmd = "prometheus: " + g.Expect.Prometheus.Query
			}
			fmt.Fprintf(e.opts.Out, "  %s %s %s\n",
				text.Pad(text.Truncate(g.ID, 22), 22),
				text.Pad(text.Truncate(targetAddress(d.Spec.Targets[g.Target]), 18), 18),
				commandPreview(cmd, 64))
		}
		fmt.Fprintln(e.opts.Out)
	}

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
// It uses the step's wall-clock finish, so time spent polling in waitFor
// counts: a verify that took ninety seconds to converge took ninety seconds.
func measure(sum *Summary) (rto, rpo time.Duration) {
	var switchStart, recovered time.Time
	rpo = -1

	for _, o := range sum.Outcomes {
		if o.Step.Phase == spec.PhaseRollback || o.Step.Phase == spec.PhaseGuard {
			continue
		}
		if o.Step.Phase == spec.PhaseSwitch && switchStart.IsZero() {
			switchStart = o.StartedAt
		}
		if o.Step.Phase == spec.PhaseVerify && o.Status == StatusPassed && recovered.IsZero() {
			recovered = o.FinishedAt
			if recovered.IsZero() {
				recovered = o.StartedAt.Add(o.Result.Duration)
			}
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

// segments splits the measured RTO into four phases that add up to it:
//
//	prepare    run start → first switch step (preflight, gates)
//	authorize  waiting for human sign-off inside the RTO window
//	switch     the switching work itself
//	verify     from the last switch finishing to the first passing verify
//
// Targets come from objectives.rtoSegments; missing keys have no target.
func segments(sum *Summary, d *spec.Drill) []Segment {
	var firstSwitch, lastSwitchEnd, recovered time.Time
	for _, o := range sum.Outcomes {
		switch o.Step.Phase {
		case spec.PhaseSwitch:
			if firstSwitch.IsZero() || o.StartedAt.Before(firstSwitch) {
				firstSwitch = o.StartedAt
			}
			end := o.FinishedAt
			if end.IsZero() {
				end = o.StartedAt.Add(o.Result.Duration)
			}
			if end.After(lastSwitchEnd) {
				lastSwitchEnd = end
			}
		case spec.PhaseVerify:
			if o.Status == StatusPassed && recovered.IsZero() {
				recovered = o.FinishedAt
				if recovered.IsZero() {
					recovered = o.StartedAt.Add(o.Result.Duration)
				}
			}
		}
	}
	if firstSwitch.IsZero() || recovered.IsZero() || !recovered.After(firstSwitch) {
		return nil
	}

	var authorize time.Duration
	for _, o := range sum.Outcomes {
		if o.Step.Phase == spec.PhaseRollback || o.Step.Phase == spec.PhaseGuard {
			continue
		}
		if o.ApprovalWait > 0 && !o.StartedAt.Before(firstSwitch) && !o.StartedAt.After(recovered) {
			authorize += o.ApprovalWait
		}
	}
	prepare := firstSwitch.Sub(sum.StartedAt)
	if prepare < 0 {
		prepare = 0
	}
	total := recovered.Sub(firstSwitch)
	var verify time.Duration
	if !lastSwitchEnd.IsZero() && lastSwitchEnd.After(firstSwitch) && recovered.After(lastSwitchEnd) {
		verify = recovered.Sub(lastSwitchEnd)
	}
	switchDur := total - authorize - verify
	if switchDur < 0 {
		switchDur = 0
	}

	target := func(name string) time.Duration {
		if d.Spec.Objectives.RTOSegments == nil {
			return 0
		}
		return d.Spec.Objectives.RTOSegments[name].Std()
	}
	return []Segment{
		{Name: spec.SegmentPrepare, Duration: prepare, Target: target(spec.SegmentPrepare)},
		{Name: spec.SegmentAuthorize, Duration: authorize, Target: target(spec.SegmentAuthorize)},
		{Name: spec.SegmentSwitch, Duration: switchDur, Target: target(spec.SegmentSwitch)},
		{Name: spec.SegmentVerify, Duration: verify, Target: target(spec.SegmentVerify)},
	}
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
