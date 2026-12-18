package ui

import "strings"

// Reactions offered first in the react popup; the ones used move to the front.
var defaultEmoji = []string{"👍", "❤️", "😂", "🎉", "👀", "🙏", "😮", "😢", "🔥"}

// emojiShortcodes covers common :shortcode: names.
// ponytail: a small hand-picked table, not the full Unicode set; swap in a
// generated table if people miss entries.
var emojiShortcodes = map[string]string{
	"+1": "👍", "thumbsup": "👍", "-1": "👎", "thumbsdown": "👎",
	"heart": "❤️", "joy": "😂", "smile": "😄", "grin": "😁", "laughing": "😆",
	"wink": "😉", "blush": "😊", "slightly_smiling_face": "🙂", "upside_down_face": "🙃",
	"thinking": "🤔", "eyes": "👀", "pray": "🙏", "clap": "👏", "wave": "👋",
	"ok_hand": "👌", "muscle": "💪", "raised_hands": "🙌", "tada": "🎉", "fire": "🔥",
	"rocket": "🚀", "star": "⭐", "sparkles": "✨", "100": "💯", "check": "✅",
	"white_check_mark": "✅", "x": "❌", "warning": "⚠️", "question": "❓",
	"open_mouth": "😮", "cry": "😢", "sob": "😭", "rage": "😡", "sweat_smile": "😅",
	"sunglasses": "😎", "scream": "😱", "skull": "💀", "shrug": "🤷", "facepalm": "🤦",
	"party": "🥳", "coffee": "☕", "beer": "🍺", "bug": "🐛", "wrench": "🔧",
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
