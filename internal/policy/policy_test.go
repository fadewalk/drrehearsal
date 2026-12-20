package policy

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/engine"
	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/store"
)

const testDrill = `apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: site-switch
  title: Site switch
spec:
  targets:
    sh:
      executor: local
  objectives:
    rto: 30s
  steps:
    - id: sw
      name: switch
      target: sh
      phase: switch
      run: echo switched
    - id: vf
      name: verify
      target: sh
      phase: verify
      run: echo 200
      expect:
        equals: "200"
`

func mustDrill(t *testing.T, raw string) *spec.Drill {
	t.Helper()
	d, err := spec.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse drill: %v", err)
	}
	return d
}

func findingsByRule(res Result) map[string]Finding {
	out := map[string]Finding{}
	for _, f := range res.Findings {
		out[f.Rule] = f
	}
	return out
}

func TestEvaluateDefaultGate(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	evRoot := t.TempDir()
	evRoot, _ = filepath.EvalSymlinks(evRoot)
	d := mustDrill(t, testDrill)
	e := engine.New(engine.Options{Store: st, EvidenceRoot: evRoot, AutoApprove: true})
	sum, err := e.Run(context.Background(), d)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if sum.Status != engine.StatusPassed {
		t.Fatalf("run status = %s, want passed", sum.Status)
	}

	evalAt := time.Now().Add(time.Hour)
	res, err := Evaluate(st, d, Default(), evalAt)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !res.OK() {
		t.Fatalf("default gate failed: %+v", res.Findings)
	}
	byRule := findingsByRule(res)
	for _, rule := range []string{"minPassed", "latestMustPass", "mustMeetObjective", "requireVerify"} {
		if f, ok := byRule[rule]; !ok || !f.OK {
			t.Fatalf("rule %s = %+v, want present and ok", rule, f)
		}
	}
	if _, ok := byRule["requireSigned"]; ok {
		t.Fatal("requireSigned must be omitted unless the policy asks for it")
	}
	if res.EvidenceRun != sum.RunID {
		t.Fatalf("evidence run = %q, want %q", res.EvidenceRun, sum.RunID)
	}

	// Unsigned evidence fails requireSigned, and signing turns it green.
	signed := Default()
	signed.Rules.RequireSigned = true
	res, err = Evaluate(st, d, signed, evalAt)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if f := findingsByRule(res)["requireSigned"]; f.OK || !strings.Contains(f.Detail, "no signature") {
		t.Fatalf("unsigned requireSigned = %+v", f)
	}
	privPEM, _, err := signature.Generate()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	priv, err := signature.LoadPrivate(privPEM)
	if err != nil {
		t.Fatalf("load key: %v", err)
	}
	evDir := sum.EvidenceDir
	sig, err := signature.Sign(evDir, sum.RunID, "alice", priv)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if _, err := signature.Write(evDir, sig); err != nil {
		t.Fatalf("write signature: %v", err)
	}
	res, err = Evaluate(st, d, signed, evalAt)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !res.OK() {
		t.Fatalf("signed gate failed: %+v", res.Findings)
	}
	if f := findingsByRule(res)["requireSigned"]; !strings.Contains(f.Detail, "signed by alice") {
		t.Fatalf("signed detail = %q", f.Detail)
	}

	// A drill without guards fails requireGuards.
	guarded := Default()
	guarded.Rules.RequireGuards = true
	res, err = Evaluate(st, d, guarded, evalAt)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if f := findingsByRule(res)["requireGuards"]; f.OK {
		t.Fatalf("requireGuards should fail without guards: %+v", f)
	}

	// A newer failing run makes the latest run red even though a pass exists.
	failedAt := evalAt.Add(-30 * time.Minute)
	if err := st.CreateRun(store.Run{ID: "run-fail", DrillName: d.Metadata.Name, Status: "running", StartedAt: failedAt}); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := st.FinishRun(store.Run{ID: "run-fail", Status: "failed", StartedAt: failedAt, FinishedAt: failedAt.Add(time.Minute)}); err != nil {
		t.Fatalf("finish run: %v", err)
	}
	res, err = Evaluate(st, d, Default(), evalAt)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if f := findingsByRule(res)["latestMustPass"]; f.OK || !strings.Contains(f.Detail, "run-fail") {
		t.Fatalf("latestMustPass = %+v", f)
	}
	if res.OK() {
		t.Fatal("gate should fail when the latest run failed")
	}
	if len(res.Failed()) != 1 || res.Failed()[0].Rule != "latestMustPass" {
		t.Fatalf("failed = %+v", res.Failed())
	}

	// After the window passes with no new runs, nothing counts as evidence.
	res, err = Evaluate(st, d, Default(), evalAt.Add(40*24*time.Hour))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if res.RunsInWindow != 0 || res.EvidenceRun != "" {
		t.Fatalf("window should be empty: %+v", res)
	}
	if f := findingsByRule(res)["minPassed"]; f.OK {
		t.Fatalf("minPassed should fail on an empty window: %+v", f)
	}
}

