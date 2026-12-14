// Package assert evaluates whether a step's observation satisfies its
// expectation. Assertions are the difference between "the command ran" and
// "the system is actually healthy", which is the whole point of a drill.
package assert

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

// Check returns nil when the result satisfies every expectation on the step.
//
// With no expect block the contract is: exit code zero, and for HTTP a 2xx
// status. That default keeps simple drills short without making them toothless.
func Check(step spec.Step, res executor.Result) error {
	exp := step.Expect
	if exp == nil {
		if res.ExitCode != 0 {
			return fmt.Errorf("exit code %d: %s", res.ExitCode, firstLine(res.Stderr))
		}
		if status := res.Meta["status"]; status != "" && !strings.HasPrefix(status, "2") {
			return fmt.Errorf("HTTP status %s", status)
		}
		return nil
	}

	if exp.Status != 0 {
		got, err := strconv.Atoi(res.Meta["status"])
		if err != nil {
			return fmt.Errorf("expected HTTP %d but step produced no status", exp.Status)
		}
		if got != exp.Status {
			return fmt.Errorf("expected HTTP %d, got %d", exp.Status, got)
		}
	} else if status := res.Meta["status"]; status != "" && exp.Status == 0 {
		if !strings.HasPrefix(status, "2") {
			return fmt.Errorf("HTTP status %s", status)
		}
	}

	out := res.Stdout

	if exp.Equals != "" {
		if strings.TrimSpace(out) != strings.TrimSpace(exp.Equals) {
			return fmt.Errorf("expected output %q, got %q", clip(exp.Equals), clip(out))
		}
	}
	if exp.Contains != "" && !strings.Contains(out, exp.Contains) {
		return fmt.Errorf("output does not contain %q (got %q)", clip(exp.Contains), clip(out))
	}
	if exp.NotContains != "" && strings.Contains(out, exp.NotContains) {
		return fmt.Errorf("output must not contain %q", clip(exp.NotContains))
	}
	if exp.Regex != "" {
		re, err := regexp.Compile(exp.Regex)
		if err != nil {
			return fmt.Errorf("invalid regex %q: %w", exp.Regex, err)
		}
		if !re.MatchString(out) {
			return fmt.Errorf("output does not match /%s/ (got %q)", exp.Regex, clip(out))
		}
	}
	if len(exp.JSONPath) > 0 {
		var doc any
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			return fmt.Errorf("expected JSON body but got %q", clip(out))
		}
		for path, want := range exp.JSONPath {
			got, ok := lookup(doc, path)
			if !ok {
				return fmt.Errorf("JSON path %s not found", path)
			}
			if fmt.Sprint(got) != want {
				return fmt.Errorf("JSON path %s: expected %q, got %q", path, want, fmt.Sprint(got))
			}
		}
	}

	if exp.Prometheus != nil {
		if err := checkPrometheus(exp.Prometheus, res); err != nil {
			return err
		}
	}

	if exp.Status == 0 && exp.Equals == "" && exp.Contains == "" &&
		exp.NotContains == "" && exp.Regex == "" && len(exp.JSONPath) == 0 &&
		exp.Prometheus == nil {
		// An empty expect block still means "must succeed".
		if res.ExitCode != 0 {
			return fmt.Errorf("exit code %d: %s", res.ExitCode, firstLine(res.Stderr))
		}
	}
	return nil
}

// checkPrometheus grades the sample the engine fetched from the monitoring
// system. The number is in Meta because it did not come from the command's
// stdout; keeping it there also puts it in the evidence record.
func checkPrometheus(exp *spec.PrometheusExpect, res executor.Result) error {
	raw := res.Meta["prometheus.value"]
	if raw == "" {
		return fmt.Errorf("no prometheus sample was collected for %q", exp.Query)
	}
	got, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fmt.Errorf("prometheus sample %q is not a number", raw)
	}
	if exp.Value == nil {
		return nil
	}
	want := *exp.Value
	tol := exp.Tolerance

	ok := false
	switch exp.Compare {
	case "eq":
		ok = abs(got-want) <= tol
	case "ne":
		ok = abs(got-want) > tol
	case "gt":
		ok = got > want
	case "gte":
		ok = got >= want
	case "lt":
		ok = got < want
	case "lte":
		ok = got <= want
	default:
		return fmt.Errorf("unknown comparison %q", exp.Compare)
	}
	if ok {
		return nil
	}
	return fmt.Errorf("prometheus %s = %s, want %s %s", clip(exp.Query), trimZero(got), exp.Compare, trimZero(want))
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func trimZero(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// MeasureRPO extracts the measured recovery point from a step's output.
// The regex must expose one capture group holding a number of seconds.
func MeasureRPO(step spec.Step, res executor.Result) (float64, bool) {
	if step.Measure == nil || step.Measure.RPO == "" {
		return 0, false
	}
	re, err := regexp.Compile(step.Measure.RPO)
	if err != nil {
		return 0, false
	}
	m := re.FindStringSubmatch(strings.TrimSpace(res.Stdout))
	if len(m) < 2 {
		return 0, false
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(m[1]), 64)
	if err != nil {
		return 0, false
	}
	return seconds, true
}

// lookup walks a dotted path such as $.database.primary through decoded JSON.
func lookup(doc any, path string) (any, bool) {
	path = strings.TrimPrefix(path, "$")
	path = strings.TrimPrefix(path, ".")
	if path == "" {
		return doc, true
	}
	cur := doc
	for _, part := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[part]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) <= 160 {
		return s
	}
	return s[:159] + "…"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	if s == "" {
		return "no stderr"
	}
	return s
}
