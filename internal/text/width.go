// Package text handles terminal column width for mixed CJK and Latin output.
//
// Go's fmt width counts bytes, which makes every table with Chinese labels
// drift apart and every truncation split a rune in half. This package counts
// display cells instead.
package text

import "strings"

// Width returns the number of terminal cells s occupies.
func Width(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

// Pad right-pads s with spaces to width cells. Strings already at or over the
// width are returned unchanged.
func Pad(s string, width int) string {
	gap := width - Width(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

// Truncate cuts s to at most width cells, appending an ellipsis when it had to
// cut. It never splits a multi-byte character.
func Truncate(s string, width int) string {
	if Width(s) <= width {
		return s
	}
	if width <= 1 {
		return "…"
	}
	budget := width - 1 // reserve one cell for the ellipsis
	var b strings.Builder
	used := 0
	for _, r := range s {
		rw := runeWidth(r)
		if used+rw > budget {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	return b.String() + "…"
}

// runeWidth approximates the East Asian Width property: wide and fullwidth
// runes take two cells, combining marks take none.
func runeWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r < 32 || (r >= 0x7f && r < 0xa0):
		return 0
	case r >= 0x0300 && r <= 0x036f: // combining diacritics
		return 0
	case r >= 0x1100 && r <= 0x115f: // Hangul Jamo
		return 2
	case r >= 0x2e80 && r <= 0x303e: // CJK radicals, punctuation
		return 2
	case r >= 0x3041 && r <= 0x33ff: // Hiragana, Katakana, CJK compat
		return 2
	case r >= 0x3400 && r <= 0x4dbf: // CJK ext A
		return 2
	case r >= 0x4e00 && r <= 0x9fff: // CJK unified
		return 2
	case r >= 0xa000 && r <= 0xa4cf: // Yi
		return 2
	case r >= 0xac00 && r <= 0xd7a3: // Hangul syllables
		return 2
	case r >= 0xf900 && r <= 0xfaff: // CJK compat ideographs
		return 2
	case r >= 0xfe30 && r <= 0xfe6f: // CJK compat forms
		return 2
	case r >= 0xff00 && r <= 0xff60: // fullwidth forms
		return 2
	case r >= 0xffe0 && r <= 0xffe6:
		return 2
	case r >= 0x1f300 && r <= 0x1f64f: // emoji
		return 2
	case r >= 0x1f900 && r <= 0x1f9ff:
		return 2
	case r >= 0x20000 && r <= 0x3fffd: // CJK ext B and beyond
		return 2
	}
	return 1
}
