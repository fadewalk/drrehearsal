package bundle

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/signature"
	"github.com/fadewalk/drrehearsal/internal/spec"
	"github.com/fadewalk/drrehearsal/internal/store"
)

func buildEvidence(t *testing.T, dir string) string {
	t.Helper()
	w, err := evidence.NewWriter(dir, "run-1", "drill-x")
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"switch", "verify"} {
		if _, err := w.Append(spec.Step{ID: id, Phase: spec.PhaseSwitch},
			spec.Target{Executor: "local"}, executor.Result{Stdout: "ok", ExitCode: 0}, "passed", nil); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	return w.Dir()
}

func TestBundleCarriesReportManifestAndSignature(t *testing.T) {
	dir := t.TempDir()
	evDir := buildEvidence(t, filepath.Join(dir, "evidence"))
	privPEM, _, err := signature.Generate()
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := signature.LoadPrivate(privPEM)
	f, err := signature.Sign(evDir, "run-1", "alice", priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signature.Write(evDir, f); err != nil {
		t.Fatal(err)
	}

	run := store.Run{
		ID: "run-1", DrillName: "drill-x", Status: "passed",
		StartedAt: time.Now().Add(-time.Minute), FinishedAt: time.Now(),
		RTOMs: 900, Total: 2, Passed: 2, EvidenceDir: evDir,
	}
	steps := []store.Step{
		{RunID: "run-1", StepID: "switch", Phase: "switch", Status: "passed", DurationMs: 600},
		{RunID: "run-1", StepID: "verify", Phase: "verify", Status: "passed", DurationMs: 300},
	}

	out := filepath.Join(dir, "bundle.zip")
	m, err := Write(Options{Out: out, Run: run, Steps: steps, EvidenceDir: evDir, Version: "test"})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if m.Records != 2 || m.Head == "" {
		t.Fatalf("manifest records/head = %d %q", m.Records, m.Head)
	}
	if m.Signature == nil || m.Signature.Signer != "alice" {
		t.Fatalf("manifest signature = %+v", m.Signature)
	}

	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = raw
	}
	for _, want := range []string{"README.txt", "report.txt", "report.html", "verify.sh", "SHA256SUMS", "manifest.json", "evidence/000-switch.json"} {
		if _, ok := files[want]; !ok {
			t.Fatalf("%s missing from bundle (have %v)", want, keys(files))
		}
	}
	if !strings.Contains(string(files["report.txt"]), "drill-x") {
		t.Fatal("report does not mention the drill")
	}

	// Every digest in SHA256SUMS must match the actual member.
	for _, line := range strings.Split(strings.TrimSpace(string(files["SHA256SUMS"])), "\n") {
		sum, name, ok := strings.Cut(line, "  ")
		if !ok {
			t.Fatalf("bad sums line %q", line)
		}
		raw, ok := files[name]
		if !ok {
			t.Fatalf("sums mention %s which is not in the zip", name)
		}
		got := sha256.Sum256(raw)
		if hex.EncodeToString(got[:]) != sum {
			t.Fatalf("%s digest mismatch", name)
		}
	}

	var manifest Manifest
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.RunID != "run-1" || manifest.Records != 2 {
		t.Fatalf("manifest = %+v", manifest)
	}
}

func TestBundleRefusesBrokenSignature(t *testing.T) {
	dir := t.TempDir()
	evDir := buildEvidence(t, filepath.Join(dir, "evidence"))
	privPEM, _, _ := signature.Generate()
	priv, _ := signature.LoadPrivate(privPEM)
	f, _ := signature.Sign(evDir, "run-1", "alice", priv)
	if _, err := signature.Write(evDir, f); err != nil {
		t.Fatal(err)
	}
	// Truncate the chain after signing: the bundle must not pretend it is ok.
	if err := os.Remove(filepath.Join(evDir, "001-verify.json")); err != nil {
		t.Fatal(err)
	}
	_, err := Write(Options{Out: filepath.Join(dir, "b.zip"), Run: store.Run{ID: "run-1"}, EvidenceDir: evDir})
	if err == nil || !strings.Contains(err.Error(), "broken signature") {
		t.Fatalf("err = %v, want broken signature refusal", err)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
