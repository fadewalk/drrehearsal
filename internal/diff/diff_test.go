package diff

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/store"
)

func run(id, drill, status string, rto int64) store.Run {
	return store.Run{ID: id, DrillName: drill, Status: status, RTOMs: rto,
		StartedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
}

func step(id, phase, status string, ms int64) store.Step {
	return store.Step{StepID: id, Phase: phase, Status: status, DurationMs: ms}
}

func TestCompareSlowerAndStatus(t *testing.T) {
	a := run("run-a", "mysql-failover", "passed", 60000)
	b := run("run-b", "mysql-failover", "passed", 90000)
	aSteps := []store.Step{
		step("preflight", "preflight", "passed", 2000),
		step("switch-primary", "switch", "passed", 30000),
		step("verify", "verify", "passed", 1000),
	}
	bSteps := []store.Step{
		step("preflight", "preflight", "passed", 2000),
		step("switch-primary", "switch", "passed", 62000),
		step("verify", "verify", "passed", 1000),
	}

	r := Compare(a, b, aSteps, bSteps)
	if !r.SameDrill {
		t.Fatal("drills should be the same")
	}
	if r.RTODelta != 30*time.Second {
		t.Fatalf("RTO delta = %s, want 30s", r.RTODelta)
	}
	if len(r.Steps) != 3 {
		t.Fatalf("rows = %d, want 3", len(r.Steps))
	}
	if r.Steps[1].Change != ChangeSlower {
		t.Fatalf("switch row = %q, want slower", r.Steps[1].Change)
	}
	if r.Regressions != 1 {
		t.Fatalf("regressions = %d, want 1", r.Regressions)
	}
}

func TestCompareStatusFlipAndAdded(t *testing.T) {
	a := run("run-a", "drill", "passed", 10000)
	b := run("run-b", "drill", "failed", 12000)
	aSteps := []store.Step{step("switch", "switch", "passed", 5000)}
	bSteps := []store.Step{
		step("switch", "switch", "passed", 5000),
		step("verify-db", "verify", "failed", 300),
	}

	r := Compare(a, b, aSteps, bSteps)
	if len(r.Steps) != 2 {
		t.Fatalf("rows = %d, want 2", len(r.Steps))
	}
	if r.Steps[1].Change != ChangeAdded || r.Steps[1].StatusB != "failed" {
		t.Fatalf("added row = %+v", r.Steps[1])
	}
	if r.Regressions != 1 {
		t.Fatalf("added failing step must count as a regression, got %d", r.Regressions)
	}
}

func TestCompareNoiseIsSame(t *testing.T) {
	aSteps := []store.Step{step("switch", "switch", "passed", 5000)}
	bSteps := []store.Step{step("switch", "switch", "passed", 5050)}

	r := Compare(run("a", "d", "passed", 5000), run("b", "d", "passed", 5000), aSteps, bSteps)
	if r.Steps[0].Change != ChangeSame {
		t.Fatalf("50ms must not be called a change, got %q", r.Steps[0].Change)
	}
	if r.Regressions != 0 {
		t.Fatalf("regressions = %d, want 0", r.Regressions)
	}
}

func TestCompareDifferentDrills(t *testing.T) {
	r := Compare(run("a", "mysql", "passed", 1000), run("b", "oracle", "passed", 1000), nil, nil)
	if r.SameDrill {
		t.Fatal("expected SameDrill=false")
	}
	var buf bytes.Buffer
	if err := WriteText(&buf, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "different drills") {
		t.Fatalf("text output should warn about mismatched drills:\n%s", buf.String())
	}
}

func TestWriteJSONShape(t *testing.T) {
	aSteps := []store.Step{step("switch", "switch", "passed", 1000)}
	bSteps := []store.Step{step("switch", "switch", "passed", 4000)}

	var buf bytes.Buffer
	if err := WriteJSON(&buf, Compare(run("a", "d", "passed", 1000), run("b", "d", "passed", 4000), aSteps, bSteps)); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`"id": "switch"`, `"change": "slower"`, `"regressions": 1`} {
		if !strings.Contains(out, want) {
			t.Errorf("JSON missing %s\n%s", want, out)
		}
	}
}

func TestSignedKeepsSubSecondDeltasReadable(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{40 * time.Millisecond, "+40ms"},
		{-40 * time.Millisecond, "-40ms"},
		{999 * time.Millisecond, "+999ms"},
		{1200 * time.Millisecond, "+1.2s"},
		{-3 * time.Second, "-3s"},
	}
	for _, c := range cases {
		if got := signed(c.d); got != c.want {
			t.Errorf("signed(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}
