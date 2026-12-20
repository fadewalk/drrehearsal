// Package policy turns drill history into a readiness verdict for pipelines.
//
// A drill file says what a rehearsal should prove. A policy says how much
// evidence a gate needs before it trusts the system: a passing run inside a
// window, the latest run clean, RTO inside the objective, signed evidence,
// verify steps present, guards in place. CI can then fail a deploy when the
// last real rehearsal is too old, too weak or unsigned.
package policy

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/store"
)

// APIVersion and Kind identify a policy document.
const (
	APIVersion = "drrehearsal.dev/v1alpha1"
	Kind       = "Policy"
)

// Policy is a gate definition. Rules are deliberately a flat list of named
// assertions rather than an expression language: every rule maps to one line
// in the verdict, so a failed gate explains itself in CI logs without a
// separate interpreter to trust.
type Policy struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Rules      Rules    `yaml:"rules" json:"rules"`
}

// Metadata names the policy.
type Metadata struct {
	Name string `yaml:"name" json:"name"`
}

// Rules is the body of a policy. Zero values pick the defaults documented on
// each field; pointer bools exist so "not written" differs from "false".
type Rules struct {
	// Window bounds how far back a run may count as evidence (e.g. 30d, 2w).
	// Default 30d.
	Window string `yaml:"window" json:"window"`
	// MinPassed is how many passing runs the window must contain. Default 1.
	MinPassed int `yaml:"minPassed" json:"minPassed"`
	// LatestMustPass requires the most recent run in the window to be passing.
	// Default true.
	LatestMustPass *bool `yaml:"latestMustPass" json:"latestMustPass"`
	// MustMeetObjective requires the latest passing run's RTO to be within the
	// drill's spec.objectives.rto. When the drill sets no RTO, the rule is
	// skipped and says so. Default true.
	MustMeetObjective *bool `yaml:"mustMeetObjective" json:"mustMeetObjective"`
	// MaxRTO is an optional absolute cap independent of the drill objective.
	MaxRTO string `yaml:"maxRTO,omitempty" json:"maxRTO,omitempty"`
	// RequireVerify requires the latest passing run to contain at least one
	// passing verify step. Default true: a switch nobody verified proves
	// nothing.
	RequireVerify *bool `yaml:"requireVerify" json:"requireVerify"`
	// RequireSigned requires the latest passing run's evidence directory to
	// carry a signature that checks against the chain. Default false.
	RequireSigned bool `yaml:"requireSigned" json:"requireSigned"`
	// RequireGuards requires the drill to define at least one guard. Default
	// false.
	RequireGuards bool `yaml:"requireGuards" json:"requireGuards"`
}

// Default returns the policy used when no file is given: a passing run inside
// 30 days, the latest run clean, RTO inside the drill objective, a passing
// verify step present.
func Default() Policy {
	return Policy{
		APIVersion: APIVersion,
		Kind:       Kind,
		Metadata:   Metadata{Name: "default"},
		Rules:      Rules{Window: "30d"},
	}
}

// Load reads and validates a policy document from disk.
func Load(path string) (Policy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Policy{}, fmt.Errorf("read policy: %w", err)
	}
	return Parse(raw)
}

// Parse decodes and validates a YAML policy document.
func Parse(raw []byte) (Policy, error) {
	var p Policy
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true) // a typo in a rule name must not turn a gate off
	if err := dec.Decode(&p); err != nil {
		return Policy{}, fmt.Errorf("parse policy: %w", err)
	}
	if err := p.Validate(); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// Validate checks the parts of a policy the YAML decoder cannot.
func (p *Policy) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if p.APIVersion != APIVersion {
		add("apiVersion must be %q, got %q", APIVersion, p.APIVersion)
	}
	if p.Kind != Kind {
		add("kind must be %q, got %q", Kind, p.Kind)
	}
	if strings.TrimSpace(p.Metadata.Name) == "" {
		p.Metadata.Name = "policy"
	}
	if strings.TrimSpace(p.Rules.Window) != "" {
		if d, err := parseSpan(p.Rules.Window); err != nil {
			add("rules.window: %v", err)
		} else if d <= 0 {
			add("rules.window must be positive")
		}
	}
	if p.Rules.MinPassed < 0 {
		add("rules.minPassed cannot be negative")
	}
	if p.Rules.MaxRTO != "" {
		d, err := parseSpan(p.Rules.MaxRTO)
		if err != nil {
			add("rules.maxRTO: %v", err)
		} else if d <= 0 {
			add("rules.maxRTO must be positive")
		}
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// ValidationError lists every problem in a policy document at once.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	if len(e.Problems) == 1 {
		return e.Problems[0]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d problems found:", len(e.Problems))
	for _, p := range e.Problems {
		b.WriteString("\n  - ")
		b.WriteString(p)
	}
	return b.String()
}

