package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	popupText   = 60 // Widest line of a popup of text
	createLabel = 13 // Cursor and label left of the inputs of the create form
)

// popupWidth is the width inside a popup that would like to be want wide.
func (m model) popupWidth(want int) int {
	return max(min(want, m.width-popupStyle.GetHorizontalFrameSize()), 1)
}

// popupHeight is the number of lines that fit inside a popup.
func (m model) popupHeight() int {
	return max(m.height-popupStyle.GetVerticalFrameSize(), 1)
}

// popup draws a popup that always fits the terminal: the body wraps to at
// most want cells and is cut when it is too tall, so the hints (the keys that
// work now) always show.
func (m model) popup(want int, title string, body []string, hints ...string) string {
	width := m.popupWidth(want)
	// Shrink to the text. Inputs are padded to their full width, so a popup
	// with one keeps its size while the user types.
	all := append([]string{title}, flow(hints, width)...)
	width = min(width, lipgloss.Width(strings.Join(append(all, body...), "\n")))
	lines := wrap(title, width)
	if len(body) > 0 {
		lines = append(lines, "")
		lines = append(lines, wrap(strings.Join(body, "\n"), width)...)
	}
	var footer []string
	if len(hints) > 0 {
		footer = []string{""}
		for _, l := range flow(hints, width) {
			footer = append(footer, subtleStyle.Render(l))
		}
	}
	if room := max(m.popupHeight()-len(footer), 1); len(lines) > room {
		lines = append(lines[:room-1], subtleStyle.Render("…"))
	}
	lines = append(lines, footer...)
	return popupStyle.Render(strings.Join(lines, "\n"))
}

// flow puts parts on as few lines as possible without breaking inside one.
func flow(parts []string, width int) []string {
	const gap = "   "
	var lines []string
	for _, p := range parts {
		p = ansi.Truncate(p, width, "…")
		last := len(lines) - 1
		if last >= 0 && lipgloss.Width(lines[last]+gap+p) <= width {
			lines[last] += gap + p
		} else {
			lines = append(lines, p)
		}
	}
	return lines
}

// overlay centers a popup over the dimmed base.
func (m model) overlay(base, popup string) string {
	text := strings.Map(func(r rune) rune {
		if isMarker(r) {
			return ' ' // Pictures would cover the popup
		}
		return r
	}, ansi.Strip(base))
	dim := subtleStyle.Faint(true).Render(text)
	x := max((m.width-lipgloss.Width(popup))/2, 0)
	y := max((m.height-lipgloss.Height(popup))/2, 0)
	return lipgloss.NewCanvas(m.width, m.height).Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(dim),
		lipgloss.NewLayer(popup).X(x).Y(y).Z(1),
	)).Render()
}
