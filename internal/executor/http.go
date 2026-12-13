package executor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// HTTP calls a REST endpoint.
//
// This is how a drill reaches everything that has an API but no shell: cloud
// providers, GSLB and DNS services, Kubernetes ingress controllers, service
// meshes, feature flags, business health endpoints.
type HTTP struct{}

// Name implements Executor.
func (HTTP) Name() string { return "http" }

// Execute implements Executor.
func (HTTP) Execute(ctx context.Context, target spec.Target, step spec.Step) (Result, error) {
	start := time.Now()

	url := step.Path
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = strings.TrimRight(target.BaseURL, "/") + "/" + strings.TrimLeft(step.Path, "/")
	}

	method := strings.ToUpper(step.Method)
	if method == "" {
		if step.Body == "" {
			method = http.MethodGet
		} else {
			method = http.MethodPost
		}
	}

	var body io.Reader
	if step.Body != "" {
		body = strings.NewReader(step.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return Result{Duration: time.Since(start)}, fmt.Errorf("build request: %w", err)
	}
	for k, v := range target.Headers {
		req.Header.Set(k, v)
	}
	for k, v := range step.Headers {
		req.Header.Set(k, v)
	}
	if step.Body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Result{Duration: time.Since(start)}, fmt.Errorf("http %s %s: %w", method, url, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{Duration: time.Since(start)}, fmt.Errorf("read response: %w", err)
	}

	res := Result{
		Stdout:   string(raw),
		ExitCode: 0,
		Duration: time.Since(start),
		Meta: map[string]string{
			"status": strconv.Itoa(resp.StatusCode),
			"method": method,
			"url":    url,
		},
	}
	if resp.StatusCode >= 400 {
		res.ExitCode = 1
		res.Stderr = fmt.Sprintf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return res, nil
}

func init() { Register(HTTP{}) }
