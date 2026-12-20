package engine

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

const segmentDrill = `
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: segmented
spec:
  targets:
    sh:
      executor: local
  objectives:
    rto: 5s
    rtoSegments:
      authorize: 200ms
      switch: 5s
      verify: 5s
  steps:
    - id: switch
      name: switch
      target: sh
      phase: switch
      risk: high
      approval: true
      run: sleep 0.05 && echo switched
    - id: verify
      name: verify
      target: sh
      phase: verify
      run: sleep 0.05 && echo 200
      expect:
        equals: "200"
`

func TestSegmentsAddUpToRTOAndCarryTargets(t *testing.T) {
	var out bytes.Buffer
	approver := func(s spec.Step, i, total int) (Approval, bool, error) {
		time.Sleep(60 * time.Millisecond)
		return Approval{By: "alice", Via: "terminal", At: time.Now()}, true, nil
	}
	e := New(Options{EvidenceRoot: t.TempDir(), Out: &out, Approve: approver})
	sum, err := e.Run(context.Background(), mustParse(t, segmentDrill))
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out.String())
	}
	if !sum.Passed() {
		t.Fatalf("status = %s\n%s", sum.Status, out.String())
	}
	if len(sum.Segments) != 4 {
		t.Fatalf("segments = %d, want 4: %+v", len(sum.Segments), sum.Segments)
	}
	byName := map[string]Segment{}
	var total time.Duration
	for _, s := range sum.Segments {
		byName[s.Name] = s
		total += s.Duration
	}
	if byName[spec.SegmentAuthorize].Duration < 50*time.Millisecond {
		t.Fatalf("authorize = %v, want ≥50ms", byName[spec.SegmentAuthorize].Duration)
	}
	if byName[spec.SegmentSwitch].Duration < 40*time.Millisecond {
		t.Fatalf("switch = %v, want ≥40ms", byName[spec.SegmentSwitch].Duration)
	}
	if byName[spec.SegmentVerify].Duration < 40*time.Millisecond {
		t.Fatalf("verify = %v, want ≥40ms", byName[spec.SegmentVerify].Duration)
	}
	if got := byName[spec.SegmentAuthorize].Target; got != 200*time.Millisecond {
		t.Fatalf("authorize target = %v, want 200ms", got)
	}
	if got := byName[spec.SegmentPrepare].Target; got != 0 {
		t.Fatalf("prepare target = %v, want 0 (unset)", got)
	}
	// authorize + switch + verify is the RTO; prepare sits before the clock.
	within := byName[spec.SegmentAuthorize].Duration + byName[spec.SegmentSwitch].Duration + byName[spec.SegmentVerify].Duration
	diff := sum.RTO - within
	if diff < 0 {
		diff = -diff
	}
	if diff > 10*time.Millisecond {
		t.Fatalf("segments %v + %v + %v != RTO %v (diff %v)",
			byName[spec.SegmentAuthorize].Duration, byName[spec.SegmentSwitch].Duration,
			byName[spec.SegmentVerify].Duration, sum.RTO, diff)
	}
	if total < sum.RTO {
		t.Fatalf("segments total %v < RTO %v", total, sum.RTO)
	}
}
