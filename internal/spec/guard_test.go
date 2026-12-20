package spec

import (
	"strings"
	"testing"
)

const guarded = `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: guarded
spec:
  targets:
    box:
      executor: local
  guards:
    - id: one-alive
      description: at least one site still serves traffic
      target: box
      run: test -f ${GUARD_MARKER} && echo ok
      expect:
        equals: ok
  steps:
    - id: s1
      target: box
      run: echo hi
`

func TestParseGuard(t *testing.T) {
	t.Setenv("GUARD_MARKER", "/tmp/alive")
	d, err := Parse([]byte(guarded))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(d.Spec.Guards) != 1 {
		t.Fatalf("guards = %d, want 1", len(d.Spec.Guards))
	}
	g := d.Spec.Guards[0]
	if g.ID != "one-alive" || g.Target != "box" {
		t.Fatalf("guard = %+v", g)
	}
	if !strings.Contains(g.Run, "/tmp/alive") {
		t.Fatalf("env not expanded in guard: %q", g.Run)
	}
	if g.Expect == nil || g.Expect.Equals != "ok" {
		t.Fatalf("guard expect lost: %+v", g.Expect)
	}
}

func TestValidateGuardProblems(t *testing.T) {
	cases := []struct {
		name string
		from string
		to   string
		want string
	}{
		{
			name: "missing id",
			from: "id: one-alive",
			to:   `id: ""`,
			want: "id is required",
		},
		{
			name: "unknown target",
			from: "target: box",
			to:   "target: nowhere",
			want: "unknown target",
		},
		{
			name: "no probe",
			from: "run: test -f ${GUARD_MARKER} && echo ok",
			to:   "timeout: 5s",
			want: "needs run",
		},
		{
			name: "bad regex",
			from: "expect:\n        equals: ok",
			to:   "expect:\n        regex: \"(\"",
			want: "invalid expect.regex",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := strings.Replace(guarded, tc.from, tc.to, 1)
			_, err := ParseStatic([]byte(doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestValidateDuplicateGuardID(t *testing.T) {
	dup := strings.Replace(guarded, "\n  steps:", `
    - id: one-alive
      target: box
      run: echo again
  steps:`, 1)
	_, err := ParseStatic([]byte(dup))
	if err == nil || !strings.Contains(err.Error(), "duplicate guard id") {
		t.Fatalf("err = %v, want duplicate guard id", err)
	}
}

// A guard may be a pure observability gate: no probe command, only a
// Prometheus assertion. A guard with neither is still rejected.
func TestParsePrometheusOnlyGuard(t *testing.T) {
	raw := `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: obs-gated
  drillLevel: L3
spec:
  targets:
    box:
      executor: local
  guards:
    - id: error-budget
      target: box
      expect:
        prometheus:
          url: http://prom:9090
          query: sum(rate(x[5m]))
          compare: lt
          value: 0.05
  steps:
    - id: s1
      target: box
      run: echo hi
`
	d, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(d.Spec.Guards) != 1 || d.Spec.Guards[0].Run != "" || d.Spec.Guards[0].Expect.Prometheus == nil {
		t.Fatalf("guard = %+v", d.Spec.Guards)
	}
	if d.Metadata.DrillLevel != LevelL3 || LevelName(d.Metadata.DrillLevel) != "unannounced failover" {
		t.Fatalf("drillLevel = %q", d.Metadata.DrillLevel)
	}

	if _, err := Parse([]byte(strings.Replace(raw, "drillLevel: L3", "drillLevel: L9", 1))); err == nil || !strings.Contains(err.Error(), "drillLevel") {
		t.Fatalf("bad drillLevel error = %v", err)
	}
	empty := `apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: obs-gated
spec:
  targets:
    box:
      executor: local
  guards:
    - id: bare
      target: box
  steps:
    - id: s1
      target: box
      run: echo hi
`
	if _, err := Parse([]byte(empty)); err == nil || !strings.Contains(err.Error(), "expect.prometheus") {
		t.Fatalf("empty guard error = %v", err)
	}
}
