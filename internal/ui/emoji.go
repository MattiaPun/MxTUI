package ui

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"go.mau.fi/util/emojishortcodes"
	"go.mau.fi/util/variationselector"
)

// Reactions offered first in the react popup; the ones used move to the front.
var defaultEmoji = []string{"👍", "❤️", "😂", "🎉", "👀", "🙏", "😮", "😢", "🔥"}

// emojiShortcodes maps every :shortcode: name to its emoji, from the
// emoji-data table in go.mau.fi/util plus a few common aliases it lacks.
// shortcodes is its keys, sorted, for completion.
var emojiShortcodes, shortcodes = loadShortcodes()

func loadShortcodes() (map[string]string, []string) {
	codes := map[string]string{
		"thumbsup": "👍", "thumbsdown": "👎", "thinking": "🤔",
		"check": "✅", "facepalm": "🤦", "party": "🥳",
	}
	for e, code := range emojishortcodes.GetMap() {
		codes[code] = variationselector.FullyQualify(e) // The form other clients send
	}
	return codes, slices.Sorted(maps.Keys(codes))
}

// shortcodeToEmoji turns ":name:" into its emoji; anything else stays as is.
func shortcodeToEmoji(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, ":") && strings.HasSuffix(s, ":") && len(s) > 2 {
		if e, ok := emojiShortcodes[s[1:len(s)-1]]; ok {
			return e
		}
	}
	return s
}

// useEmoji moves an emoji to the front of the recent list.
func useEmoji(recent []string, e string) []string {
	out := []string{e}
	for _, r := range recent {
		if r != e && len(out) < len(defaultEmoji) {
			out = append(out, r)
		}
	}
	return out
}

// joinsEmoji is true once the terminal reports that it draws an emoji of
// several code points, such as a family or a skin tone, as one (mode 2027).
// tmux does not.
var joinsEmoji bool

// splitEmoji is for the other terminals. They count every code point of such
// an emoji, so the rest of the line would move and lose its border: only the
// first one stays, padded to the width the layout counted.
func splitEmoji(s string) string {
	var out strings.Builder
	var state byte
	for len(s) > 0 {
		seq, width, n, next := ansi.DecodeSequence(s, state, nil)
		if width > 0 && n > 1 && ansi.StringWidthWc(seq) != width {
			r, _ := utf8.DecodeRuneInString(seq)
			seq = string(r)
			seq += strings.Repeat(" ", max(width-ansi.StringWidthWc(seq), 0))
		}
		out.WriteString(seq)
		s, state = s[n:], next
	}
	return out.String()
}
