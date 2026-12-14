package executor

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// newTestKey returns a fresh signer and its wire-format public key.
func newTestKey(t *testing.T) (ssh.PublicKey, string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("wrap key: %v", err)
	}
	return sshPub, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}

func TestHostKeyCallbackInsecure(t *testing.T) {
	cb, policy, err := hostKeyCallback(spec.Target{InsecureSkipHostKey: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if policy != "insecure-skipped" {
		t.Fatalf("policy should be visible in evidence, got %q", policy)
	}
	// The escape hatch must actually skip, not fail closed.
	if err := cb("", nil, nil); err != nil {
		t.Fatalf("insecure callback should accept anything: %v", err)
	}
}

func TestHostKeyCallbackPinnedFingerprint(t *testing.T) {
	pub, _ := newTestKey(t)
	want := ssh.FingerprintSHA256(pub)

	cb, policy, err := hostKeyCallback(spec.Target{HostKeyFingerprint: want})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(policy, "pinned:") {
		t.Fatalf("policy should record the pin, got %q", policy)
	}
	if err := cb("host", nil, pub); err != nil {
		t.Fatalf("matching key rejected: %v", err)
	}

	other, _ := newTestKey(t)
	if err := cb("host", nil, other); err == nil {
		t.Fatal("a different host key must be rejected")
	} else if !strings.Contains(err.Error(), "host key mismatch") {
		t.Fatalf("error should name the mismatch, got %v", err)
	}
}

func TestHostKeyCallbackMissingKnownHosts(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "known_hosts")

	_, _, err := hostKeyCallback(spec.Target{KnownHostsFile: missing})
	if err == nil {
		t.Fatal("expected an error for a missing known_hosts")
	}
	// The message has to tell an operator how to fix it, not just fail.
	if !strings.Contains(err.Error(), "ssh-keyscan") {
		t.Fatalf("error should suggest ssh-keyscan, got %v", err)
	}
}

func TestHostKeyCallbackKnownHosts(t *testing.T) {
	pub, line := newTestKey(t)
	path := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(path, []byte("example.com "+line+"\n"), 0o600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}

	cb, policy, err := hostKeyCallback(spec.Target{KnownHostsFile: path})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(policy, "known_hosts:") {
		t.Fatalf("policy should name the file, got %q", policy)
	}

	addr := &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 22}
	if err := cb("example.com:22", addr, pub); err != nil {
		t.Fatalf("known host rejected: %v", err)
	}

	// Same host name, different key: the exact case a MITM produces.
	other, _ := newTestKey(t)
	if err := cb("example.com:22", addr, other); err == nil {
		t.Fatal("a mismatched key for a known host must be rejected")
	}

	// Unknown host: refused rather than trusted on first use.
	unknown := &net.TCPAddr{IP: net.ParseIP("10.0.0.2"), Port: 22}
	if err := cb("other.example.com:22", unknown, pub); err == nil {
		t.Fatal("an unknown host must be refused, never trusted on first use")
	}
}

func TestSSHRequiresAnAuthMethod(t *testing.T) {
	if _, err := sshAuth(spec.Target{Host: "h", User: "u"}); err == nil {
		t.Fatal("expected an error when no password or key is configured")
	}
}
