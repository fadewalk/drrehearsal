// Package spec defines the Drill document model.
//
// A drill is a declarative, version-controlled description of one disaster
// recovery exercise: what to switch, how to switch it, how to prove it worked,
// and how to put everything back.
package spec

import (
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// APIVersion is the only document version understood by this build.
const APIVersion = "drrehearsal.dev/v1alpha1"

// KindDrill is the only supported document kind.
const KindDrill = "Drill"

// Phase values. A phase is what a step means, not how it runs.
const (
	// PhasePreflight is a gate. If it fails the drill never starts.
	PhasePreflight = "preflight"
	// PhaseSwitch changes the state of the world.
	PhaseSwitch = "switch"
	// PhaseVerify proves the change achieved its objective.
	PhaseVerify = "verify"
	// PhaseRollback restores the previous state.
	PhaseRollback = "rollback"
	// PhaseGuard is not a step phase. It is what evidence records call a
	// guard probe, so guard checks are distinguishable from drill steps.
	PhaseGuard = "guard"
)

// Drill maturity rungs, from a tabletop walkthrough to a game day with
// injected faults. AWS's four-step resilience ladder names the same idea:
// each rung adds realism, and a team should know which rung a drill is on
// before trusting what it proves. Metadata only: the engine never branches
// on the level.
const (
	LevelL1 = "L1" // tabletop walkthrough, no production change
	LevelL2 = "L2" // announced failover in a scheduled window
	LevelL3 = "L3" // unannounced failover: only the window is shared beforehand
	LevelL4 = "L4" // game day with injected faults and degraded dependencies
)

// LevelName returns a short human label for a drill level.
func LevelName(level string) string {
	switch level {
	case LevelL1:
		return "tabletop"
	case LevelL2:
		return "announced failover"
	case LevelL3:
		return "unannounced failover"
	case LevelL4:
		return "game day"
	}
	return ""
}

// Risk levels drive approval and blast-radius warnings.
const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

// Drill is the root document.
type Drill struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Spec       Spec     `yaml:"spec" json:"spec"`
}

// Metadata identifies a drill and records who owns it.
type Metadata struct {
	Name        string            `yaml:"name" json:"name"`
	Title       string            `yaml:"title" json:"title"`
	Description string            `yaml:"description" json:"description"`
	Owner       string            `yaml:"owner" json:"owner"`
	Tags        []string          `yaml:"tags" json:"tags"`
	Compliance  []Compliance      `yaml:"compliance" json:"compliance"`
	Annotations map[string]string `yaml:"annotations" json:"annotations"`
	// Assumptions records what this drill's timing and pass criteria take for
	// granted, so a reader can judge the result instead of trusting it.
	Assumptions []string `yaml:"assumptions" json:"assumptions,omitempty"`
	// Confidence is the owner's rating of how much this drill proves: high,
	// medium or low. Regulators now ask for a confidence rating alongside
	// testing output, not only a pass/fail.
	Confidence string `yaml:"confidence" json:"confidence,omitempty"`
	// DrillLevel places the drill on the L1–L4 maturity ladder (see the
	// Level* constants). Optional; plan and brief surface it so a reader knows
	// how much realism the evidence behind it carries.
	DrillLevel string `yaml:"drillLevel" json:"drillLevel,omitempty"`
}

// Compliance maps a drill to an external control framework. This is metadata
// only: the engine never interprets it, auditors do.
type Compliance struct {
	Framework string `yaml:"framework" json:"framework"`
	Level     string `yaml:"level" json:"level"`
}

// Spec is the executable body of a drill.
type Spec struct {
	Targets    map[string]Target `yaml:"targets" json:"targets"`
	Objectives Objectives        `yaml:"objectives" json:"objectives"`
	Preflight  []Step            `yaml:"preflight" json:"preflight"`
	Steps      []Step            `yaml:"steps" json:"steps"`
	Rollback   Rollback          `yaml:"rollback" json:"rollback"`
	// Notify posts the run summary to chat or a ticket system when the drill
	// reaches a terminal state. It is outbound only: a delivery failure never
	// changes the outcome of the drill itself.
	Notify []Notification `yaml:"notify" json:"notify"`
	// Guards are read-only invariant probes checked before every switch step.
	// Where approval asks a person, a guard asks the system: if the probe does
	// not pass, the next change is refused and the drill rolls back. It is the
	// backstop against a script that would otherwise switch off the last live
	// site because nobody edited step four.
	Guards []Guard `yaml:"guards" json:"guards,omitempty"`
}

