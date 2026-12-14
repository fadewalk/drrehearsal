package approval

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fadewalk/drrehearsal/internal/signature"
)

func key(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	privPEM, _, err := signature.Generate()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := signature.LoadPrivate(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	return priv
}

func ticket(t *testing.T, path, step string, now time.Time) Ticket {
	t.Helper()
	tt, err := NewTicket(path, "drill.yaml", step, "Switch traffic", "文总", 2*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	return tt
}

func TestSignVerifyRoundTrip(t *testing.T) {
	dir := t.TempDir()
	drill := filepath.Join(dir, "drill.yaml")
	if err := os.WriteFile(drill, []byte("kind: Drill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	tk := ticket(t, drill, "switch", now)
	s, err := Sign(tk, "alice", key(t), now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := Digest(drill)
	fp, err := Verify(s, digest, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(fp) != 16 {
		t.Fatalf("fingerprint %q", fp)
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	dir := t.TempDir()
	drill := filepath.Join(dir, "drill.yaml")
	os.WriteFile(drill, []byte("kind: Drill\n"), 0o644)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	tk := ticket(t, drill, "switch", now)
	s, _ := Sign(tk, "alice", key(t), now)
	digest, _ := Digest(drill)

	s.Approver = "bob"
	if _, err := Verify(s, digest, now); err == nil {
		t.Fatal("a renamed approver must not verify")
	}
}

func TestVerifyRejectsOtherDigestAndExpired(t *testing.T) {
	dir := t.TempDir()
	drill := filepath.Join(dir, "drill.yaml")
	os.WriteFile(drill, []byte("kind: Drill\n"), 0o644)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	tk := ticket(t, drill, "switch", now)
	s, _ := Sign(tk, "alice", key(t), now)
	digest, _ := Digest(drill)

	if _, err := Verify(s, strings.Repeat("0", 64), now); err == nil {
		t.Fatal("a ticket for another drill file must not verify")
	}
	if _, err := Verify(s, digest, now.Add(3*time.Hour)); err == nil {
		t.Fatal("an expired ticket must not verify")
	}
}

func TestLoadSetNeedsTrustAndRejectsDuplicates(t *testing.T) {
	dir := t.TempDir()
	drill := filepath.Join(dir, "drill.yaml")
	os.WriteFile(drill, []byte("kind: Drill\n"), 0o644)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	digest, _ := Digest(drill)
	tk := ticket(t, drill, "switch", now)

	a := filepath.Join(dir, "a.json")
	b := filepath.Join(dir, "b.json")
	sa, _ := Sign(tk, "alice", key(t), now)
	sb, _ := Sign(tk, "alice", key(t), now.Add(time.Minute))
	WriteFile(a, sa)
	WriteFile(b, sb)

	if _, err := LoadSet([]string{a}, digest, nil, now); err == nil {
		t.Fatal("no trust list must be refused")
	}

	trust := Trust{"alice": func() string {
		fp, _ := Verify(sa, digest, now)
		return fp
	}()}
	// Same name twice, even with a different key, is one person wearing two
	// hats in the record.
	if _, err := LoadSet([]string{a, b}, digest, trust, now); err == nil {
		t.Fatal("duplicate approver must be refused")
	}

	trust["alice"] = "0000000000000000"
	if _, err := LoadSet([]string{a}, digest, trust, now); err == nil {
		t.Fatal("a fingerprint mismatch must be refused")
	}
}

func TestSetTakeConsumesOnce(t *testing.T) {
	dir := t.TempDir()
	drill := filepath.Join(dir, "drill.yaml")
	os.WriteFile(drill, []byte("kind: Drill\n"), 0o644)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	digest, _ := Digest(drill)
	tk := ticket(t, drill, "switch", now)

	sa, _ := Sign(tk, "alice", key(t), now)
	sb, _ := Sign(tk, "bob", key(t), now.Add(time.Minute))
	fpA, _ := Verify(sa, digest, now)
	fpB, _ := Verify(sb, digest, now)
	aPath := filepath.Join(dir, "a.json")
	bPath := filepath.Join(dir, "b.json")
	WriteFile(aPath, sa)
	WriteFile(bPath, sb)
	set, err := LoadSet([]string{aPath, bPath}, digest,
		Trust{"alice": fpA, "bob": fpB}, now)
	if err != nil {
		t.Fatal(err)
	}
	if set.Count("switch") != 2 {
		t.Fatalf("count = %d", set.Count("switch"))
	}
	first, ok := set.Take("switch")
	if !ok || first.Approver != "alice" {
		t.Fatalf("first = %+v ok=%v", first.Approver, ok)
	}
	second, ok := set.Take("switch")
	if !ok || second.Approver != "bob" {
		t.Fatalf("second = %+v ok=%v", second.Approver, ok)
	}
	if _, ok := set.Take("switch"); ok {
		t.Fatal("an approval must not be reused")
	}
}

func TestLoadTrustParsesPrefixAndRejectsShort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "approvers.txt")
	os.WriteFile(path, []byte("# board\n\nalice SHA256:0123456789abcdef\nbob 0123456789ABCDEF\n"), 0o644)
	tr, err := LoadTrust(path)
	if err != nil {
		t.Fatal(err)
	}
	if tr["alice"] != "0123456789abcdef" || tr["bob"] != "0123456789abcdef" {
		t.Fatalf("trust = %v", tr)
	}
	os.WriteFile(path, []byte("alice abc\n"), 0o644)
	if _, err := LoadTrust(path); err == nil {
		t.Fatal("a short fingerprint must be refused")
	}
}

func TestSameKeyCannotWearTwoNames(t *testing.T) {
	dir := t.TempDir()
	drill := filepath.Join(dir, "drill.yaml")
	os.WriteFile(drill, []byte("kind: Drill\n"), 0o644)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	digest, _ := Digest(drill)
	tk := ticket(t, drill, "switch", now)

	priv := key(t)
	sa, _ := Sign(tk, "alice", priv, now)
	sb, _ := Sign(tk, "bob", priv, now.Add(time.Minute))
	fp, _ := Verify(sa, digest, now)
	aPath := filepath.Join(dir, "a.json")
	bPath := filepath.Join(dir, "b.json")
	WriteFile(aPath, sa)
	WriteFile(bPath, sb)

	if _, err := LoadSet([]string{aPath, bPath}, digest, Trust{"alice": fp, "bob": fp}, now); err == nil {
		t.Fatal("one key under two names must be refused")
	}
}
