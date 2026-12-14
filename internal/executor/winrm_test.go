package executor

import (
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

func TestPowerShellScriptSurvivesEncoding(t *testing.T) {
	// The three things that break naive command-line quoting: quotes inside
	// quotes, newlines, and non-ASCII text.
	script := "Write-Host \"primary was 'db01'\"\nif (-not $ok) { exit 3 }\nWrite-Host 切换完成 — ✓"

	wrapped := encodeScript(script)
	const marker = "-EncodedCommand "
	i := strings.Index(wrapped, marker)
	if i < 0 {
		t.Fatalf("wrapper must use -EncodedCommand: %s", wrapped)
	}

	raw, err := base64.StdEncoding.DecodeString(wrapped[i+len(marker):])
	if err != nil {
		t.Fatalf("payload is not valid base64: %v", err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("UTF-16LE payload must have an even length, got %d", len(raw))
	}

	units := make([]uint16, 0, len(raw)/2)
	for k := 0; k < len(raw); k += 2 {
		units = append(units, uint16(raw[k])|uint16(raw[k+1])<<8)
	}
	got := string(utf16.Decode(units))

	if got != script {
		t.Fatalf("script did not survive the round trip:\nwant %q\ngot  %q", script, got)
	}
}

func TestPowerShellWrapperFlags(t *testing.T) {
	wrapped := encodeScript("Get-Service")
	for _, flag := range []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy Bypass"} {
		if !strings.Contains(wrapped, flag) {
			t.Fatalf("wrapper should pass %s so a drill behaves like an unattended run", flag)
		}
	}
}

func TestWinRMDefaultPort(t *testing.T) {
	cases := []struct {
		name string
		t    spec.Target
		want int
	}{
		{"http", spec.Target{}, 5985},
		{"https", spec.Target{HTTPS: true}, 5986},
		{"explicit wins", spec.Target{HTTPS: true, Port: 8443}, 8443},
	}
	for _, c := range cases {
		if got := winrmPort(c.t); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
