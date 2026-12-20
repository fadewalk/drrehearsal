package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// PlanJSON renders a drill as machine-readable JSON.
//
// The audience is a pipeline, not a person: a change board wants to grep for
// "does this drill touch production", "is there a high-risk step without an
// approval gate", "does any target skip host key verification". Those
// questions need stable keys, not prose.
//
// Secrets never appear. A plan is meant to be pasted into a pull request or a
// ticket, so credentials are replaced with a flag saying they were set.
type planDoc struct {
	APIVersion string        `json:"apiVersion"`
	Name       string        `json:"name"`
	Title      string        `json:"title,omitempty"`
	Owner      string        `json:"owner,omitempty"`
	Level      string        `json:"drillLevel,omitempty"`
	Tags       []string      `json:"tags,omitempty"`
	Objectives planObjective `json:"objectives"`
	Rollback   string        `json:"rollbackStrategy"`
	Guards     []planGuard   `json:"guards,omitempty"`
	Targets    []planTarget  `json:"targets"`
	Steps      []planStep    `json:"steps"`
	Notify     []planNotify  `json:"notify,omitempty"`
	Totals     planTotals    `json:"totals"`
}

// planGuard is a safety invariant in the plan document. A pipeline can grep
// for "does this drill have a guard" before letting it near production.
type planGuard struct {
	ID          string          `json:"id"`
	Description string          `json:"description,omitempty"`
	Target      string          `json:"target"`
	Command     string          `json:"command,omitempty"`
	Prometheus  *planPrometheus `json:"prometheus,omitempty"`
}

type planNotify struct {
	Name string   `json:"name"`
	URL  string   `json:"url"`
	On   []string `json:"on,omitempty"`
}

type planPrometheus struct {
	URL       string   `json:"url"`
	Query     string   `json:"query"`
	Compare   string   `json:"compare,omitempty"`
	Value     *float64 `json:"value,omitempty"`
	Tolerance float64  `json:"tolerance,omitempty"`
}

type planObjective struct {
	RTO string `json:"rto"`
	RPO string `json:"rpo"`
}

type planTarget struct {
	Name       string `json:"name"`
	Executor   string `json:"executor"`
	Address    string `json:"address"`
	User       string `json:"user,omitempty"`
	Auth       string `json:"auth,omitempty"`
	HostKey    string `json:"hostKeyPolicy"`
	Credential bool   `json:"credentialSet,omitempty"`
}

type planStep struct {
	Index       int               `json:"index"`
	ID          string            `json:"id"`
	Name        string            `json:"name,omitempty"`
	Phase       string            `json:"phase"`
	Target      string            `json:"target"`
	Risk        string            `json:"risk"`
	Approval    bool              `json:"approval"`
	Approvals   int               `json:"approvals,omitempty"`
	Timeout     string            `json:"timeout,omitempty"`
	Parallel    bool              `json:"parallel,omitempty"`
	Idempotent  bool              `json:"idempotent,omitempty"`
	Retries     int               `json:"retries,omitempty"`
	RetryDelay  string            `json:"retryDelay,omitempty"`
	Expect      map[string]string `json:"expect,omitempty"`
	MeasureRPO  bool              `json:"measureRpo,omitempty"`
	HasRollback bool              `json:"hasRollback"`
	Prometheus  *planPrometheus   `json:"prometheus,omitempty"`
	Command     string            `json:"command,omitempty"`
}

type planTotals struct {
	Targets       int `json:"targets"`
	Steps         int `json:"steps"`
	Preflight     int `json:"preflight"`
	Switch        int `json:"switch"`
	Verify        int `json:"verify"`
	ApprovalGates int `json:"approvalGates"`
	Approvals     int `json:"approvals"`
	HighRisk      int `json:"highRisk"`
	Parallel      int `json:"parallel"`
	Guards        int `json:"guards"`
	Webhooks      int `json:"webhooks"`
	Prometheus    int `json:"prometheus"`
}

var dsnUserinfo = regexp.MustCompile(`^([a-zA-Z0-9+.-]+)://[^@/]*@`)

