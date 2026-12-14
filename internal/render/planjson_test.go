package render

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

const planJSONDrill = `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: json-drill
  title: json render
  owner: sre
  tags: [dr]
spec:
  targets:
    primary:
      executor: ssh
      host: 10.0.0.1
      port: 22
      user: root
      password: hunter2
    reporting:
      executor: sql
      driver: mysql
      dsn: "mysql://drill:s3cret@db.internal:3306/report"
    fence:
      executor: http
      baseURL: https://gslb.example.com
  objectives:
    rto: 90s
    rpo: 0s
  steps:
    - id: fence-primary
      name: fence the old primary
      target: primary
      phase: switch
      risk: high
      approval: true
      timeout: 30s
      run: echo fenced
      rollback: echo unfence
    - id: check-api
      name: check api
      target: reporting
      phase: verify
      parallel: true
      run: echo 200
    - id: wait
      name: wait for replica
      target: primary
      phase: verify
      parallel: true
      idempotent: true
      retries: 2
      retryDelay: 5s
      run: echo ok
      expect:
        contains: ok
`

func loadJSONDrill(t *testing.T) *spec.Drill {
	t.Helper()
	d, err := spec.Parse([]byte(planJSONDrill))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return d
}

func TestPlanJSONRedactsCredentials(t *testing.T) {
	out, err := PlanJSON(loadJSONDrill(t))
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for _, secret := range []string{"hunter2", "s3cret"} {
		if strings.Contains(out, secret) {
			t.Fatalf("plan leaked %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "<credentials>@") {
		t.Fatalf("database dsn should keep the scheme and drop the credentials:\n%s", out)
	}
}

func TestPlanJSONShape(t *testing.T) {
	out, err := PlanJSON(loadJSONDrill(t))
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	var doc struct {
		Name     string `json:"name"`
		Rollback string `json:"rollbackStrategy"`
		Targets  []struct {
			Name     string `json:"name"`
			Executor string `json:"executor"`
			HostKey  string `json:"hostKeyPolicy"`
			Auth     string `json:"auth"`
		} `json:"targets"`
		Steps []struct {
			ID       string `json:"id"`
			Phase    string `json:"phase"`
			Risk     string `json:"risk"`
			Approval bool   `json:"approval"`
			Parallel bool   `json:"parallel"`
			Retries  int    `json:"retries"`
		} `json:"steps"`
		Totals struct {
			Targets  int `json:"targets"`
			Steps    int `json:"steps"`
			Switch   int `json:"switch"`
			Verify   int `json:"verify"`
			HighRisk int `json:"highRisk"`
			Approval int `json:"approvalGates"`
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output is not valid json: %v\n%s", err, out)
	}

	if doc.Name != "json-drill" || doc.Rollback != "reverse" {
		t.Fatalf("unexpected header: %+v", doc)
	}
	// Targets are sorted, so a plan diff in CI is stable across runs.
	if len(doc.Targets) != 3 || doc.Targets[0].Name != "fence" ||
		doc.Targets[1].Name != "primary" || doc.Targets[2].Name != "reporting" {
		t.Fatalf("targets must be sorted by name: %+v", doc.Targets)
	}
	if doc.Targets[1].Auth != "password" {
		t.Fatalf("auth method should be described, not the secret: %+v", doc.Targets[1])
	}
	if doc.Targets[0].HostKey != "known_hosts" {
		t.Fatalf("default host key policy should be known_hosts: %+v", doc.Targets[0])
	}

	if doc.Totals.Targets != 3 || doc.Totals.Steps != 3 ||
		doc.Totals.Switch != 1 || doc.Totals.Verify != 2 ||
		doc.Totals.HighRisk != 1 || doc.Totals.Approval != 1 {
		t.Fatalf("totals wrong: %+v", doc.Totals)
	}

	if !doc.Steps[0].Approval || doc.Steps[0].Risk != "high" {
		t.Fatalf("first step should be a high-risk approval gate: %+v", doc.Steps[0])
	}
	if !doc.Steps[1].Parallel || doc.Steps[1].Phase != "verify" {
		t.Fatalf("parallel verify flag missing: %+v", doc.Steps[1])
	}
	if doc.Steps[2].Retries != 2 {
		t.Fatalf("retry count missing: %+v", doc.Steps[2])
	}
}

func TestPlanJSONMarksInsecureHostKey(t *testing.T) {
	d := loadJSONDrill(t)
	tgt := d.Spec.Targets["primary"]
	tgt.InsecureSkipHostKey = true
	d.Spec.Targets["primary"] = tgt

	out, err := PlanJSON(d)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(out, "insecure-skipped") {
		t.Fatalf("a plan must admit when host key checks are off:\n%s", out)
	}
}
