package ui

import (
	"reflect"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/config"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m ContentModel) Init() tea.Cmd                           { return nil }
func (m ContentModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m ContentModel) View() string                            { return m.Content }

func (m BackgroundWrapper) Init() tea.Cmd                           { return nil }
func (m BackgroundWrapper) Update(msg tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m BackgroundWrapper) View() string                            { return m.RenderedView }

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
		block := []string{lipgloss.NewStyle().Bold(true).Render(title(kb.Type().Field(i).Tag.Get("toml")))}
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

// helpLines is the whole help text, and the number of lines that fit.
func (m model) helpLines() ([]string, int) {
	inner := m.width - 6 // Border and padding of the popup
	n := clamp((inner+2)/(helpColumn+2), 1, 3)
	width := min(helpColumn, inner)
	cols := fillColumns(helpSections(width), n)
	parts := make([]string, 0, 2*len(cols))
	for i, col := range cols {
		if i > 0 {
			parts = append(parts, "  ")
		}
		parts = append(parts, lipgloss.NewStyle().Width(width).Render(strings.Join(col, "\n")))
	}
	return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, parts...), "\n"), max(m.height-4-4, 1) // Popup edges, title and footer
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
	footer := "[" + join(config.AppConfig.Keybinds.Global.Back) + "] Close"
	if len(lines) > height {
		start := clamp(m.helpScroll, 0, len(lines)-height) // The terminal may have grown
		lines = lines[start : start+height]
		footer += "   [" + ansi.Truncate(join(config.AppConfig.Keybinds.Navigation.Down), 10, "…") + "] Scroll"
	}
	return popupStyle.Render(lipgloss.NewStyle().Bold(true).Render("Keybinds") + "\n\n" +
		strings.Join(lines, "\n") + "\n\n" + subtleStyle.Render(footer))
}

func join(keys []string) string { return strings.Join(keys, ", ") }
