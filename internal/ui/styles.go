package ui

import (
	"hash/fnv"
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
)

type Styles struct {
	Subtle     color.Color
	Highlight  color.Color
	Special    color.Color
	Filtered   color.Color
	Warning    color.Color
	NickColors []color.Color
}

var Theme Styles

var (
	boldStyle          = lipgloss.NewStyle().Bold(true)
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

// checkColors picks from a ['light', 'dark'] pair of the config.
func checkColors(colors []string, dark bool) color.Color {
	switch {
	case len(colors) == 0:
		return lipgloss.NoColor{}
	case len(colors) == 1 || !dark:
		return parseColor(colors[0])
	}
	return parseColor(colors[1])
}

// parseColor drops the alpha of "#RRGGBBAA", which lipgloss does not know.
func parseColor(s string) color.Color {
	if len(s) == 9 && s[0] == '#' {
		s = s[:7]
	}
	return lipgloss.Color(s)
}

// InitStyles builds the styles for a dark or a light terminal background.
func InitStyles(dark bool) {
	Theme.Subtle = checkColors(config.AppConfig.Theme.Subtle, dark)
	Theme.Highlight = checkColors(config.AppConfig.Theme.Highlight, dark)
	Theme.Special = checkColors(config.AppConfig.Theme.Special, dark)
	Theme.Filtered = checkColors(config.AppConfig.Theme.Filtered, dark)
	Theme.Warning = checkColors(config.AppConfig.Theme.Warning, dark)
	Theme.NickColors = nil
	for _, c := range config.AppConfig.Theme.NickColors {
		Theme.NickColors = append(Theme.NickColors, parseColor(c))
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

	codeStyle = lipgloss.NewStyle().Background(checkColors([]string{"#E8E8E8", "#2B2B2B"}, dark))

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
