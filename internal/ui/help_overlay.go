package ui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"github.com/charmbracelet/x/ansi"
)

const (
	helpLabel  = 22
	helpColumn = 40
)

// helpSections lists every keybind, one block of lines per config section.
func helpSections(width int) [][]string {
	title := func(tag string) string {
		s := strings.ReplaceAll(tag, "_", " ")
		return strings.ToUpper(s[:1]) + s[1:]
	}
	var out [][]string
	kb := reflect.ValueOf(config.AppConfig.Keybinds)
	for i := range kb.NumField() {
		block := []string{boldStyle.Render(title(kb.Type().Field(i).Tag.Get("toml")))}
		for j := range kb.Field(i).NumField() {
			keys, _ := kb.Field(i).Field(j).Interface().([]string)
			text := "not set"
			if len(keys) > 0 {
				text = join(keys)
			}
			text = ansi.Truncate(text, max(width-helpLabel, 1), "…")
			block = append(block, lipgloss.NewStyle().Width(helpLabel).Render(title(kb.Field(i).Type().Field(j).Tag.Get("toml")))+highlightStyle.Render(text))
		}
		out = append(out, block)
	}
	return out
}

// fillColumns puts whole blocks into columns, in order, as low as possible.
func fillColumns(blocks [][]string, n int) [][]string {
	total := 0
	for _, b := range blocks {
		total += len(b) + 1
	}
	for height := total / n; ; height++ {
		cols := [][]string{nil}
		for _, b := range blocks {
			last := &cols[len(cols)-1]
			if len(*last) > 0 && len(*last)+1+len(b) > height {
				cols = append(cols, nil)
				last = &cols[len(cols)-1]
			}
			if len(*last) > 0 {
				*last = append(*last, "")
			}
			*last = append(*last, b...)
		}
		if len(cols) <= n {
			return cols
		}
	}
}

const helpWidth = 3*helpColumn + 2*2

// helpHints names the first key of each binding that works in the help.
func helpHints() []string {
	kb := config.AppConfig.Keybinds
	var hints []string
	if keys := slices.Concat(kb.Global.Back, kb.Global.Quit, kb.Global.Help); len(keys) > 0 {
		hints = append(hints, "["+keys[0]+"] Close")
	}
	if up, down := kb.Navigation.Up, kb.Navigation.Down; len(up) > 0 && len(down) > 0 {
		hints = append(hints, "["+up[0]+"/"+down[0]+"] Scroll")
	}
	return hints
}

// helpLines is the whole help text, and the number of lines that fit between
// the title, the hints and the two blank lines.
func (m model) helpLines() ([]string, int) {
	inner := m.popupWidth(helpWidth)
	hints := len(flow(append(helpHints(), "100-100/100"), inner)) // With room for the position
	width := min(helpColumn, inner)
	cols := fillColumns(helpSections(width), max((inner+2)/(helpColumn+2), 1))
	parts := make([]string, 0, 2*len(cols))
	for i, col := range cols {
		if i > 0 {
			parts = append(parts, "  ")
		}
		parts = append(parts, lipgloss.NewStyle().Width(width).Render(strings.Join(col, "\n")))
	}
	return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, parts...), "\n"), max(m.popupHeight()-3-hints, 1)
}

func (m *model) scrollHelp(key string) {
	nav := config.AppConfig.Keybinds.Navigation
	lines, height := m.helpLines()
	switch {
	case keyMatches(key, nav.Up):
		m.helpScroll--
	case keyMatches(key, nav.Down):
		m.helpScroll++
	case keyMatches(key, nav.GoHalfPageUp), keyMatches(key, nav.GoPageUp):
		m.helpScroll -= height / 2
	case keyMatches(key, nav.GoHalfPageDown), keyMatches(key, nav.GoPageDown):
		m.helpScroll += height / 2
	case keyMatches(key, nav.Bottom):
		m.helpScroll = len(lines)
	}
	m.helpScroll = clamp(m.helpScroll, 0, len(lines)-height)
}

func (m model) helpPopup() string {
	lines, height := m.helpLines()
	hints := helpHints()
	if len(lines) > height {
		start := clamp(m.helpScroll, 0, len(lines)-height) // The terminal may have grown
		hints = append(hints, fmt.Sprintf("%d-%d/%d", start+1, start+height, len(lines)))
		lines = lines[start : start+height]
	} else if len(hints) > 1 {
		hints = hints[:1] // Nothing to scroll
	}
	return m.popup(helpWidth, boldStyle.Render("Keybinds"), lines, hints...)
}

func join(keys []string) string { return strings.Join(keys, ", ") }
