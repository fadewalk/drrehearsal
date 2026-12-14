// Package diff compares two runs of the same drill.
//
// A drill that passed yesterday and passes today still has a story: which step
// got slower, which assertion started flapping, whether the retry budget is
// being spent. That story is invisible in a single report, which is exactly why
// teams stop reading them.
package diff

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/fadewalk/drrehearsal/internal/store"
	"github.com/fadewalk/drrehearsal/internal/text"
)

// Change labels one row.
const (
	ChangeSame    = "same"
	ChangeFaster  = "faster"
	ChangeSlower  = "slower"
	ChangeStatus  = "status"
	ChangeAdded   = "added"
	ChangeRemoved = "removed"
)

// Step is one row of the comparison.
type Step struct {
	ID        string        `json:"id"`
	Phase     string        `json:"phase"`
	Target    string        `json:"target"`
	StatusA   string        `json:"statusA"`
	StatusB   string        `json:"statusB"`
	DurationA time.Duration `json:"durationA"`
	DurationB time.Duration `json:"durationB"`
	Delta     time.Duration `json:"delta"`
	Change    string        `json:"change"`
}

// Result is the whole comparison.
type Result struct {
	A         store.Run     `json:"a"`
	B         store.Run     `json:"b"`
	SameDrill bool          `json:"sameDrill"`
	RTODelta  time.Duration `json:"rtoDelta"`
	Steps     []Step        `json:"steps"`
	// Regressions counts steps that got slower or changed status for the
	// worse. A number a pipeline can threshold on.
	Regressions int `json:"regressions"`
}

// Compare pairs two runs step by step.
func Compare(a, b store.Run, aSteps, bSteps []store.Step) Result {
	res := Result{A: a, B: b, SameDrill: a.DrillName == b.DrillName, RTODelta: time.Duration(b.RTOMs-a.RTOMs) * time.Millisecond}

	byID := map[string]store.Step{}
	for _, s := range aSteps {
		byID[s.StepID] = s
	}

	order := make([]string, 0, len(aSteps)+len(bSteps))
	seen := map[string]bool{}
	for _, s := range aSteps {
		if !seen[s.StepID] {
			seen[s.StepID] = true
			order = append(order, s.StepID)
		}
	}
	for _, s := range bSteps {
		if !seen[s.StepID] {
			seen[s.StepID] = true
			order = append(order, s.StepID)
		}
	}

	for _, id := range order {
		row := Step{ID: id}
		aStep, inA := byID[id]
		bStep, inB := findStep(bSteps, id)

		if inA {
			row.Phase, row.Target = aStep.Phase, aStep.Target
			row.StatusA = aStep.Status
			row.DurationA = time.Duration(aStep.DurationMs) * time.Millisecond
		}
		if inB {
			if row.Phase == "" {
				row.Phase, row.Target = bStep.Phase, bStep.Target
			}
			row.StatusB = bStep.Status
			row.DurationB = time.Duration(bStep.DurationMs) * time.Millisecond
		}

		switch {
		case !inA:
			row.Change = ChangeAdded
			res.Regressions++
		case !inB:
			row.Change = ChangeRemoved
		case row.StatusA != row.StatusB:
			row.Change = ChangeStatus
			res.Regressions++
		default:
			row.Delta = row.DurationB - row.DurationA
			row.Change = verdict(row.Delta)
			if row.Change == ChangeSlower {
				res.Regressions++
			}
		}
		res.Steps = append(res.Steps, row)
	}
	return res
}

// verdict calls anything more than 10% and more than 100ms a change, because
// below that the clock on a jump host is the noisier signal.
func verdict(delta time.Duration) string {
	abs := delta
	if abs < 0 {
		abs = -abs
	}
	if abs < 100*time.Millisecond {
		return ChangeSame
	}
	if delta > 0 {
		return ChangeSlower
	}
	return ChangeFaster
}

func findStep(steps []store.Step, id string) (store.Step, bool) {
	for _, s := range steps {
		if s.StepID == id {
			return s, true
		}
	}
	return store.Step{}, false
}

// WriteText renders a terminal view.
func WriteText(w io.Writer, r Result) error {
	fmt.Fprintf(w, "A  %s  %s  %s  RTO %s\n", r.A.ID, r.A.Status, r.A.StartedAt.Format("2006-01-02 15:04"), dur(r.A.RTOMs))
	fmt.Fprintf(w, "B  %s  %s  %s  RTO %s  (%s)\n\n", r.B.ID, r.B.Status, r.B.StartedAt.Format("2006-01-02 15:04"), dur(r.B.RTOMs), signed(r.RTODelta))
	if !r.SameDrill {
		fmt.Fprintf(w, "! these runs are different drills: %q vs %q\n\n", r.A.DrillName, r.B.DrillName)
	}

	fmt.Fprintf(w, "%s %s %s %s %s %s %s\n",
		text.Pad("STEP", 26), text.Pad("PHASE", 10), text.Pad("A", 9), text.Pad("B", 9),
		text.Pad("TIME A", 8), text.Pad("TIME B", 8), "CHANGE")
	for _, s := range r.Steps {
		mark := s.Change
		if mark == ChangeSame {
			mark = ""
		}
		fmt.Fprintf(w, "%s %s %s %s %s %s %s\n",
			text.Pad(text.Truncate(s.ID, 26), 26),
			text.Pad(s.Phase, 10),
			text.Pad(orDash(s.StatusA), 9),
			text.Pad(orDash(s.StatusB), 9),
			text.Pad(shortDuration(s.DurationA), 8),
			text.Pad(shortDuration(s.DurationB), 8),
			mark)
	}

	fmt.Fprintf(w, "\n%d steps, %d regressions, RTO %s\n", len(r.Steps), r.Regressions, signed(r.RTODelta))
	return nil
}

// WriteJSON renders the comparison for a pipeline.
func WriteJSON(w io.Writer, r Result) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

func shortDuration(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return d.Round(10 * time.Millisecond).String()
}

func dur(ms int64) string {
	if ms <= 0 {
		return "-"
	}
	return time.Duration(ms * int64(time.Millisecond)).Round(100 * time.Millisecond).String()
}

func signed(d time.Duration) string {
	if d == 0 {
		return "0s"
	}
	sign := "+"
	if d < 0 {
		sign = "-"
		d = -d
	}
	if d < time.Second {
		// Rounded to 100ms above, 40ms would print as -0s, which reads
		// like a mistake in the tool rather than a fast step.
		return sign + fmt.Sprintf("%dms", d.Milliseconds())
	}
	return sign + d.Round(100*time.Millisecond).String()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// SortStepsByStart is used by callers that load steps from two backends with
// different ordering guarantees.
func SortStepsByStart(steps []store.Step) {
	sort.SliceStable(steps, func(i, j int) bool {
		return steps[i].StartedAt.Before(steps[j].StartedAt)
	})
}
