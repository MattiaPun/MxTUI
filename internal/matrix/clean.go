package matrix

import (
	"strings"
	"unicode"
)

// clean drops control characters from text of other users, which could be
// terminal escape sequences. Line breaks and tabs stay.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// OneLine is clean for text that must stay on a single line, such as names.
func OneLine(s string) string {
	return clean(strings.Join(strings.Fields(s), " "))
}