// Guard is a safety invariant expressed as a probe. Exit code / expectation
// decides whether the invariant still holds; it never changes the world.
type Guard struct {
	ID          string `yaml:"id" json:"id"`
	Description string `yaml:"description" json:"description"`
	Target      string `yaml:"target" json:"target"`

	// Probe style, same fields as a Step: a command (run) or an HTTP request.
	Run     string            `yaml:"run" json:"run"`
	Method  string            `yaml:"method" json:"method"`
	Path    string            `yaml:"path" json:"path"`
	Body    string            `yaml:"body" json:"body"`
	Headers map[string]string `yaml:"headers" json:"headers"`

	Expect  *Expect  `yaml:"expect" json:"expect"`
	Timeout Duration `yaml:"timeout" json:"timeout"`
}

// Notification is one webhook target.
type Notification struct {
	// Name is what the operator sees in the report. Defaults to the URL host.
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url" json:"url"`
	// On lists the terminal statuses that trigger the post: passed, failed,
	// rolled-back, aborted. Empty means every terminal status.
	On      []string          `yaml:"on" json:"on"`
	Headers map[string]string `yaml:"headers" json:"headers"`
	Timeout Duration          `yaml:"timeout" json:"timeout"`
}

// Target is an addressable endpoint. The Executor field decides how every
// other field is interpreted, which keeps the schema flat instead of growing
// one struct per connector.
type Target struct {
	Description string `yaml:"description" json:"description"`
	Executor    string `yaml:"executor" json:"executor"`

	// exec.ssh
	Host           string `yaml:"host" json:"host"`
	Port           int    `yaml:"port" json:"port"`
	User           string `yaml:"user" json:"user"`
	Password       string `yaml:"password" json:"password"`
	PrivateKeyFile string `yaml:"privateKeyFile" json:"privateKeyFile"`

	// Host key policy. Empty KnownHostsFile means ~/.ssh/known_hosts, which
	// is what an operator's own shell already trusts. A host that is not in
	// the file is refused, not silently accepted.
	KnownHostsFile     string `yaml:"knownHostsFile" json:"knownHostsFile"`
	HostKeyFingerprint string `yaml:"hostKeyFingerprint" json:"hostKeyFingerprint"`
	// InsecureSkipHostKey disables the check. It exists for lab clusters
	// that are rebuilt hourly; using it is recorded in the evidence.
	InsecureSkipHostKey bool `yaml:"insecureSkipHostKey" json:"insecureSkipHostKey"`

	// exec.http
	BaseURL string            `yaml:"baseURL" json:"baseURL"`
	Headers map[string]string `yaml:"headers" json:"headers"`

	// exec.sql
	Driver string `yaml:"driver" json:"driver"`
	DSN    string `yaml:"dsn" json:"dsn"`

	// exec.local
	WorkDir string            `yaml:"workDir" json:"workDir"`
	Env     map[string]string `yaml:"env" json:"env"`

	// exec.winrm. Host, Port, User and Password are shared with ssh.
	// HTTPS picks the 5986 listener; plain HTTP uses 5985.
	HTTPS                 bool   `yaml:"https" json:"https"`
	InsecureSkipTLSVerify bool   `yaml:"insecureSkipTLSVerify" json:"insecureSkipTLSVerify"`
	CACertFile            string `yaml:"caCertFile" json:"caCertFile"`
}

// Objectives are the numbers a drill is graded against.
type Objectives struct {
	RTO Duration `yaml:"rto" json:"rto"`
	RPO Duration `yaml:"rpo" json:"rpo"`
	// RTOSegments puts optional limits inside RTO, keyed by segment name:
	// prepare, authorize, switch, verify. The whole is still graded against
	// rto; the segments show where the time went and which part overspent.
	RTOSegments map[string]Duration `yaml:"rtoSegments" json:"rtoSegments,omitempty"`
}

// RTO segment names. The four segments add up to the measured RTO.
const (
	SegmentPrepare   = "prepare"   // run start → first switch step (preflight, gates)
	SegmentAuthorize = "authorize" // waiting for human sign-off inside the RTO window
	SegmentSwitch    = "switch"    // switching work itself
	SegmentVerify    = "verify"    // from the last switch finishing to first passing verify
)

