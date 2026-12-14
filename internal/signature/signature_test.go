package signature

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"

	"github.com/fadewalk/drrehearsal/internal/evidence"
	"github.com/fadewalk/drrehearsal/internal/executor"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

func makeChain(t *testing.T, dir string, steps int) string {
	t.Helper()
	w, err := evidence.NewWriter(dir, "run-1", "drill-x")
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	for i := 0; i < steps; i++ {
		if _, err := w.Append(spec.Step{ID: "s" + string(rune('a'+i)), Phase: spec.PhaseSwitch},
			spec.Target{Executor: "local"}, executor.Result{Stdout: "ok"}, "passed", nil); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	return w.Dir()
}

func TestSignAndVerify(t *testing.T) {
	dir := makeChain(t, t.TempDir(), 3)

	privPEM, pubPEM, err := Generate()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	priv, err := LoadPrivate(privPEM)
	if err != nil {
		t.Fatalf("load private: %v", err)
	}
	pub, err := LoadPublic(pubPEM)
	if err != nil {
		t.Fatalf("load public: %v", err)
	}

	f, err := Sign(dir, "run-1", "alice", priv)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if f.Records != 3 {
		t.Fatalf("records = %d, want 3", f.Records)
	}
	if _, err := Write(dir, f); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, name := range []string{FileName, FileName + ".manifest", FileName + ".bin", FileName + ".pub"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
	}

	got, err := Read(dir)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	v, err := Check(dir, got, pub)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Signer != "alice" || v.Records != 3 || v.Head != f.Head {
		t.Fatalf("verified = %+v", v)
	}

	// Self-consistency only: still passes, but must not be described as
	// identity-verified by the caller.
	if _, err := Check(dir, got, nil); err != nil {
		t.Fatalf("self check: %v", err)
	}
}

func TestCheckDetectsTamperAndTruncation(t *testing.T) {
	dir := makeChain(t, t.TempDir(), 3)
	privPEM, _, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := LoadPrivate(privPEM)
	f, err := Sign(dir, "run-1", "alice", priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, f); err != nil {
		t.Fatal(err)
	}

	// Edit a record in the middle: the chain check inside Check must catch it
	// even though the head hash still matches the signature.
	raw, err := os.ReadFile(filepath.Join(dir, "001-sb.json"))
	if err != nil {
		t.Fatal(err)
	}
	tampered := []byte(string(raw)[:len(raw)-2] + "9}")
	if err := os.WriteFile(filepath.Join(dir, "001-sb.json"), tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(dir, f, nil); err == nil {
		t.Fatal("tampered record accepted")
	}

	// Sign a 3-record chain, then delete the last record: count and head
	// no longer match what the signature covers.
	dir3 := makeChain(t, t.TempDir(), 3)
	priv3PEM, _, _ := Generate()
	priv3, _ := LoadPrivate(priv3PEM)
	f3, err := Sign(dir3, "run-1", "alice", priv3)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir3, "002-sc.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(dir3, f3, nil); err == nil {
		t.Fatal("truncated chain accepted")
	}
}

func TestSignRefusesBrokenChain(t *testing.T) {
	dir := makeChain(t, t.TempDir(), 2)
	raw, err := os.ReadFile(filepath.Join(dir, "000-sa.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "000-sa.json"), append(raw[:len(raw)-2], '9', '}'), 0o644); err != nil {
		t.Fatal(err)
	}
	privPEM, _, _ := Generate()
	priv, _ := LoadPrivate(privPEM)
	if _, err := Sign(dir, "run-1", "alice", priv); err == nil {
		t.Fatal("signed a chain that does not verify")
	}
}

func TestCheckRejectsWrongKey(t *testing.T) {
	dir := makeChain(t, t.TempDir(), 2)
	privPEM, _, _ := Generate()
	priv, _ := LoadPrivate(privPEM)
	f, err := Sign(dir, "run-1", "alice", priv)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPEM, _ := Generate()
	other, err := LoadPublic(otherPEM)
	if err != nil {
		t.Fatalf("load other public: %v", err)
	}
	if _, err := Check(dir, f, other); err == nil {
		t.Fatal("signature verified with the wrong key")
	}
}

func TestFingerprintIsStableAndShort(t *testing.T) {
	_, pubPEM, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := LoadPublic(pubPEM)
	if err != nil {
		t.Fatal(err)
	}
	fp := Fingerprint(pub)
	if len(fp) != 16 {
		t.Fatalf("fingerprint %q length %d", fp, len(fp))
	}
	if Fingerprint(pub) != fp {
		t.Fatal("fingerprint not deterministic")
	}
	if Fingerprint(ed25519.PublicKey(make([]byte, 32))) == fp {
		t.Fatal("different keys share a fingerprint")
	}
}
