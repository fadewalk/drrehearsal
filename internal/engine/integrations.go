package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/prom"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

// collectPrometheus asks the monitoring system for the expression's current
// value and stores it on the result. The comparison itself happens in the
// assert package, so both halves are testable on their own.
func (e *Engine) collectPrometheus(parent context.Context, s spec.Step, r *executor.Result) error {
	if s.Expect == nil || s.Expect.Prometheus == nil {
		return nil
	}
	p := s.Expect.Prometheus

	sample, err := prom.Eval(parent, prom.Query{
		URL:     p.URL,
		Expr:    p.Query,
		Headers: p.Headers,
		Timeout: p.Timeout.Std(),
	})
	if err != nil {
		return err
	}

	if r.Meta == nil {
		r.Meta = map[string]string{}
	}
	// The raw text goes in as Prometheus sent it."0.75" survives an audit
	// better than a re-formatted float.
	r.Meta["prometheus.raw"] = sample.Raw
	r.Meta["prometheus.value"] = strconv.FormatFloat(sample.Value, 'f', -1, 64)
	r.Meta["prometheus.query"] = p.Query
	r.Meta["prometheus.at"] = sample.Timestamp.Format(time.RFC3339)
	return nil
}

// notifyPayload is what a chat channel or ticket system receives.
type notifyPayload struct {
	RunID       string `json:"runId"`
	Drill       string `json:"drill"`
	Title       string `json:"drillTitle"`
	Status      string `json:"status"`
	RTOMs       int64  `json:"rtoMs"`
	RPOms       int64  `json:"rpoMs"`
	Total       int    `json:"steps"`
	Passed      int    `json:"passed"`
	Failed      int    `json:"failed"`
	EvidenceDir string `json:"evidenceDir"`
	FinishedAt  string `json:"finishedAt"`
	Text        string `json:"text"`
}

// notify posts the outcome to every configured endpoint whose `on` list
// matches. A delivery failure is recorded, never fatal: the drill already
// happened, and losing the announcement must not turn a passing run into a
// failing one.
func (e *Engine) notify(d *spec.Drill, sum *Summary, ev *evidence.Writer, passed, failed, total int) {
	if len(d.Spec.Notify) == 0 {
		return
	}

	payload := notifyPayload{
		RunID:       sum.RunID,
		Drill:       sum.DrillName,
		Title:       sum.DrillTitle,
		Status:      sum.Status,
		RTOMs:       sum.RTO.Milliseconds(),
		RPOms:       rpoMillis(sum.RPO),
		Total:       total,
		Passed:      passed,
		Failed:      failed,
		EvidenceDir: sum.EvidenceDir,
		FinishedAt:  sum.FinishedAt.Format(time.RFC3339),
		Text:        notificationText(sum, passed, total),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}

	for _, n := range d.Spec.Notify {
		result := NotificationResult{Name: n.Name, Target: safeURL(n.URL)}
		if !notifyFor(n.On, sum.Status) {
			result.Status = "skipped"
			// Still recorded in the report: "we did not page oncall because
			// this drill passed" is a decision worth showing.
			e.printNotify(result)
			sum.Notifications = append(sum.Notifications, result)
			continue
		}

		timeout := n.Timeout.Std()
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		status, err := postJSON(ctx, n, body)
		cancel()

		result.HTTPStatus = status
		if err != nil {
			result.Status = "failed"
			result.Error = err.Error()
		} else {
			result.Status = "delivered"
		}
		// Delivery attempts join the evidence chain: "we told the channel"
		// should be as auditable as "we flipped the primary".
		e.recordNotification(ev, sum.RunID, n, body, result)
		e.printNotify(result)
		sum.Notifications = append(sum.Notifications, result)
	}
}

func (e *Engine) printNotify(r NotificationResult) {
	line := fmt.Sprintf("  notify  %s  %s", textPad(r.Name, 24), r.Status)
	if r.HTTPStatus != 0 {
		line += fmt.Sprintf("  (%d)", r.HTTPStatus)
	}
	if r.Error != "" {
		line += "  " + r.Error
	}
	fmt.Fprintln(e.opts.Out, line)
}

func (e *Engine) recordNotification(ev *evidence.Writer, runID string, n spec.Notification, body []byte, result NotificationResult) {
	status := StatusPassed
	var recErr error
	if result.Status == "failed" {
		status = StatusFailed
		recErr = fmt.Errorf("%s", result.Error)
	}
	if result.Status == "skipped" {
		status = StatusSkipped
	}

	name := n.Name
	if name == "" {
		name = "webhook"
	}
	step := spec.Step{
		ID:     "notify-" + slugName(name),
		Name:   "notify " + name,
		Phase:  "notify",
		Target: name,
		Run:    "POST " + result.Target,
	}
	res := executor.Result{
		Duration: 0,
		Stdout:   string(body),
		Meta:     map[string]string{"status": strconv.Itoa(result.HTTPStatus)},
	}
	if result.Error != "" {
		res.Stderr = result.Error
		res.ExitCode = 1
	}
	if _, err := ev.Append(step, spec.Target{Executor: "webhook"}, res, status, recErr); err != nil {
		fmt.Fprintf(e.opts.Out, "  ! notify evidence write failed: %v\n", err)
	}
	_ = runID
}

// postJSON delivers one webhook and returns the HTTP status it answered with.
func postJSON(ctx context.Context, n spec.Notification, body []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "drrehearsal")
	for k, v := range n.Headers {
		req.Header.Set(k, v)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

func notifyFor(on []string, status string) bool {
	if len(on) == 0 {
		return true
	}
	for _, s := range on {
		if s == status {
			return true
		}
	}
	return false
}

func notificationText(sum *Summary, passed, total int) string {
	verdict := "FAILED"
	if sum.Status == StatusPassed {
		verdict = "PASSED"
	}
	line := fmt.Sprintf("%s %s: %s, %d/%d steps", verdict, sum.DrillName, sum.Status, passed, total)
	if sum.RTO > 0 {
		line += fmt.Sprintf(", RTO %s", sum.RTO.Round(100*time.Millisecond))
	}
	if sum.RPO >= 0 {
		line += fmt.Sprintf(", RPO %s", sum.RPO)
	}
	return line
}

// safeURL keeps the destination in the report without keeping the credential
// that often rides in the query string.
func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid url)"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func slugName(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ' || r == '.' || r == ':':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "webhook"
	}
	return out
}

func textPad(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}
