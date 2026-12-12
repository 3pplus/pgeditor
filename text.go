package main

// Width-safe text helpers.
//
// Every measurement of on-screen text goes through ansi.StringWidth, which
// counts terminal cells (East Asian wide characters and emoji count as two)
// and ignores ANSI escape sequences. Never use len() or rune counts for
// layout. See DESIGN.md, "Glyphs and character width".

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// width returns the number of terminal cells s occupies.
func width(s string) int { return ansi.StringWidth(s) }

// clean makes database text safe to draw on one line: line breaks become a
// visible marker, tabs become a space, and all other control characters
// (including ESC, which could inject terminal escape sequences) are replaced
// by '?'.
func clean(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\r':
			// dropped; "\r\n" shows a single newline marker
		case r == '\n':
			b.WriteString(gl.Newline)
		case r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fit truncates (with an ellipsis) or pads s to exactly w cells.
// s must not contain escape sequences (pass it through clean first).
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if width(s) > w {
		s = ansi.Truncate(s, w, gl.Ellipsis)
	}
	if pad := w - width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// fitRight is fit with right alignment (used for numbers).
func fitRight(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if width(s) > w {
		s = ansi.Truncate(s, w, gl.Ellipsis)
	}
	if pad := w - width(s); pad > 0 {
		s = strings.Repeat(" ", pad) + s
	}
	return s
}

// padLine pads or cuts a possibly styled line to exactly w cells.
func padLine(s string, w int) string {
	if sw := width(s); sw > w {
		return ansi.Truncate(s, w, "")
	} else if sw < w {
		return s + strings.Repeat(" ", w-sw)
	}
	return s
}

// overlay draws fg (a multi-line block) on top of bg at column x, row y.
// The background is stripped of its styling and drawn faint, which both
// signals a modal dialog and avoids colour bleeding at the cut points.
func overlay(bg, fg string, x, y, totalW int) string {
	plain := strings.Split(bg, "\n")
	bgLines := make([]string, len(plain))
	for i, l := range plain {
		plain[i] = padLine(ansi.Strip(l), totalW)
		bgLines[i] = st.faint.Render(plain[i])
	}
	fgLines := strings.Split(fg, "\n")
	for i, fl := range fgLines {
		row := y + i
		if row < 0 || row >= len(bgLines) {
			continue
		}
		// padLine keeps the total width exact when a wide character
		// straddles a cut point.
		fw := width(fl)
		left := padLine(ansi.Truncate(plain[row], x, ""), x)
		rest := ansi.TruncateLeft(plain[row], x+fw, "")
		right := ""
		if rw := totalW - x - fw; rw > 0 {
			right = rest
			if width(right) > rw {
				right = ansi.TruncateLeft(right, width(right)-rw, "")
			} else {
				right = padLine(right, rw)
			}
		}
		bgLines[row] = st.faint.Render(left) + fl + st.faint.Render(right)
	}
	return strings.Join(bgLines, "\n")
}
