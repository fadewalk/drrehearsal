// Package executor turns one step into one effect on the world.
//
// The design rule is deliberately boring: a small number of transport
// primitives, each covering a whole family of systems. SSH covers Linux hosts,
// database CLIs, middleware and storage consoles; HTTP covers cloud APIs,
// GSLB, webhooks and business probes; SQL covers data-level assertions.
// Anything that does not fit still fits, through exec.local and a script.
//
// Adding a connector per product is how these projects die.
package executor

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// Result is what an executor observed.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
	// Meta carries protocol level facts, e.g. {"status": "200"} for HTTP.
	Meta map[string]string
}

// Executor performs a step against a target.
type Executor interface {
	// Name is the value used in target.executor.
	Name() string
	// Execute runs the step and returns what happened. A non-zero process exit
	// is reported in Result.ExitCode, not as a Go error; Go errors mean the
	// step could not be attempted at all.
	Execute(ctx context.Context, target spec.Target, step spec.Step) (Result, error)
}

var registry = map[string]Executor{}

// Register makes an executor available by name.
func Register(e Executor) {
	registry[e.Name()] = e
}

// Get resolves an executor.
func Get(name string) (Executor, error) {
	e, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("unknown executor %q (available: %v)", name, Names())
	}
	return e, nil
}

// Names lists registered executors in stable order.
func Names() []string {
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

type autoApproveKey struct{}

// WithAutoApprove marks the context as non-interactive: every approval gate
// passes without asking. Used by --yes and by CI.
func WithAutoApprove(ctx context.Context, v bool) context.Context {
	return context.WithValue(ctx, autoApproveKey{}, v)
}

// AutoApprove reports whether approval gates auto-pass.
func AutoApprove(ctx context.Context) bool {
	v, _ := ctx.Value(autoApproveKey{}).(bool)
	return v
}
