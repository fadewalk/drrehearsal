package attest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// The PAE test vector from the DSSE specification.
func TestPAEMatchesSpecVector(t *testing.T) {
	got := string(PAE("http://example.com/HelloWorld", []byte("hello world")))
	want := "DSSEv1 29 http://example.com/HelloWorld 11 hello world"
	if got != want {
		t.Fatalf("PAE = %q, want %q", got, want)
	}
}

func sample() Statement {
	return Statement{
		Type:          StatementType,
		Subject:       []Subject{{Name: "drrehearsal-run/abc", Digest: map[string]string{"sha256": "deadbeef"}}},
		PredicateType: PredicateType,
		Predicate: Predicate{
			RunID:     "abc",
			DrillName: "site-switch",
			Status:    "passed",
			Chain:     Chain{Records: 3, Head: "deadbeef", Algorithm: "sha256"},
		},
	}
}

func TestSignVerifyRoundTrip(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	env, err := Sign(sample(), "key-1", priv)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	st, parsed, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed == nil {
		t.Fatal("envelope not detected")
	}
	if st.Predicate.RunID != "abc" {
		t.Fatalf("statement lost: %+v", st)
	}
	got, err := Verify(*parsed, pub)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got.Subject[0].Digest["sha256"] != "deadbeef" {
		t.Fatalf("subject lost: %+v", got.Subject)
	}
}

func TestVerifyRejectsTamperingAndWrongKey(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	env, _ := Sign(sample(), "key-1", priv)

	if _, err := Verify(env, otherPub); err == nil {
		t.Fatal("verified with the wrong key")
	}

	// Rewrite the payload (a different run id) and keep the old signature.
	payload, _ := base64.StdEncoding.DecodeString(env.Payload)
	tampered := strings.Replace(string(payload), `"abc"`, `"xyz"`, 1)
	env.Payload = base64.StdEncoding.EncodeToString([]byte(tampered))
	if _, err := Verify(env, pub); err == nil {
		t.Fatal("verified a tampered payload")
	}
}

func TestParsePlainStatement(t *testing.T) {
	raw, _ := json.Marshal(sample())
	st, env, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if env != nil {
		t.Fatal("plain statement reported as an envelope")
	}
	if st.PredicateType != PredicateType {
		t.Fatalf("predicateType = %q", st.PredicateType)
	}
}
