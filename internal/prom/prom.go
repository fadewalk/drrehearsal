// Package prom turns a PromQL expression into one number.
//
// It is deliberately not a PromQL engine. Prometheus already is one, and it
// already knows how to read its own recording rules, histograms and staleness
// markers. So the tool asks Prometheus for the current value of an expression
// and applies the comparison itself. That keeps the assertion honest: whatever
// the monitoring system says is the number the drill is graded against.
package prom

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Sample is one observation from the monitoring system.
type Sample struct {
	Value     float64   `json:"value"`
	Raw       string    `json:"raw"`
	Timestamp time.Time `json:"timestamp"`
	Series    int       `json:"series"`
}

// Query is one assertion request.
type Query struct {
	URL     string
	Expr    string
	Headers map[string]string
	Timeout time.Duration
}

// Eval fetches the current value of q.Expr and returns it as a number.
func Eval(ctx context.Context, q Query) (Sample, error) {
	timeout := q.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint, err := endpointURL(q.URL)
	if err != nil {
		return Sample{}, err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return Sample{}, fmt.Errorf("prometheus url: %w", err)
	}
	values := u.Query()
	values.Set("query", q.Expr)
	u.RawQuery = values.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Sample{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "drrehearsal")
	for k, v := range q.Headers {
		req.Header.Set(k, v)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Sample{}, fmt.Errorf("prometheus query: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Sample{}, fmt.Errorf("prometheus response: %w", err)
	}
	var payload struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		ErrorT string `json:"errorType"`
		Data   struct {
			ResultType string          `json:"resultType"`
			Result     json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		if resp.StatusCode != http.StatusOK {
			return Sample{}, fmt.Errorf("prometheus returned HTTP %d", resp.StatusCode)
		}
		return Sample{}, fmt.Errorf("prometheus response is not JSON: %w", err)
	}
	if payload.Status != "success" {
		msg := strings.TrimSpace(payload.Error)
		if msg == "" {
			msg = "status " + payload.Status
		}
		return Sample{}, fmt.Errorf("prometheus rejected the query: %s", msg)
	}

	switch payload.Data.ResultType {
	case "vector":
		var series []struct {
			Metric map[string]string `json:"metric"`
			Value  []json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(payload.Data.Result, &series); err != nil {
			return Sample{}, fmt.Errorf("prometheus vector: %w", err)
		}
		if len(series) == 0 {
			return Sample{}, fmt.Errorf("prometheus returned no series for %q", q.Expr)
		}
		ts, raw, err := decodePair(series[0].Value)
		if err != nil {
			return Sample{}, err
		}
		return number(raw, ts, len(series))
	case "scalar":
		var pair []json.RawMessage
		if err := json.Unmarshal(payload.Data.Result, &pair); err != nil {
			return Sample{}, fmt.Errorf("prometheus scalar: %w", err)
		}
		ts, raw, err := decodePair(pair)
		if err != nil {
			return Sample{}, err
		}
		return number(raw, ts, 1)
	case "matrix":
		return Sample{}, fmt.Errorf("prometheus returned a range, not a single sample: aggregate the query, e.g. max(...)")
	case "":
		return Sample{}, fmt.Errorf("prometheus response has no resultType")
	default:
		return Sample{}, fmt.Errorf("unsupported prometheus resultType %q", payload.Data.ResultType)
	}
}

func decodePair(pair []json.RawMessage) (time.Time, string, error) {
	if len(pair) < 2 {
		return time.Time{}, "", fmt.Errorf("prometheus sample is malformed")
	}
	var ts float64
	if err := json.Unmarshal(pair[0], &ts); err != nil {
		return time.Time{}, "", fmt.Errorf("prometheus sample timestamp: %w", err)
	}
	var raw string
	if err := json.Unmarshal(pair[1], &raw); err != nil {
		return time.Time{}, "", fmt.Errorf("prometheus sample value: %w", err)
	}
	return time.Unix(int64(ts), int64((ts-math.Trunc(ts))*1e9)), raw, nil
}

func number(raw string, ts time.Time, series int) (Sample, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return Sample{}, fmt.Errorf("prometheus sample is not a number: %q", raw)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return Sample{}, fmt.Errorf("prometheus sample is %s, which cannot be graded", raw)
	}
	return Sample{Value: v, Raw: raw, Timestamp: ts, Series: series}, nil
}

// endpointURL accepts either an API base (http://prom:9090) or the full query
// endpoint, because both are pasted into tickets and both should work.
func endpointURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("prometheus url must look like http://host:9090, got %q", raw)
	}
	path := strings.TrimSuffix(u.Path, "/")
	switch {
	case strings.HasSuffix(path, "/query"):
	case strings.HasSuffix(path, "/api/v1"):
		path += "/query"
	case path == "":
		path = "/api/v1/query"
	default:
		path += "/api/v1/query"
	}
	u.Path = path
	return u.String(), nil
}
