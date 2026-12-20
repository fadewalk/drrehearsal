package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRunMetaSegmentsAndFreshnessQueries(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	newRun := func(id, status string, at time.Time) Run {
		return Run{ID: id, DrillName: "site-switch", Status: status, StartedAt: at, FinishedAt: at.Add(time.Minute), EvidenceDir: "/tmp/ev/" + id}
	}
	for _, r := range []Run{
		newRun("run-failed", "failed", base),
		newRun("run-pass-1", "passed", base.Add(24*time.Hour)),
		newRun("run-pass-2", "passed", base.Add(48*time.Hour)),
	} {
		if err := s.CreateRun(r); err != nil {
			t.Fatalf("create: %v", err)
		}
		if err := s.FinishRun(r); err != nil {
			t.Fatalf("finish: %v", err)
		}
	}

	latest, ok, err := s.LatestRun("site-switch")
	if err != nil || !ok || latest.ID != "run-pass-2" {
		t.Fatalf("LatestRun = %v, %v, %v", latest.ID, ok, err)
	}
	passed, ok, err := s.LatestPassedRun("site-switch")
	if err != nil || !ok || passed.ID != "run-pass-2" {
		t.Fatalf("LatestPassedRun = %v, %v, %v", passed.ID, ok, err)
	}
	later, ok, err := s.LaterPassedRun("site-switch", base.Add(24*time.Hour))
	if err != nil || !ok || later.ID != "run-pass-2" {
		t.Fatalf("LaterPassedRun = %v, %v, %v", later.ID, ok, err)
	}
	if _, ok, _ := s.LaterPassedRun("site-switch", base.Add(48*time.Hour)); ok {
		t.Fatal("LaterPassedRun found a run that is not later")
	}

	segs := []Segment{{Name: "prepare", DurationMs: 1200}, {Name: "authorize", DurationMs: 4000, TargetMs: 5000}, {Name: "switch", DurationMs: 200}, {Name: "verify", DurationMs: 300, TargetMs: 500}}
	if err := s.SetSegments("run-pass-2", segs); err != nil {
		t.Fatalf("set segments: %v", err)
	}
	gotSegs, err := s.GetSegments("run-pass-2")
	if err != nil || len(gotSegs) != 4 || gotSegs[1].TargetMs != 5000 {
		t.Fatalf("segments = %+v, %v", gotSegs, err)
	}

	meta := RunMeta{
		Confidence: "high", Assumptions: []string{"a1", "a2"},
		Compliance:     []Compliance{{Framework: "EU DORA", Level: "Art. 25"}},
		RTOObjectiveMs: 90000, RPOObjectiveMs: 5000,
	}
	if err := s.SetRunMeta("run-pass-2", meta); err != nil {
		t.Fatalf("set meta: %v", err)
	}
	gotMeta, err := s.GetRunMeta("run-pass-2")
	if err != nil || gotMeta.Confidence != "high" || len(gotMeta.Assumptions) != 2 || len(gotMeta.Compliance) != 1 || gotMeta.RTOObjectiveMs != 90000 {
		t.Fatalf("meta = %+v, %v", gotMeta, err)
	}
	empty, err := s.GetRunMeta("run-pass-1")
	if err != nil || empty.Confidence != "" {
		t.Fatalf("missing meta = %+v, %v", empty, err)
	}
}
