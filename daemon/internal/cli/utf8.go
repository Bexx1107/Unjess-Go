package cli

import (
	"unicode"
	"unicode/utf8"
)

// StripANSI removes ANSI CSI escape sequences (such as SGR color codes) from s.
func StripANSI(s string) string {
	if s == "" {
		return ""
	}
	var out []byte
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			i += 2
			for i < len(s) {
				b := s[i]
				i++
				if b >= 0x40 && b <= 0x7e {
					break
				}
			}
			continue
		}
		out = append(out, s[i])
		i++
	}
	return string(out)
}

// runeWidth returns an approximate terminal cell width for a single rune.
// Combining marks count as 0, wide East Asian / emoji symbols count as 2,
// and standard printable runes (including Slovenian č/š/ž/Č/Š/Ž) count as 1.
func runeWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f, // Hangul Jamo init
		r >= 0x2329 && r <= 0x232a,
		r >= 0x2e80 && r <= 0x303e, // CJK radicals / symbols
		r >= 0x3040 && r <= 0xa4cf, // Hiragana, Katakana, CJK, Yi
		r >= 0xac00 && r <= 0xd7a3, // Hangul syllables
		r >= 0xf900 && r <= 0xfaff, // CJK compatibility ideographs
		r >= 0xfe10 && r <= 0xfe19,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff01 && r <= 0xff60, // Fullwidth forms
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f64f, // Misc symbols & pictographs, emoticons
		r >= 0x1f680 && r <= 0x1f6ff, // Transport & map symbols
		r >= 0x1f900 && r <= 0x1f9ff, // Supplemental symbols & pictographs
		r >= 0x1fa70 && r <= 0x1faff,
		r >= 0x20000 && r <= 0x2fffd,
		r >= 0x30000 && r <= 0x3fffd:
		return true
	}
	return false
}

// DisplayWidth computes the approximate terminal display width of s,
// ignoring ANSI escape sequences and handling multi-byte UTF-8 runes properly.
func DisplayWidth(s string) int {
	plain := StripANSI(s)
	w := 0
	for _, r := range plain {
		w += runeWidth(r)
	}
	return w
}

// TruncateRunes safely truncates s to at most maxRunes Unicode runes without
// ever splitting a multi-byte UTF-8 sequence (e.g. Slovenian č/š/ž or emoji).
// When truncated and maxRunes > 3, appends "...".
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

// TruncateTailRunes safely truncates s from the start so the returned string
// has at most maxRunes Unicode runes, prefixing "..." when truncated.
func TruncateTailRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(runes[len(runes)-maxRunes:])
	}
	return "..." + string(runes[len(runes)-(maxRunes-3):])
}

// TruncateWidth safely truncates s so its terminal display width does not
// exceed maxWidth columns, appending "..." when truncated.
func TruncateWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if DisplayWidth(s) <= maxWidth {
		return s
	}
	ellipsis := "..."
	limit := maxWidth - len(ellipsis)
	if limit <= 0 {
		return ellipsis[:maxWidth]
	}
	w := 0
	var out []rune
	for _, r := range s {
		rw := runeWidth(r)
		if w+rw > limit {
			break
		}
		out = append(out, r)
		w += rw
	}
	return string(out) + ellipsis
}

// titleCase converts ASCII/Unicode words separated by spaces to initial-cap form
// without using deprecated strings.Title.
func titleCase(s string) string {
	var out []rune
	startOfWord := true
	for _, r := range s {
		if unicode.IsSpace(r) {
			out = append(out, r)
			startOfWord = true
			continue
		}
		if startOfWord {
			out = append(out, unicode.ToTitle(r))
			startOfWord = false
		} else {
			out = append(out, unicode.ToLower(r))
		}
	}
	return string(out)
}

// completeUTF8Prefix returns the longest prefix of s that ends on a complete UTF-8 rune.
func completeUTF8Prefix(s string) string {
	for len(s) > 0 && !utf8.ValidString(s) {
		r, size := utf8.DecodeLastRuneInString(s)
		if r == utf8.RuneError && size == 1 {
			s = s[:len(s)-1]
			continue
		}
		break
	}
	return s
}