// Finding is one rule's verdict. Rule names are stable keys so a pipeline
// can tell "not fresh" apart from "unsigned".
type Finding struct {
	Rule   string `json:"rule"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Result is the full gate verdict.
type Result struct {
	Policy         string    `json:"policy"`
	Drill          string    `json:"drill"`
	Window         string    `json:"window"`
	Since          time.Time `json:"since"`
	EvaluatedAt    time.Time `json:"evaluatedAt"`
	RunsInWindow   int       `json:"runsInWindow"`
	PassedInWindow int       `json:"passedInWindow"`
	EvidenceRun    string    `json:"evidenceRun,omitempty"`
	Findings       []Finding `json:"findings"`
}

// OK reports whether every rule passed.
func (r Result) OK() bool {
	for _, f := range r.Findings {
		if !f.OK {
			return false
		}
	}
	return true
}

// Failed returns the failing findings.
func (r Result) Failed() []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if !f.OK {
			out = append(out, f)
		}
	}
	return out
}

// Evaluate grades the recent history of drill d against p as of now.
//
// It reads only the run index and the evidence directories it is pointed at;
// it executes nothing.
func Evaluate(st *store.Store, d *spec.Drill, p Policy, now time.Time) (Result, error) {
	rules := p.Rules
	win, err := parseSpan(rules.Window)
	if err != nil {
		return Result{}, fmt.Errorf("policy window: %w", err)
	}
	if strings.TrimSpace(rules.Window) == "" {
		win = 30 * 24 * time.Hour
	}
	name := p.Metadata.Name
	if name == "" {
		name = "policy"
	}
	res := Result{
		Policy:      name,
		Drill:       d.Metadata.Name,
		Window:      spanLabel(win, rules.Window),
		Since:       now.Add(-win),
		EvaluatedAt: now,
	}

	runs, err := st.RunsSince(d.Metadata.Name, res.Since)
	if err != nil {
		return res, err
	}
	res.RunsInWindow = len(runs)
	var passed []store.Run
	for _, r := range runs {
		if r.Status == "passed" {
			passed = append(passed, r)
		}
	}
	res.PassedInWindow = len(passed)

	var evidence *store.Run
	if len(passed) > 0 {
		evidence = &passed[0]
		res.EvidenceRun = evidence.ID
	}
	add := func(rule string, ok bool, format string, args ...any) {
		res.Findings = append(res.Findings, Finding{Rule: rule, OK: ok, Detail: fmt.Sprintf(format, args...)})
	}

	// minPassed — the window has enough passing runs.
	minPassed := rules.MinPassed
	if minPassed == 0 {
		minPassed = 1
	}
	if len(passed) >= minPassed {
		switch {
		case evidence == nil:
			add("minPassed", true, "no passing run required")
		default:
			add("minPassed", true, "%d passing %s in window, latest %s (%s)",
				len(passed), plural(len(passed), "run", "runs"), evidence.ID, stamp(evidence.StartedAt))
		}
	} else {
		add("minPassed", false, "%d passing %s in window, need %d",
			len(passed), plural(len(passed), "run", "runs"), minPassed)
	}

	// latestMustPass — no regression since the good run.
	if boolOr(rules.LatestMustPass, true) {
		switch {
		case len(runs) == 0:
			add("latestMustPass", false, "no run in window to grade")
		case runs[0].Status != "passed":
			add("latestMustPass", false, "latest run %s ended %s (%s)",
				runs[0].ID, runs[0].Status, stamp(runs[0].StartedAt))
		default:
			add("latestMustPass", true, "latest run %s passed (%s)", runs[0].ID, stamp(runs[0].StartedAt))
		}
	}

	// mustMeetObjective — the passing run's RTO is inside the drill objective.
	if boolOr(rules.MustMeetObjective, true) {
		obj := d.Spec.Objectives.RTO.Std()
		switch {
		case obj <= 0:
			add("mustMeetObjective", true, "drill sets no RTO objective; rule skipped")
		case evidence == nil:
			add("mustMeetObjective", false, "no passing run to measure against RTO %s", obj)
		case evidence.RTOMs <= 0 || time.Duration(evidence.RTOMs)*time.Millisecond > obj:
			add("mustMeetObjective", false, "run %s measured RTO %s, objective %s",
				evidence.ID, measure(evidence.RTOMs), obj)
		default:
			add("mustMeetObjective", true, "run %s measured RTO %s, objective %s",
				evidence.ID, measure(evidence.RTOMs), obj)
		}
	}

	// maxRTO — optional absolute cap, tighter or looser than the objective.
	if rules.MaxRTO != "" {
		capDur, err := parseSpan(rules.MaxRTO)
		if err != nil {
			return res, fmt.Errorf("policy maxRTO: %w", err)
		}
		switch {
		case evidence == nil:
			add("maxRTO", false, "no passing run to measure against maxRTO %s", capDur)
		case evidence.RTOMs <= 0 || time.Duration(evidence.RTOMs)*time.Millisecond > capDur:
			add("maxRTO", false, "run %s measured RTO %s, maxRTO %s",
				evidence.ID, measure(evidence.RTOMs), capDur)
		default:
			add("maxRTO", true, "run %s measured RTO %s, maxRTO %s",
				evidence.ID, measure(evidence.RTOMs), capDur)
		}
	}

	// requireVerify — the passing run includes a verify step that passed.
	if boolOr(rules.RequireVerify, true) {
		if evidence == nil {
			add("requireVerify", false, "no passing run to inspect for verify steps")
		} else {
			steps, err := st.GetSteps(evidence.ID)
			if err != nil {
				return res, err
			}
			verified := 0
			for _, s := range steps {
				if s.Phase == spec.PhaseVerify && s.Status == "passed" {
					verified++
				}
			}
			if verified > 0 {
				add("requireVerify", true, "run %s passed %d verify %s", evidence.ID, verified, plural(verified, "step", "steps"))
			} else {
				add("requireVerify", false, "run %s has no passing verify step", evidence.ID)
			}
		}
	}

	// requireGuards — the drill declares guards.
	if rules.RequireGuards {
		if n := len(d.Spec.Guards); n > 0 {
			add("requireGuards", true, "drill declares %d %s", n, plural(n, "guard", "guards"))
		} else {
			add("requireGuards", false, "drill declares no guards")
		}
	}

	// requireSigned — the passing run's evidence chain is signed and checks.
	if rules.RequireSigned {
		switch {
		case evidence == nil:
			add("requireSigned", false, "no passing run to check for a signature")
		case strings.TrimSpace(evidence.EvidenceDir) == "":
			add("requireSigned", false, "run %s records no evidence directory", evidence.ID)
		default:
			sig, err := signature.Read(evidence.EvidenceDir)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					add("requireSigned", false, "run %s has no signature", evidence.ID)
				} else {
					add("requireSigned", false, "run %s signature unreadable: %v", evidence.ID, err)
				}
				break
			}
			v, err := signature.Check(evidence.EvidenceDir, sig, nil)
			if err != nil {
				add("requireSigned", false, "run %s signature does not check: %v", evidence.ID, err)
			} else {
				add("requireSigned", true, "run %s signed by %s at %s", evidence.ID, dash(v.Signer), stamp(v.SignedAt))
			}
		}
	}

	return res, nil
}

func parseSpan(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if unit := s[len(s)-1]; unit == 'd' || unit == 'w' {
		n, err := strconv.Atoi(s[:len(s)-1])
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		if unit == 'd' {
			return time.Duration(n) * 24 * time.Hour, nil
		}
		return time.Duration(n) * 7 * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	if d < 0 {
		return 0, fmt.Errorf("duration cannot be negative")
	}
	return d, nil
}

// spanLabel prints the window the way a person wrote it when they did, and
// the resolved duration otherwise, so the verdict reads back what was asked.
func spanLabel(d time.Duration, raw string) string {
	if strings.TrimSpace(raw) != "" {
		return raw
	}
	return d.String()
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "unknown time"
	}
	return t.Format("2006-01-02 15:04")
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func measure(ms int64) string {
	if ms <= 0 {
		return "unknown"
	}
	return (time.Duration(ms) * time.Millisecond).String()
}
