package ui

import (
	"hash/fnv"
	"slices"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/charmbracelet/lipgloss"
)

type Styles struct {
	Subtle     lipgloss.AdaptiveColor
	Highlight  lipgloss.AdaptiveColor
	Special    lipgloss.AdaptiveColor
	Filtered   lipgloss.AdaptiveColor
	Warning    lipgloss.AdaptiveColor
	NickColors []lipgloss.Color
}

var Theme Styles

var (
	subtleStyle        lipgloss.Style
	highlightStyle     lipgloss.Style
	specialStyle       lipgloss.Style
	filteredStyle      lipgloss.Style
	warningStyle       lipgloss.Style
	borderStyle        lipgloss.Style
	activeBorderStyle  lipgloss.Style
	loginBoxStyle      lipgloss.Style
	loginHeaderStyle   lipgloss.Style
	loginHelpStyle     lipgloss.Style
	popupStyle         lipgloss.Style
	cursorStyle        lipgloss.Style
	cursorFocusedStyle lipgloss.Style
	errorStyle         lipgloss.Style
	codeStyle          lipgloss.Style
)

func checkColors(colors []string) lipgloss.AdaptiveColor {
	colors = slices.Clone(colors)
	for i, c := range colors {
		if len(c) == 9 && c[0] == '#' {
			colors[i] = c[:7] // Terminals have no alpha, and lipgloss ignores such a color
		}
	}
	if len(colors) == 0 {
		return lipgloss.AdaptiveColor{}
	}
	if len(colors) == 1 {
		return lipgloss.AdaptiveColor{Light: colors[0], Dark: colors[0]}
	}
	return lipgloss.AdaptiveColor{Light: colors[0], Dark: colors[1]}
}

func InitStyles() {
	Theme.Subtle = checkColors(config.AppConfig.Theme.Subtle)
	Theme.Highlight = checkColors(config.AppConfig.Theme.Highlight)
	Theme.Special = checkColors(config.AppConfig.Theme.Special)
	Theme.Filtered = checkColors(config.AppConfig.Theme.Filtered)
	Theme.Warning = checkColors(config.AppConfig.Theme.Warning)
	Theme.NickColors = nil
	for _, c := range config.AppConfig.Theme.NickColors {
		Theme.NickColors = append(Theme.NickColors, lipgloss.Color(c))
	}

	subtleStyle = lipgloss.NewStyle().Foreground(Theme.Subtle)
	highlightStyle = lipgloss.NewStyle().Foreground(Theme.Highlight)
	specialStyle = lipgloss.NewStyle().Foreground(Theme.Special)
	filteredStyle = lipgloss.NewStyle().Foreground(Theme.Filtered)
	warningStyle = lipgloss.NewStyle().Foreground(Theme.Warning)

	borderStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Theme.Subtle)

	activeBorderStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Theme.Highlight)

	loginBoxStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Theme.Highlight).
		Padding(1, 4).
		Align(lipgloss.Center)

	loginHeaderStyle = lipgloss.NewStyle().
		Foreground(Theme.Special).
		Bold(true).
		MarginBottom(1)

	loginHelpStyle = lipgloss.NewStyle().
		Foreground(Theme.Subtle).
		MarginTop(2)

	popupStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Theme.Highlight).
		Padding(1, 2)

	cursorStyle = highlightStyle

	cursorFocusedStyle = lipgloss.NewStyle().
		Foreground(Theme.Highlight).
		Bold(true)

	codeStyle = lipgloss.NewStyle().Background(lipgloss.AdaptiveColor{Light: "#E8E8E8", Dark: "#2B2B2B"})

	errorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
}

// nickStyle colors a user ID with a stable pick from the theme palette.
func nickStyle(userID string) lipgloss.Style {
	if len(Theme.NickColors) == 0 {
		return lipgloss.NewStyle()
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(userID))
	return lipgloss.NewStyle().Foreground(Theme.NickColors[h.Sum32()%uint32(len(Theme.NickColors))])
}
