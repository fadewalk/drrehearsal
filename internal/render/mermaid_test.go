package render

import (
	"strings"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

func fixture() *spec.Drill {
	return &spec.Drill{
		Metadata: spec.Metadata{
			Name:  "mysql-primary-failover",
			Title: "MySQL 主库故障切换",
		},
		Spec: spec.Spec{
			Targets: map[string]spec.Target{
				"old-primary":     {Executor: "ssh"},
				"new-primary":     {Executor: "ssh"},
				"new-primary-sql": {Executor: "sql"},
			},
			Objectives: spec.Objectives{RTO: spec.Duration(5 * 60e9), RPO: spec.Duration(30e9)},
			Preflight: []spec.Step{
				{ID: "replication-caught-up", Name: "备库复制延迟在阈值内", Target: "new-primary", Expect: &spec.Expect{Equals: "0"}},
			},
			Steps: []spec.Step{
				{ID: "fence-old-primary", Name: "隔离旧主库", Target: "old-primary", Phase: spec.PhaseSwitch, Risk: spec.RiskHigh, Approval: true},
				{ID: "verify-writable", Name: "新主库可写", Target: "new-primary-sql", Phase: spec.PhaseVerify, Expect: &spec.Expect{Equals: "0"}},
			},
		},
	}
}

func TestMermaidFlowShape(t *testing.T) {
	out := MermaidFlow(fixture())

	for _, want := range []string{
		"flowchart TD",
		"subgraph PF[",
		"subgraph PH_SWITCH",
		"subgraph PH_VERIFY",
		"mysql-primary-failover",
		"RTO 5m0s",
		"RPO 30s",
		"HIGH",
		"需审批",
		"expect equals 0",
		"PASSED",
		"ROLLBACK",
		"ROLLED BACK",
		"ABORTED",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("flowchart missing %q\n%s", want, out)
		}
	}

	// One gate abort edge plus one failure edge per body phase.
	if got := strings.Count(out, "-.->|"); got != 3 {
		t.Errorf("expected 3 dashed edges (1 gate abort + 2 failure), got %d", got)
	}
	// Preflight failure aborts instead of rolling back.
	if !strings.Contains(out, "|任一步失败|") {
		t.Error("preflight gate must have an abort edge")
	}
	// The gate must hand over to the first body step, or the layout reads as
	// "switch before check".
	if !strings.Contains(out, "s1 --> s2") {
		t.Error("preflight must connect into the first body step")
	}
}

func TestMermaidFlowHasNoControlChars(t *testing.T) {
	out := MermaidFlow(fixture())
	if strings.Contains(out, "<br/>") == false {
		t.Error("expected explicit line breaks in labels")
	}
	// Labels below the hub are escaped; raw angle brackets would break parsing.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "[\"") && strings.Contains(line, "<br/>") {
			body := strings.TrimSuffix(strings.SplitN(line, "[\"", 2)[1], "\"]")
			stripped := strings.ReplaceAll(body, "<br/>", "")
			if strings.ContainsAny(stripped, "<>") {
				t.Errorf("unescaped angle bracket in label: %s", line)
			}
		}
	}
}

func TestMermaidSequenceShape(t *testing.T) {
	out := MermaidSequence(fixture())

	for _, want := range []string{
		"sequenceDiagram",
		"participant C as drrehearsal",
		"participant T0 as new-primary (ssh)",
		"participant T1 as new-primary-sql (sql)",
		"participant T2 as old-primary (ssh)",
		"Note over C: preflight",
		"Note over C: switch",
		"Note over C: verify",
		"fence-old-primary",
		"T1-->>C: equals 0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sequence missing %q\n%s", want, out)
		}
	}
}

func TestMermaidSequenceUnknownTarget(t *testing.T) {
	d := fixture()
	d.Spec.Steps = append(d.Spec.Steps, spec.Step{ID: "manual-check", Name: "人工确认", Target: "", Phase: spec.PhaseVerify})
	out := MermaidSequence(d)
	if !strings.Contains(out, "C->>C: 人工确认") {
		t.Errorf("step without a target should self-loop, got:\n%s", out)
	}
}

func TestExpectSummaryOrdering(t *testing.T) {
	e := &spec.Expect{Equals: "0", Contains: "READY", JSONPath: map[string]string{"$.b": "2", "$.a": "1"}}
	got := expectSummary(e)
	if !strings.Contains(got, "$.a=1 · $.b=2") {
		t.Errorf("jsonPath keys must be deterministic, got %q", got)
	}
}
