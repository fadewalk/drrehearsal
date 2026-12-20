package spec

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// envPattern matches ${VAR} placeholders. A missing variable is a hard error,
// never an empty string: silently expanding a missing credential is how drills
// destroy production.
var envPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// ValidationError aggregates every problem found in a document so a user can
// fix them in one pass.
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

// Load reads, expands and validates a drill document. It fails when a
// referenced environment variable is missing, because that is what a run needs.
func Load(path string) (*Drill, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read drill: %w", err)
	}
	return Parse(raw)
}

// LoadStatic reads and validates a drill without requiring environment
// variables. `${VAR}` placeholders are kept verbatim, which is what a
// structural check in CI needs: no credentials, no secrets, no environment.
func LoadStatic(path string) (*Drill, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read drill: %w", err)
	}
	return ParseStatic(raw)
}

// Parse decodes, expands and validates a drill document.
func Parse(raw []byte) (*Drill, error) {
	return parse(raw, true)
}

// ParseStatic decodes and validates a drill document without expanding
// environment variables.
func ParseStatic(raw []byte) (*Drill, error) {
	return parse(raw, false)
}

func parse(raw []byte, strictEnv bool) (*Drill, error) {
	var d Drill
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true) // a typo in a step name must not silently pass
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("parse drill: %w", err)
	}
	if err := expand(&d, strictEnv); err != nil {
		return nil, err
	}
	normalize(&d)
	if err := Validate(&d); err != nil {
		return nil, err
	}
	return &d, nil
}

// expand resolves ${VAR} references. In strict mode an unset variable is a
// hard error; in static mode the placeholder is preserved so a document can be
// validated before its environment exists.
func expand(d *Drill, strict bool) error {
	var missing []string

	sub := func(s string) string {
		return envPattern.ReplaceAllStringFunc(s, func(m string) string {
			name := m[2 : len(m)-1]
			v, ok := os.LookupEnv(name)
			if !ok {
				if strict {
					missing = append(missing, name)
				}
				return m
			}
			return v
		})
	}

	for name, t := range d.Spec.Targets {
		t.Host = sub(t.Host)
		t.User = sub(t.User)
		t.Password = sub(t.Password)
		t.PrivateKeyFile = sub(t.PrivateKeyFile)
		t.KnownHostsFile = sub(t.KnownHostsFile)
		t.HostKeyFingerprint = sub(t.HostKeyFingerprint)
		t.BaseURL = sub(t.BaseURL)
		t.DSN = sub(t.DSN)
		t.CACertFile = sub(t.CACertFile)
		t.WorkDir = sub(t.WorkDir)
		for k, v := range t.Headers {
			t.Headers[k] = sub(v)
		}
		for k, v := range t.Env {
			t.Env[k] = sub(v)
		}
		d.Spec.Targets[name] = t
	}

	for _, group := range [][]Step{d.Spec.Preflight, d.Spec.Steps} {
		for i := range group {
			s := &group[i]
			s.Run = sub(s.Run)
			s.Body = sub(s.Body)
			s.Path = sub(s.Path)
			s.Rollback = sub(s.Rollback)
			for k, v := range s.Headers {
				s.Headers[k] = sub(v)
			}
			if s.Expect != nil && s.Expect.Prometheus != nil {
				s.Expect.Prometheus.URL = sub(s.Expect.Prometheus.URL)
				s.Expect.Prometheus.Query = sub(s.Expect.Prometheus.Query)
				for k, v := range s.Expect.Prometheus.Headers {
					s.Expect.Prometheus.Headers[k] = sub(v)
				}
			}
		}
	}

	for i := range d.Spec.Notify {
		n := &d.Spec.Notify[i]
		n.URL = sub(n.URL)
		for k, v := range n.Headers {
			n.Headers[k] = sub(v)
		}
	}

	for i := range d.Spec.Guards {
		g := &d.Spec.Guards[i]
		g.Run = sub(g.Run)
		g.Body = sub(g.Body)
		g.Path = sub(g.Path)
		for k, v := range g.Headers {
			g.Headers[k] = sub(v)
		}
		if g.Expect != nil && g.Expect.Prometheus != nil {
			g.Expect.Prometheus.URL = sub(g.Expect.Prometheus.URL)
			g.Expect.Prometheus.Query = sub(g.Expect.Prometheus.Query)
			for k, v := range g.Expect.Prometheus.Headers {
				g.Expect.Prometheus.Headers[k] = sub(v)
			}
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("unresolved environment variables: %s", strings.Join(unique(missing), ", "))
	}
	return nil
}

// normalize applies defaults so the rest of the code never has to guess.
func normalize(d *Drill) {
	if d.Spec.Rollback.Strategy == "" {
		d.Spec.Rollback.Strategy = "reverse"
	}
	apply := func(steps []Step, defaultPhase string) {
		for i := range steps {
			s := &steps[i]
			if s.Phase == "" {
				s.Phase = defaultPhase
			}
			if s.Risk == "" {
				s.Risk = RiskLow
			}
			if s.ID == "" {
				s.ID = slug(s.Name, i)
			}
			if s.Name == "" {
				s.Name = s.ID
			}
		}
	}
	apply(d.Spec.Preflight, PhasePreflight)
	apply(d.Spec.Steps, PhaseSwitch)

	for i := range d.Spec.Notify {
		n := &d.Spec.Notify[i]
		if n.Name != "" {
			continue
		}
		n.Name = "webhook"
		if u, err := url.Parse(n.URL); err == nil && u.Host != "" {
			n.Name = u.Host
		}
	}
}

func slug(name string, index int) string {
	if name == "" {
		return "step-" + strconv.Itoa(index+1)
	}
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "step-" + strconv.Itoa(index+1)
	}
	return out
}

