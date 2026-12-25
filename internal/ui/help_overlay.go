package ui

import (
	"strings"

	"github.com/MattiaPun/MxTUI/internal/config"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m HelpModel) Init() tea.Cmd                           { return nil }
func (m HelpModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m HelpModel) View() string                            { return helpViewContent() }

func (m ContentModel) Init() tea.Cmd                           { return nil }
func (m ContentModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m ContentModel) View() string                            { return m.Content }

func (m BackgroundWrapper) Init() tea.Cmd                           { return nil }
func (m BackgroundWrapper) Update(msg tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m BackgroundWrapper) View() string                            { return m.RenderedView }

// helpViewContent lists the active keybinds. Phase 6 grows this as features land.
func helpViewContent() string {
	kb := config.AppConfig.Keybinds
	rows := [][2]string{
		{"Up / down", join(kb.Navigation.Up) + " / " + join(kb.Navigation.Down)},
		{"Top / bottom", join(kb.Navigation.Top) + " / " + join(kb.Navigation.Bottom)},
		{"Half page", join(kb.Navigation.GoHalfPageUp) + " / " + join(kb.Navigation.GoHalfPageDown)},
		{"Open room", join(kb.Navigation.Select)},
		{"Filter rooms", join(kb.Search.FocusSearch)},
		{"Prev / next space", join(kb.Navigation.PrevSpace) + " / " + join(kb.Navigation.NextSpace)},
		{"Join or browse", join(kb.Rooms.JoinRoom)},
		{"New room / chat", join(kb.Rooms.CreateRoom) + " / " + join(kb.Rooms.CreateDM)},
		{"Room info, members", join(kb.Rooms.RoomInfo)},
		{"Favourite / low prio", join(kb.Rooms.ToggleFavourite) + " / " + join(kb.Rooms.ToggleLowPriority)},
		{"Mute / mark read", join(kb.Rooms.ToggleMute) + " / " + join(kb.Rooms.MarkRead)},
		{"Leave room", join(kb.Rooms.LeaveRoom)},
		{"Write message", join(kb.Messages.Compose)},
		{"Send / newline", join(kb.Composer.Send) + " / " + join(kb.Composer.Newline)},
		{"Complete", join(kb.Composer.Complete)},
		{"Reply / edit", join(kb.Messages.Reply) + " / " + join(kb.Messages.Edit)},
		{"React / delete", join(kb.Messages.React) + " / " + join(kb.Messages.Delete)},
		{"Select messages", join(kb.Messages.ToggleSelection)},
		{"Copy text / link", join(kb.Messages.Copy) + " / " + join(kb.Messages.CopyLink)},
		{"Focus next / prev", join(kb.Global.CycleFocusNext) + " / " + join(kb.Global.CycleFocusPrev)},
		{"Back", join(kb.Global.Back)},
		{"Log out", join(kb.Other.Logout)},
		{"Help", join(kb.Global.Help)},
		{"Quit", join(kb.Global.Quit) + ", " + join(kb.Global.HardQuit)},
	}

	var lines []string
	for _, r := range rows {
		lines = append(lines, lipgloss.NewStyle().Width(22).Render(r[0])+highlightStyle.Render(r[1]))
	}

	return popupStyle.Render(lipgloss.JoinVertical(lipgloss.Left,
		lipgloss.NewStyle().Bold(true).Render("Keybinds"),
		"",
		strings.Join(lines, "\n"),
	))
}

func join(keys []string) string { return strings.Join(keys, ", ") }
