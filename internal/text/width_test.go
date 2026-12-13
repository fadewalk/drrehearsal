package text

import (
	"strings"
	"testing"
)

func TestWidth(t *testing.T) {
	cases := map[string]int{
		"abc":        3,
		"中文":         4,
		"a中b":        4,
		"":           0,
		"✓":          1,
		"主库切换":       8,
	}
	for s, want := range cases {
		if got := Width(s); got != want {
			t.Errorf("Width(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestPad(t *testing.T) {
	got := Pad("中文", 6)
	if Width(got) != 6 {
		t.Fatalf("padded width = %d, want 6", Width(got))
	}
	if got := Pad("toolong", 3); got != "toolong" {
		t.Fatalf("Pad must not truncate, got %q", got)
	}
}

func TestTruncateKeepsRunesIntact(t *testing.T) {
	got := Truncate("验证服务已在新端接管", 8)
	if Width(got) > 8 {
		t.Fatalf("width = %d, want <= 8", Width(got))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis, got %q", got)
	}
	for _, r := range got {
		if r == '\uFFFD' {
			t.Fatalf("truncation produced an invalid rune: %q", got)
		}
	}
}

func TestTruncateShortIsUntouched(t *testing.T) {
	if got := Truncate("abc", 10); got != "abc" {
		t.Fatalf("got %q", got)
	}
}