func TestEvaluateRTOObjectives(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	r := store.Run{
		ID: "run-slow", DrillName: "slow-drill", Status: "running",
		StartedAt: now.Add(-2 * time.Hour),
	}
	if err := st.CreateRun(r); err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt, r.RTOMs = "passed", now.Add(-time.Hour), 5000
	if err := st.FinishRun(r); err != nil {
		t.Fatal(err)
	}
	d := mustDrill(t, `apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: slow-drill
spec:
  targets:
    sh:
      executor: local
  objectives:
    rto: 2s
  steps:
    - id: sw
      target: sh
      phase: switch
      run: echo switch
`)
	res, err := Evaluate(st, d, Default(), now)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	byRule := findingsByRule(res)
	if f := byRule["mustMeetObjective"]; f.OK || !strings.Contains(f.Detail, "5s") || !strings.Contains(f.Detail, "2s") {
		t.Fatalf("mustMeetObjective = %+v", f)
	}
	if f := byRule["requireVerify"]; f.OK {
		t.Fatalf("requireVerify should fail without verify steps: %+v", f)
	}

	// maxRTO is an absolute cap; 10s clears a 5s run even though the drill
	// objective (2s) still fails.
	p := Default()
	p.Rules.MaxRTO = "10s"
	p.Rules.MustMeetObjective = boolPtr(false)
	p.Rules.RequireVerify = boolPtr(false)
	res, err = Evaluate(st, d, p, now)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if f := findingsByRule(res)["maxRTO"]; !f.OK {
		t.Fatalf("maxRTO = %+v", f)
	}
	p.Rules.MaxRTO = "1s"
	res, err = Evaluate(st, d, p, now)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if f := findingsByRule(res)["maxRTO"]; f.OK {
		t.Fatalf("maxRTO 1s should fail a 5s run: %+v", f)
	}
}

func TestParsePolicyIsStrict(t *testing.T) {
	raw := `apiVersion: drrehearsal.dev/v1alpha1
kind: Policy
metadata:
  name: prod-gate
rules:
  window: 14d
  minPassed: 2
  requireSigned: true
  maxRTO: 10m
`
	p, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.Metadata.Name != "prod-gate" || p.Rules.MinPassed != 2 || !p.Rules.RequireSigned {
		t.Fatalf("policy = %+v", p)
	}

	if _, err := Parse([]byte(strings.Replace(raw, "requireSigned", "requireSign", 1))); err == nil {
		t.Fatal("unknown rule name must be rejected")
	}
	if _, err := Parse([]byte(strings.Replace(raw, "window: 14d", "window: soon", 1))); err == nil {
		t.Fatal("bad window must be rejected")
	}
	unnamed := strings.Replace(raw, "  name: prod-gate\n", "", 1)
	p, err = Parse([]byte(unnamed))
	if err != nil {
		t.Fatalf("parse unnamed: %v", err)
	}
	if p.Metadata.Name != "policy" {
		t.Fatalf("unnamed policy got name %q, want default", p.Metadata.Name)
	}
}

func boolPtr(b bool) *bool { return &b }
