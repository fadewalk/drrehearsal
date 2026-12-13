package executor

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// Local runs a command on the machine executing the drill.
//
// It is the escape hatch: any system with a CLI is reachable without a bespoke
// connector.
type Local struct{}

// Name implements Executor.
func (Local) Name() string { return "local" }

// Execute implements Executor.
func (l Local) Execute(ctx context.Context, target spec.Target, step spec.Step) (Result, error) {
	start := time.Now()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", step.Run)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", step.Run)
	}
	if target.WorkDir != "" {
		cmd.Dir = target.WorkDir
	}
	cmd.Env = os.Environ()
	for k, v := range target.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: time.Since(start),
	}
	switch {
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded):
		return res, errors.New("step timed out")
	default:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			return res, err
		}
	}
	return res, nil
}

// Manual is a human gate: an operator confirms something the machine cannot
// observe, such as a console action in a datacenter or a business sign-off.
type Manual struct{}

// Name implements Executor.
func (Manual) Name() string { return "manual" }

// Execute implements Executor.
func (Manual) Execute(ctx context.Context, _ spec.Target, step spec.Step) (Result, error) {
	start := time.Now()
	if AutoApprove(ctx) {
		return Result{
			Stdout:   "auto-approved",
			Duration: time.Since(start),
			Meta:     map[string]string{"approved": "true"},
		}, nil
	}

	prompt := step.Name
	if step.Description != "" {
		prompt += " — " + step.Description
	}
	ok, err := Confirm(prompt)
	if err != nil {
		return Result{Duration: time.Since(start)}, err
	}
	if !ok {
		return Result{
			Stdout:   "declined by operator",
			ExitCode: 1,
			Duration: time.Since(start),
			Meta:     map[string]string{"approved": "false"},
		}, nil
	}
	return Result{
		Stdout:   "approved by operator",
		Duration: time.Since(start),
		Meta:     map[string]string{"approved": "true"},
	}, nil
}

func init() {
	Register(Local{})
	Register(Manual{})
}
