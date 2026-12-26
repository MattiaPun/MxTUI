// Package format turns message text and Matrix HTML into styled terminal
// lines of a given width.
package format

import (
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Clean drops control characters from text of other users, which could be
// terminal escape sequences, and the characters that show text in another
// order than it has. The private characters of plane 16 go too: the UI marks
// pictures with them. Line breaks and tabs stay.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' ||
			r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069' || r >= 0x100000 {
			return -1
		}
		return r
	}, s)
}

// Span is a piece of text in one style.
type Span struct {
	Text  string
	Style lipgloss.Style
}

// Theme holds the styles of the parts of a message.
type Theme struct {
	Code    lipgloss.Style // Inline code and code blocks
	Quote   lipgloss.Style // The bar left of a quote
	Link    lipgloss.Style
	Mention lipgloss.Style
	Me      lipgloss.Style // A mention of the user
	Spoiler lipgloss.Style
	Subtle  lipgloss.Style // Link targets, list markers, rules
}

// Options control how a message renders.
type Options struct {
	Width  int
	Theme  Theme
	Base   lipgloss.Style // Style of plain text
	Me     string         // Own user ID, to highlight mentions
	Reveal bool           // Show the text of spoilers

	// Split finds mentions in plain text. Nil leaves text as it is.
	Split func(text string, base lipgloss.Style) []Span

	Prefix, Suffix []Span // Around the whole message, on its first and last line
}

// writer collects blocks of spans into wrapped lines.
type writer struct {
	Options
	lines []string
	cur   strings.Builder // Styled text of the open block
	open  bool            // cur holds visible text
	space bool            // The open block ends in white space

	bars   []Span // Left edge of quotes and lists, outermost first
	marker *Span  // List marker for the next line, in place of the last bar
}

func newWriter(o Options) *writer {
	w := &writer{Options: o, space: true}
	for _, s := range o.Prefix {
		w.add(s.Text, s.Style)
	}
	return w
}

func (w *writer) add(text string, style lipgloss.Style) {
	if text == "" {
		return
	}
	// Line by line: lipgloss pads the lines of one render to equal width
	for i, line := range strings.Split(strings.ReplaceAll(text, "\t", "    "), "\n") {
		if i > 0 {
			w.cur.WriteByte('\n')
		}
		if line != "" {
			w.cur.WriteString(style.Render(line))
		}
	}
	w.open = true
	last := text[len(text)-1]
	w.space = last == ' ' || last == '\n'
}

func (w *writer) text(text string, style lipgloss.Style) {
	if w.Split == nil {
		w.add(text, style)
		return
	}
	for _, s := range w.Split(text, style) {
		w.add(s.Text, s.Style)
	}
}

// inner is the width left of the bars.
func (w *writer) inner() int {
	width := w.Width
	for _, b := range w.bars {
		width -= ansi.StringWidth(b.Text)
	}
	return max(width, 1)
}

// push adds a bar, unless nesting has used up most of the width.
func (w *writer) push(bar Span) (pop func()) {
	if w.inner()-ansi.StringWidth(bar.Text) < min(10, w.Width/2) {
		return func() {}
	}
	w.bars = append(w.bars, bar)
	return func() { w.bars = w.bars[:len(w.bars)-1] }
}

func (w *writer) line(s string) {
	var edge strings.Builder
	for i, b := range w.bars {
		if i == len(w.bars)-1 && w.marker != nil {
			b = *w.marker
		}
		edge.WriteString(b.Style.Render(b.Text))
	}
	w.marker = nil
	w.lines = append(w.lines, edge.String()+s)
}

// flush ends the open block.
func (w *writer) flush() {
	if w.open {
		for _, l := range Wrap(w.cur.String(), w.inner()) {
			w.line(l)
		}
	}
	w.cur.Reset()
	w.open, w.space = false, true
}

// code writes a block with the code background over the full width. Long
// lines break anywhere, so indentation stays readable.
func (w *writer) code(text string) {
	w.flush()
	width := w.inner()
	style := w.Theme.Code.Width(width)
	text = strings.ReplaceAll(strings.TrimRight(text, "\n"), "\t", "    ")
	for _, line := range strings.Split(text, "\n") {
		for _, part := range strings.Split(ansi.Hardwrap(line, width, true), "\n") {
			w.line(style.Render(part))
		}
	}
}

func (w *writer) finish() []string {
	for _, s := range w.Suffix {
		w.add(s.Text, s.Style)
	}
	w.flush()
	if len(w.lines) == 0 {
		return []string{""}
	}
	return w.lines
}

// Text renders a plain text message.
func Text(body string, o Options) []string {
	w := newWriter(o)
	w.text(Clean(body), o.Base)
	return w.finish()
}

// Wrap breaks styled text to width. It returns at least one line.
func Wrap(s string, width int) []string {
	return strings.Split(lipgloss.NewStyle().Width(max(width, 1)).Render(s), "\n")
}
