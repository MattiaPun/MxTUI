package ui

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/forPelevin/gomoji"
	"go.mau.fi/util/emojishortcodes"
	"go.mau.fi/util/variationselector"
)

// Reactions offered first in the react popup; the ones used move to the front.
var defaultEmoji = []string{"👍", "❤️", "😂", "🎉", "👀", "🙏", "😮", "😢", "🔥"}

// emojiShortcodes maps every :shortcode: name to its emoji, from the
// emoji-data table in go.mau.fi/util plus a few common aliases it lacks, and
// the Unicode names from gomoji, which cover all emoji and skin tones.
// shortcodes is its keys, sorted, for completion.
var emojiShortcodes, shortcodes = loadShortcodes()

// plainName makes a gomoji slug one that can be typed.
var plainName = strings.NewReplacer("-", "_", "’", "", "“", "", "”", "",
	"å", "a", "ã", "a", "ç", "c", "é", "e", "í", "i", "ñ", "n", "ô", "o")

var emojiVersion = regexp.MustCompile(`^E\d`)

func loadShortcodes() (map[string]string, []string) {
	codes := map[string]string{
		"thumbsup": "👍", "thumbsdown": "👎", "thinking": "🤔",
		"check": "✅", "facepalm": "🤦", "party": "🥳",
		// Names from Discord and Slack
		"clown": "🤡", "rofl": "🤣",
		"slight_smile": "🙂", "upside_down": "🙃", "rolling_eyes": "🙄",
		"100": "💯", "poop": "💩", "nerd": "🤓", "hugging": "🤗", "shrugging": "🤷",
	}
	for e, code := range emojishortcodes.GetMap() {
		codes[code] = variationselector.FullyQualify(e) // The form other clients send
	}
	for _, e := range gomoji.AllEmojis() {
		// gomoji also lists symbols and names that are not from Unicode: only
		// its emoji carry the version they came in ("E0.6 thumbs up")
		if !emojiVersion.MatchString(e.UnicodeName) {
			continue
		}
		name := plainName.Replace(e.Slug)
		if _, taken := codes[name]; !taken {
			codes[name] = variationselector.FullyQualify(e.Character)
		}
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

// maxSuggestions fits above the composer even in the smallest terminal.
const maxSuggestions = 5

// emojiWord is the ":name" before the cursor, when it has two characters or
// more and is not inside a word or between backticks.
func (m model) emojiWord() (start int, query string, ok bool) {
	value := m.composer.Value()
	cur := cursorIndex(m.composer)
	head := value[:cur]
	start = strings.LastIndexAny(head, " \n") + 1
	word := head[start:]
	next, _ := utf8.DecodeRuneInString(value[cur:])
	if utf8.RuneCountInString(word) < 3 || word[0] != ':' || strings.Count(head, "`")%2 == 1 ||
		next == '_' || unicode.IsLetter(next) || unicode.IsDigit(next) {
		return 0, "", false
	}
	return start, strings.ToLower(word[1:]), true
}

// suggestions are the names in the list above the composer; none means that
// the list is closed.
func (m model) suggestions() []string {
	if m.focus != focusComposer {
		return nil
	}
	start, query, ok := m.emojiWord()
	if !ok || start+1 == m.emojiClosed {
		return nil
	}
	return matchEmoji(query)
}

// matchEmoji lists names that match: the exact one, then those that start with
// the query, then those with a word that does. Each emoji shows once.
func matchEmoji(query string) []string {
	var exact, prefix, inside []string
	// A number is a time or an amount, not the start of a name: only ":100:" is one
	number := strings.Trim(query, "0123456789") == ""
	for _, code := range shortcodes {
		switch {
		case strings.Contains(code, "skin_tone") && !strings.Contains(query, "skin"):
		case code == query:
			exact = append(exact, code)
		case number:
		case strings.HasPrefix(code, query):
			prefix = append(prefix, code)
		case strings.Contains(code, "_"+query): // At the start of a word, or ":oo" and the like match
			inside = append(inside, code)
		}
	}
	// Short names first, or "thumbsdown" comes before "thumbsup"
	slices.SortStableFunc(prefix, func(a, b string) int { return len(a) - len(b) })
	var out []string
	seen := map[string]bool{}
	for _, code := range slices.Concat(exact, prefix, inside) {
		if e := emojiShortcodes[code]; !seen[e] && len(out) < maxSuggestions {
			seen[e] = true
			out = append(out, code)
		}
	}
	return out
}

// insertEmoji puts the emoji in place of the ":name" before the cursor.
func (m *model) insertEmoji(code string) {
	start, _, ok := m.emojiWord()
	if !ok {
		return
	}
	value := m.composer.Value()
	m.remember(value, "")
	rest := value[cursorIndex(m.composer):]
	// A closing colon goes with the name, the opening one of the next name stays
	if after, ok := strings.CutPrefix(rest, ":"); ok && (after == "" || after[0] == ' ' || after[0] == '\n') {
		rest = after
	}
	m.setText(value[:start]+emojiShortcodes[code], rest)
}

// suggestionLines draws the list, one line for each name.
func (m model) suggestionLines() []string {
	list := m.suggestions()
	lines := make([]string, len(list))
	for i, code := range list {
		cursor := "  "
		if i == m.emojiPick {
			cursor = cursorFocusedStyle.Render("> ")
		}
		lines[i] = " " + cursor + emojiShortcodes[code] + " :" + code + ":"
	}
	return lines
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
