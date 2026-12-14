package cli

import (
	"os"
	"testing"
)

func TestParseTokens(t *testing.T) {
	m, err := parseTokens([]string{"viewer:" + "viewer-token-0123456", "auditor:auditor-token-0123456"})
	if err != nil {
		t.Fatal(err)
	}
	if m["viewer-token-0123456"] != "viewer" || m["auditor-token-0123456"] != "auditor" {
		t.Fatalf("map = %v", m)
	}
	for _, bad := range []string{"viewer:short", "owner:0123456789abcdef", "missingcolon", "viewer:"} {
		if _, err := parseTokens([]string{bad}); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	if _, err := parseTokens([]string{"viewer:viewer-token-0123456", "auditor:viewer-token-0123456"}); err == nil {
		t.Fatal("the same token for two roles must be refused")
	}
}

func TestLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8088", "localhost:8088", "[::1]:8088"} {
		if !loopback(addr) {
			t.Fatalf("%s should be loopback", addr)
		}
	}
	for _, addr := range []string{"0.0.0.0:8088", ":8088", "192.168.1.5:8088"} {
		if loopback(addr) {
			t.Fatalf("%s should not be loopback", addr)
		}
	}
}

func TestLoadTokenFile(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/tokens"
	if err := os.WriteFile(path, []byte("# board\nviewer viewer-token-0123456\nauditor auditor-token-0123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := loadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := parseTokens(out)
	if err != nil {
		t.Fatal(err)
	}
	if m["viewer-token-0123456"] != "viewer" || m["auditor-token-0123456"] != "auditor" {
		t.Fatalf("map = %v", m)
	}
	if err := os.WriteFile(path, []byte("viewer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokenFile(path); err == nil {
		t.Fatal("a malformed line must be refused")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokenFile(path); err == nil {
		t.Fatal("a token file readable by other users must be refused")
	}
}