// Validate checks structural rules that the YAML decoder cannot express.
func Validate(d *Drill) error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	if d.APIVersion != APIVersion {
		add("apiVersion must be %q, got %q", APIVersion, d.APIVersion)
	}
	if d.Kind != KindDrill {
		add("kind must be %q, got %q", KindDrill, d.Kind)
	}
	if strings.TrimSpace(d.Metadata.Name) == "" {
		add("metadata.name is required")
	}
	if len(d.Spec.Targets) == 0 {
		add("spec.targets must define at least one target")
	}
	if len(d.Spec.Steps) == 0 {
		add("spec.steps must define at least one step")
	}

	if d.Spec.Rollback.Strategy != "reverse" && d.Spec.Rollback.Strategy != "none" {
		add("spec.rollback.strategy must be \"reverse\" or \"none\", got %q", d.Spec.Rollback.Strategy)
	}

	switch d.Metadata.Confidence {
	case "", "high", "medium", "low":
	default:
		add("metadata.confidence must be high, medium, low or empty, got %q", d.Metadata.Confidence)
	}
	switch d.Metadata.DrillLevel {
	case "", LevelL1, LevelL2, LevelL3, LevelL4:
	default:
		add("metadata.drillLevel must be L1, L2, L3, L4 or empty, got %q", d.Metadata.DrillLevel)
	}
	for name, seg := range d.Spec.Objectives.RTOSegments {
		switch name {
		case SegmentPrepare, SegmentAuthorize, SegmentSwitch, SegmentVerify:
		default:
			add("spec.objectives.rtoSegments: unknown segment %q (use prepare, authorize, switch or verify)", name)
		}
		if seg < 0 {
			add("spec.objectives.rtoSegments.%s cannot be negative", name)
		}
	}

	for i, n := range d.Spec.Notify {
		where := fmt.Sprintf("spec.notify[%d]", i)
		switch {
		case n.URL == "":
			add("%s: url is required", where)
		case strings.HasPrefix(n.URL, "${"):
			// Static validation cannot know the scheme yet; the expanded
			// value is checked by the strict parse that a run performs.
		case !strings.HasPrefix(n.URL, "http://") && !strings.HasPrefix(n.URL, "https://"):
			add("%s: url must start with http:// or https://", where)
		}
		for _, status := range n.On {
			switch status {
			case "passed", "failed", "rolled-back", "aborted":
			default:
				add("%s: on contains %q, want passed, failed, rolled-back or aborted", where, status)
			}
		}
		if n.Timeout < 0 {
			add("%s: timeout cannot be negative", where)
		}
	}

	for name, t := range d.Spec.Targets {
		if t.Executor == "" {
			add("target %q: executor is required", name)
			continue
		}
		switch t.Executor {
		case "ssh":
			if t.Host == "" {
				add("target %q: ssh requires host", name)
			}
			if t.InsecureSkipHostKey && t.HostKeyFingerprint != "" {
				add("target %q: insecureSkipHostKey and hostKeyFingerprint are mutually exclusive", name)
			}
			if fpr := t.HostKeyFingerprint; fpr != "" && !strings.HasPrefix(fpr, "SHA256:") {
				add("target %q: hostKeyFingerprint must look like SHA256:…, got %q", name, fpr)
			}
			if t.User == "" {
				add("target %q: ssh requires user", name)
			}
			if t.Password == "" && t.PrivateKeyFile == "" {
				add("target %q: ssh requires password or privateKeyFile", name)
			}
		case "http":
			if t.BaseURL == "" {
				add("target %q: http requires baseURL", name)
			}
		case "winrm":
			if t.Host == "" {
				add("target %q: winrm requires host", name)
			}
			if t.User == "" {
				add("target %q: winrm requires user", name)
			}
			if t.Password == "" {
				add("target %q: winrm requires password (NTLM)", name)
			}
			if t.InsecureSkipTLSVerify && !t.HTTPS {
				add("target %q: insecureSkipTLSVerify only applies when https is true", name)
			}
		case "sql":
			if t.Driver == "" {
				add("target %q: sql requires driver (mysql or pgx)", name)
			}
			if t.DSN == "" {
				add("target %q: sql requires dsn", name)
			}
		}
	}

	seen := map[string]string{}
	checkSteps := func(steps []Step, group string) {
		for i, s := range steps {
			where := fmt.Sprintf("%s[%d] (%s)", group, i, s.ID)
			if _, dup := seen[s.ID]; dup {
				add("duplicate step id %q in %s", s.ID, group)
			}
			seen[s.ID] = group

			if s.Target == "" {
				add("%s: target is required", where)
			} else if _, ok := d.Spec.Targets[s.Target]; !ok {
				add("%s: unknown target %q", where, s.Target)
			}

			switch s.Phase {
			case PhasePreflight, PhaseSwitch, PhaseVerify, PhaseRollback:
			default:
				add("%s: phase must be preflight, switch, verify or rollback, got %q", where, s.Phase)
			}

			switch s.Risk {
			case RiskLow, RiskMedium, RiskHigh:
			default:
				add("%s: risk must be low, medium or high, got %q", where, s.Risk)
			}

			if s.Run == "" && s.Method == "" {
				add("%s: needs run (command) or method (HTTP)", where)
			}
			if s.Retries < 0 {
				add("%s: retries cannot be negative", where)
			}
			if s.Retries > 0 && !s.Idempotent {
				add("%s: retries requires idempotent: true (retrying a non-idempotent step repeats the change)", where)
			}
			if s.RetryDelay < 0 {
				add("%s: retryDelay cannot be negative", where)
			}
			if s.WaitFor < 0 {
				add("%s: waitFor cannot be negative", where)
			}
			if s.WaitFor > 0 {
				if s.Phase != PhasePreflight && s.Phase != PhaseVerify {
					add("%s: waitFor is only allowed on preflight and verify steps, got phase %q", where, s.Phase)
				}
				if s.Retries > 0 {
					add("%s: waitFor and retries cannot be combined; use waitFor for a time window or retries for a fixed count", where)
				}
			}
			if s.Parallel && s.Phase != PhaseVerify {
				add("%s: parallel is only allowed on verify steps, got phase %q", where, s.Phase)
			}
			if s.RequiredApprovals < 0 {
				add("%s: requiredApprovals cannot be negative", where)
			}
			if s.RequiredApprovals > 0 && !s.Approval {
				add("%s: requiredApprovals needs approval: true", where)
			}
			validateExpect(where, s.Expect, add)
			if s.Measure != nil && s.Measure.RPO != "" {
				re, err := regexp.Compile(s.Measure.RPO)
				if err != nil {
					add("%s: invalid measure.rpo: %v", where, err)
				} else if re.NumSubexp() != 1 {
					add("%s: measure.rpo must contain exactly one capture group", where)
				}
			}
		}
	}
	checkSteps(d.Spec.Preflight, "spec.preflight")
	checkSteps(d.Spec.Steps, "spec.steps")

	guardIDs := map[string]bool{}
	for i, g := range d.Spec.Guards {
		where := fmt.Sprintf("spec.guards[%d] (%s)", i, g.ID)
		if strings.TrimSpace(g.ID) == "" {
			add("%s: id is required", where)
		} else if guardIDs[g.ID] {
			add("duplicate guard id %q", g.ID)
		} else {
			guardIDs[g.ID] = true
		}
		if g.Target == "" {
			add("%s: target is required", where)
		} else if _, ok := d.Spec.Targets[g.Target]; !ok {
			add("%s: unknown target %q", where, g.Target)
		}
		// A guard may also be a pure observability gate: no probe command or
		// HTTP call, only a Prometheus assertion. checkGuards runs "true" as a
		// no-op probe so the assertion still has an outcome to be graded on.
		if g.Run == "" && g.Method == "" && !(g.Expect != nil && g.Expect.Prometheus != nil) {
			add("%s: needs run (command), method (HTTP) or expect.prometheus (observability gate)", where)
		}
		if g.Timeout < 0 {
			add("%s: timeout cannot be negative", where)
		}
		validateExpect(where, g.Expect, add)
	}

	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// validateExpect checks the assertion shape shared by steps and guards.
