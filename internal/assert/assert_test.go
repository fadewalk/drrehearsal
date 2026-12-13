package assert

import (
	"strings"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

func TestNoExpectRequiresSuccess(t *testing.T) {
	step := spec.Step{}
	if err := Check(step, executor.Result{ExitCode: 0}); err != nil {
		t.Fatalf("exit 0 should pass: %v", err)
	}
	if err := Check(step, executor.Result{ExitCode: 2, Stderr: "boom\nmore"}); err == nil {
		t.Fatal("exit 2 should fail")
	} else if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error should quote stderr, got %v", err)
	}
}

func TestNoExpectRejectsHTTPError(t *testing.T) {
	step := spec.Step{}
	res := executor.Result{ExitCode: 0, Meta: map[string]string{"status": "503"}}
	if err := Check(step, res); err == nil {
		t.Fatal("a 503 must fail even without an explicit expectation")
	}
}

func TestEqualsTrimsWhitespace(t *testing.T) {
	step := spec.Step{Expect: &spec.Expect{Equals: "0"}}
	if err := Check(step, executor.Result{Stdout: "  0\n"}); err != nil {
		t.Fatalf("trimmed match failed: %v", err)
	}
}

func TestContainsAndNotContains(t *testing.T) {
	step := spec.Step{Expect: &spec.Expect{Contains: "primary", NotContains: "read_only=ON"}}
	res := executor.Result{Stdout: "role: primary"}
	if err := Check(step, res); err != nil {
		t.Fatalf("unexpected failure: %v", err)
	}
	res.Stdout = "role: primary read_only=ON"
	if err := Check(step, res); err == nil {
		t.Fatal("notContains should have failed")
	}
}

func TestJSONPath(t *testing.T) {
	step := spec.Step{Expect: &spec.Expect{JSONPath: map[string]string{
		"$.db.primary": "10.0.1.12",
		"$.ok":         "true",
	}}}
	res := executor.Result{Stdout: `{"db":{"primary":"10.0.1.12"},"ok":true}`}
	if err := Check(step, res); err != nil {
		t.Fatalf("jsonPath failed: %v", err)
	}
	res.Stdout = `{"db":{"primary":"10.0.1.99"},"ok":true}`
	if err := Check(step, res); err == nil {
		t.Fatal("wrong value should fail")
	}
}

func TestHTTPStatus(t *testing.T) {
	step := spec.Step{Expect: &spec.Expect{Status: 200}}
	if err := Check(step, executor.Result{Meta: map[string]string{"status": "200"}}); err != nil {
		t.Fatalf("200 should pass: %v", err)
	}
	if err := Check(step, executor.Result{Meta: map[string]string{"status": "500"}}); err == nil {
		t.Fatal("500 should fail")
	}
}

func TestMeasureRPO(t *testing.T) {
	step := spec.Step{Measure: &spec.Measure{RPO: `^(\d+)$`}}
	got, ok := MeasureRPO(step, executor.Result{Stdout: "12\n"})
	if !ok || got != 12 {
		t.Fatalf("got %v %v, want 12 true", got, ok)
	}
	if _, ok := MeasureRPO(step, executor.Result{Stdout: "n/a"}); ok {
		t.Fatal("non-numeric output must not measure")
	}
}
