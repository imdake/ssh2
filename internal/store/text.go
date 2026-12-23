package store

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// unprintable matches characters that can move the cursor, restyle the
// terminal, or change the order in which text is shown.
func unprintable(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }

// Clean makes text from a file safe to print on one line. Host files can come
// from another computer, so nothing in them may control the terminal.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unprintable(r):
			return -1
		}
		return r
	}, ansi.Strip(s))
}