func validateExpect(where string, e *Expect, add func(string, ...any)) {
	if e == nil {
		return
	}
	if e.Prometheus != nil {
		p := e.Prometheus
		if p.URL == "" {
			add("%s: expect.prometheus requires url", where)
		} else if !strings.HasPrefix(p.URL, "${") &&
			!strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
			add("%s: expect.prometheus.url must start with http:// or https://", where)
		}
		if strings.TrimSpace(p.Query) == "" {
			add("%s: expect.prometheus requires query", where)
		}
		if p.Value != nil {
			switch p.Compare {
			case "eq", "ne", "gt", "gte", "lt", "lte":
			case "":
				add("%s: expect.prometheus.compare is required when value is set (eq, ne, gt, gte, lt, lte)", where)
			default:
				add("%s: expect.prometheus.compare must be eq, ne, gt, gte, lt or lte, got %q", where, p.Compare)
			}
		}
		if p.Tolerance < 0 {
			add("%s: expect.prometheus.tolerance cannot be negative", where)
		}
	}
	if e.Regex != "" {
		if _, err := regexp.Compile(e.Regex); err != nil {
			add("%s: invalid expect.regex: %v", where, err)
		}
	}
}

// PhaseIndex reports how far into the drill a phase sits. Used for ordering.
func PhaseIndex(phase string) int {
	switch phase {
	case PhasePreflight, PhaseGuard:
		return 0
	case PhaseSwitch:
		return 1
	case PhaseVerify:
		return 2
	case PhaseRollback:
		return 3
	}
	return 99
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// IsValidationError reports whether err came from Validate.
func IsValidationError(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}
