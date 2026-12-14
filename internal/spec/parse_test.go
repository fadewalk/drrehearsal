package spec

import (
	"os"
	"strings"
	"testing"
)

const minimal = `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: t
spec:
  targets:
    box:
      executor: local
  objectives:
    rto: 90s
  steps:
    - id: s1
      name: do a thing
      target: box
      run: echo hi
`

func TestParseMinimal(t *testing.T) {
	d, err := Parse([]byte(minimal))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := d.Spec.Objectives.RTO.Std().Seconds(); got != 90 {
		t.Fatalf("rto = %v, want 90s", got)
	}
	if d.Spec.Steps[0].Phase != PhaseSwitch {
		t.Fatalf("default phase = %q, want switch", d.Spec.Steps[0].Phase)
	}
	if d.Spec.Rollback.Strategy != "reverse" {
		t.Fatalf("default rollback = %q", d.Spec.Rollback.Strategy)
	}
}

func TestParseRejectsUnknownField(t *testing.T) {
	_, err := Parse([]byte(strings.Replace(minimal, "run: echo hi", "runs: echo hi", 1)))
	if err == nil {
		t.Fatal("expected an error for a misspelled field")
	}
}

func TestParseExpandsEnv(t *testing.T) {
	t.Setenv("TEST_HOST", "10.0.0.9")
	src := strings.Replace(minimal, "executor: local", "executor: ssh\n      host: ${TEST_HOST}\n      user: ops\n      password: pw", 1)
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if d.Spec.Targets["box"].Host != "10.0.0.9" {
		t.Fatalf("host = %q", d.Spec.Targets["box"].Host)
	}
}

func TestParseFailsOnMissingEnv(t *testing.T) {
	os.Unsetenv("DEFINITELY_NOT_SET")
	src := strings.Replace(minimal, "executor: local", "executor: ssh\n      host: ${DEFINITELY_NOT_SET}\n      user: ops\n      password: pw", 1)
	if _, err := Parse([]byte(src)); err == nil {
		t.Fatal("expected an error for an unset variable")
	}
}

func TestValidateCatchesStructuralProblems(t *testing.T) {
	src := `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: bad
spec:
  targets:
    box:
      executor: local
  steps:
    - id: a
      target: nowhere
      run: true
    - id: a
      target: box
      phase: sideways
      run: true
`
	_, err := Parse([]byte(src))
	if err == nil {
		t.Fatal("expected validation errors")
	}
	msg := err.Error()
	for _, want := range []string{"unknown target", "duplicate step id", "phase must be"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
}

func TestValidateMeasureRegexNeedsOneGroup(t *testing.T) {
	src := strings.Replace(minimal,
		"run: echo hi",
		"run: echo 3\n      measure:\n        rpo: \"(\\\\d+)-(\\\\d+)\"", 1)
	if _, err := Parse([]byte(src)); err == nil {
		t.Fatal("expected an error for two capture groups")
	}
}

func TestValidateNotifyURL(t *testing.T) {
	src := strings.Replace(minimal, "spec:", `spec:
  notify:
    - name: chat
      url: hooks.example.com/drill`, 1)
	_, err := Parse([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "http://") {
		t.Fatalf("got %v, want a complaint about the URL scheme", err)
	}
}

func TestValidateNotifyOnStatus(t *testing.T) {
	src := strings.Replace(minimal, "spec:", `spec:
  notify:
    - url: https://hooks.example.com/drill
      on: [passed, maybe]`, 1)
	_, err := Parse([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "on contains") {
		t.Fatalf("got %v, want a complaint about an unknown status", err)
	}
}

func TestValidatePrometheusNeedsCompareWithValue(t *testing.T) {
	src := strings.Replace(minimal,
		"run: echo hi",
		"run: echo hi\n      expect:\n        prometheus:\n          url: http://prom:9090\n          query: up\n          value: 1", 1)
	_, err := Parse([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "compare is required") {
		t.Fatalf("got %v, want a complaint about the missing comparison", err)
	}
}

func TestNotifyNameDefaultsToHost(t *testing.T) {
	src := strings.Replace(minimal, "spec:", `spec:
  notify:
    - url: https://hooks.example.com/services/T000/B000?token=abc`, 1)
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := d.Spec.Notify[0].Name; got != "hooks.example.com" {
		t.Fatalf("name = %q, want the host", got)
	}
}

func TestRequiredApprovalsNeedsApprovalFlag(t *testing.T) {
	src := strings.Replace(minimal, "run: echo hi", "run: echo hi\n      requiredApprovals: 2", 1)
	_, err := Parse([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "requiredApprovals needs approval") {
		t.Fatalf("got %v, want a complaint about requiredApprovals without approval", err)
	}

	src = strings.Replace(minimal, "run: echo hi",
		"run: echo hi\n      approval: true\n      requiredApprovals: 2", 1)
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse valid: %v", err)
	}
	if got := d.Spec.Steps[0].RequiredApprovals; got != 2 {
		t.Fatalf("requiredApprovals = %d, want 2", got)
	}
}