// PlanJSON returns the JSON rendering of a drill.
func PlanJSON(d *spec.Drill) (string, error) {
	doc := planDoc{
		APIVersion: d.APIVersion,
		Name:       d.Metadata.Name,
		Title:      d.Metadata.Title,
		Owner:      d.Metadata.Owner,
		Level:      d.Metadata.DrillLevel,
		Tags:       d.Metadata.Tags,
		Objectives: planObjective{
			RTO: duration(d.Spec.Objectives.RTO.Std()),
			RPO: duration(d.Spec.Objectives.RPO.Std()),
		},
		Rollback: d.Spec.Rollback.Strategy,
	}

	names := make([]string, 0, len(d.Spec.Targets))
	for name := range d.Spec.Targets {
		names = append(names, name)
	}
	sort.Strings(names) // map iteration is random; a plan diff must not be

	for _, name := range names {
		t := d.Spec.Targets[name]
		pt := planTarget{
			Name:     name,
			Executor: t.Executor,
			HostKey:  "known_hosts",
		}
		if t.HostKeyFingerprint != "" {
			pt.HostKey = "pinned"
		} else if t.InsecureSkipHostKey {
			pt.HostKey = "insecure-skipped"
		}
		switch t.Executor {
		case "winrm":
			pt.Address = t.Host
			if t.Port != 0 {
				pt.Address = fmt.Sprintf("%s:%d", t.Host, t.Port)
			}
			pt.User = t.User
			pt.Auth = "ntlm"
			pt.HostKey = "tls-insecure"
			if !t.InsecureSkipTLSVerify {
				pt.HostKey = "tls"
			}
			pt.Credential = t.Password != ""
		case "ssh":
			pt.Address = t.Host
			if t.Port != 0 {
				pt.Address = fmt.Sprintf("%s:%d", t.Host, t.Port)
			}
			pt.User = t.User
			switch {
			case t.PrivateKeyFile != "":
				pt.Auth = "privateKey"
			case t.Password != "":
				pt.Auth = "password"
			}
			pt.Credential = t.Password != "" || t.PrivateKeyFile != ""
		case "http":
			pt.Address = t.BaseURL
		case "sql":
			pt.Address = redactDSN(t.DSN)
			pt.Credential = strings.Contains(t.DSN, "@")
		default:
			pt.Address = t.Executor
		}
		doc.Targets = append(doc.Targets, pt)
	}

	n := 0
	add := func(steps []spec.Step) {
		for _, s := range steps {
			n++
			ps := planStep{
				Index:       n,
				ID:          s.ID,
				Name:        s.Name,
				Phase:       s.Phase,
				Target:      s.Target,
				Risk:        s.Risk,
				Approval:    s.Approval,
				Approvals:   s.RequiredApprovals,
				Parallel:    s.Parallel,
				Idempotent:  s.Idempotent,
				Retries:     s.Retries,
				HasRollback: s.Rollback != "",
			}
			if s.Timeout > 0 {
				ps.Timeout = duration(s.Timeout.Std())
			}
			if s.Retries > 0 {
				ps.RetryDelay = duration(s.RetryDelay.Std())
			}
			if s.Expect != nil {
				ps.Expect = expectMap(s.Expect)
			}
			if s.Expect != nil && s.Expect.Prometheus != nil {
				pe := s.Expect.Prometheus
				ps.Prometheus = &planPrometheus{
					URL:       redactURL(pe.URL),
					Query:     pe.Query,
					Compare:   pe.Compare,
					Value:     pe.Value,
					Tolerance: pe.Tolerance,
				}
				doc.Totals.Prometheus++
			}
			ps.MeasureRPO = s.Measure != nil && s.Measure.RPO != ""
			ps.Command = s.Run
			if ps.Command == "" {
				ps.Command = strings.TrimSpace(s.Method + " " + s.Path)
			}
			doc.Steps = append(doc.Steps, ps)

			doc.Totals.Steps++
			switch s.Phase {
			case spec.PhaseSwitch:
				doc.Totals.Switch++
			case spec.PhaseVerify:
				doc.Totals.Verify++
			}
			if s.Approval {
				doc.Totals.ApprovalGates++
				doc.Totals.Approvals += max(1, s.RequiredApprovals)
			}
			if s.Risk == spec.RiskHigh {
				doc.Totals.HighRisk++
			}
			if s.Parallel {
				doc.Totals.Parallel++
			}
		}
	}
	add(d.Spec.Preflight)
	add(d.Spec.Steps)

	for _, n := range d.Spec.Notify {
		doc.Notify = append(doc.Notify, planNotify{Name: n.Name, URL: redactURL(n.URL), On: n.On})
		doc.Totals.Webhooks++
	}

	for _, g := range d.Spec.Guards {
		pg := planGuard{ID: g.ID, Description: g.Description, Target: g.Target, Command: g.Run}
		if pg.Command == "" {
			pg.Command = strings.TrimSpace(g.Method + " " + g.Path)
		}
		if g.Expect != nil && g.Expect.Prometheus != nil {
			pe := g.Expect.Prometheus
			pg.Prometheus = &planPrometheus{
				URL:       redactURL(pe.URL),
				Query:     pe.Query,
				Compare:   pe.Compare,
				Value:     pe.Value,
				Tolerance: pe.Tolerance,
			}
		}
		doc.Guards = append(doc.Guards, pg)
		doc.Totals.Guards++
	}

	doc.Totals.Targets = len(d.Spec.Targets)
	doc.Totals.Preflight = len(d.Spec.Preflight)

	// HTML escaping is off on purpose: this document ends up in tickets and
	// terminals, where <credentials> should read as itself, not as \u003c.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func expectMap(e *spec.Expect) map[string]string {
	out := map[string]string{}
	if e.Status != 0 {
		out["status"] = fmt.Sprint(e.Status)
	}
	if e.Equals != "" {
		out["equals"] = e.Equals
	}
	if e.Contains != "" {
		out["contains"] = e.Contains
	}
	if e.NotContains != "" {
		out["notContains"] = e.NotContains
	}
	if e.Regex != "" {
		out["regex"] = e.Regex
	}
	for k, v := range e.JSONPath {
		out["jsonPath"+k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// redactDSN keeps the scheme so a reader knows which database it is, and drops
// everything that could be a password.
func redactDSN(dsn string) string {
	if dsn == "" {
		return ""
	}
	return dsnUserinfo.ReplaceAllString(dsn, "$1://<credentials>@")
}

// redactURL drops userinfo and the query string, which is where webhook
// tokens and API keys usually hide.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid-url>"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func duration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return d.String()
}
