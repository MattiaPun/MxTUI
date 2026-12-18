package ui

import (
	"maps"
	"slices"
	"strings"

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