// Step is one unit of work. The same struct carries a shell command, an HTTP
// call, a SQL statement or a human confirmation; the target's executor decides
// which fields matter.
type Step struct {
	ID          string `yaml:"id" json:"id"`
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description"`
	Target      string `yaml:"target" json:"target"`
	Phase       string `yaml:"phase" json:"phase"`
	Risk        string `yaml:"risk" json:"risk"`
	Approval    bool   `yaml:"approval" json:"approval"`
	// RequiredApprovals is how many distinct people must sign off before the
	// step runs. Zero means one when Approval is true; 2+ is for changes that
	// no single person is allowed to make alone.
	RequiredApprovals int      `yaml:"requiredApprovals" json:"requiredApprovals,omitempty"`
	Timeout           Duration `yaml:"timeout" json:"timeout"`

	// Command style (exec.local, exec.ssh, exec.sql).
	Run string `yaml:"run" json:"run"`

	// HTTP style (exec.http).
	Method  string            `yaml:"method" json:"method"`
	Path    string            `yaml:"path" json:"path"`
	Body    string            `yaml:"body" json:"body"`
	Headers map[string]string `yaml:"headers" json:"headers"`

	// What success looks like.
	Expect *Expect `yaml:"expect" json:"expect"`

	// What to measure while it runs.
	Measure *Measure `yaml:"measure" json:"measure"`

	// How to undo this step if the drill fails later.
	Rollback string `yaml:"rollback" json:"rollback"`

	// ContinueOnError lets a best-effort step fail without aborting the drill.
	ContinueOnError bool `yaml:"continueOnError" json:"continueOnError"`

	// Idempotent declares that running this step twice leaves the world in
	// the same state as running it once. Only such steps may be retried:
	// retrying a non-idempotent switch is how a drill turns into an incident.
	Idempotent bool `yaml:"idempotent" json:"idempotent"`
	// Retries is the number of extra attempts after a failure. Requires
	// idempotent: true.
	Retries int `yaml:"retries" json:"retries"`
	// RetryDelay is the pause between attempts. Defaults to 3s.
	RetryDelay Duration `yaml:"retryDelay" json:"retryDelay"`

	// WaitFor turns a failing preflight or verify assertion into a poll:
	// the step keeps running every retryDelay until it passes or this time
	// window runs out. Unlike retries it is bounded by time rather than by
	// count, which is what waiting for a rollout, a DNS record or a replica
	// to catch up actually looks like. It cannot be combined with retries.
	WaitFor Duration `yaml:"waitFor" json:"waitFor,omitempty"`

	// Parallel lets independent verify steps run at the same time. It is
	// only meaningful on verify steps; a switch step is never parallelised
	// because order is the point.
	Parallel bool `yaml:"parallel" json:"parallel"`
}

// Expect is the assertion attached to a step.
type Expect struct {
	// HTTP status code.
	Status int `yaml:"status" json:"status"`
	// Exact, trimmed stdout match.
	Equals string `yaml:"equals" json:"equals"`
	// Substring match.
	Contains string `yaml:"contains" json:"contains"`
	// Inverse substring match.
	NotContains string `yaml:"notContains" json:"notContains"`
	// Regular expression match against stdout.
	Regex string `yaml:"regex" json:"regex"`
	// JSON field expectations, addressed with dotted paths like $.db.primary.
	JSONPath map[string]string `yaml:"jsonPath" json:"jsonPath"`
	// Prometheus asks the monitoring system for the current value of an
	// expression and compares it numerically. PromQL is evaluated by
	// Prometheus, not by this tool: the engine fetches one sample and applies
	// the comparison, which keeps the assertion honest without pretending to
	// be a PromQL engine.
	Prometheus *PrometheusExpect `yaml:"prometheus" json:"prometheus"`
}

// PrometheusExpect is a numeric assertion against a Prometheus query.
type PrometheusExpect struct {
	// URL is the API base, e.g. http://prometheus:9090. A full
	// /api/v1/query endpoint is also accepted.
	URL string `yaml:"url" json:"url"`
	// Query is the PromQL expression.
	Query string `yaml:"query" json:"query"`
	// Compare is eq, ne, gt, gte, lt or lte.
	Compare string `yaml:"compare" json:"compare"`
	// Value is the threshold. Empty means "the query must return a sample".
	Value *float64 `yaml:"value" json:"value"`
	// Tolerance widens equality comparisons, for float noise.
	Tolerance float64           `yaml:"tolerance" json:"tolerance"`
	Headers   map[string]string `yaml:"headers" json:"headers"`
	Timeout   Duration          `yaml:"timeout" json:"timeout"`
}

// Measure extracts a numeric observation from a step's output.
type Measure struct {
	// RPO is a regular expression with exactly one capture group holding the
	// measured recovery point in seconds.
	RPO string `yaml:"rpo" json:"rpo"`
}

// Rollback controls what happens after a failure.
type Rollback struct {
	// Strategy is "reverse" (default) to run step rollbacks in reverse order,
	// or "none" to leave the environment as it is.
	Strategy string `yaml:"strategy" json:"strategy"`
}

// Duration accepts Go duration strings in YAML, e.g. "90s", "5m".
type Duration time.Duration

// UnmarshalYAML implements yaml.Unmarshaler.
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var raw string
	if err := value.Decode(&raw); err != nil {
		return fmt.Errorf("duration must be a string such as \"30s\": %w", err)
	}
	if raw == "" {
		*d = 0
		return nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	*d = Duration(parsed)
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (d Duration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

// Std returns the standard library duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

// Steps returns preflight steps followed by body steps, in execution order.
func (s Spec) OrderedSteps() []Step {
	out := make([]Step, 0, len(s.Preflight)+len(s.Steps))
	out = append(out, s.Preflight...)
	out = append(out, s.Steps...)
	return out
}
