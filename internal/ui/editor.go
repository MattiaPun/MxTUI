package ui

import (
	"cmp"
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// editorMsg brings the text back from the external editor.
type editorMsg struct {
	room string
	text string
	err  error
}

// editorCmd edits a text in $VISUAL, $EDITOR or vi. The value may hold
// arguments, so a shell runs it, as git does.
func editorCmd(room, text string) (tea.Cmd, error) {
	f, err := os.CreateTemp("", "mxtui-*.md") // Mode 0600
	if err != nil {
		return nil, err
	}
	path := f.Name()
	_, err = f.WriteString(text)
	if err = cmp.Or(err, f.Close()); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	editor := cmp.Or(strings.TrimSpace(os.Getenv("VISUAL")), strings.TrimSpace(os.Getenv("EDITOR")), "vi")
	cmd := exec.Command("sh", "-c", editor+` "$@"`, "sh", path)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		defer func() { _ = os.Remove(path) }()
		if err != nil {
			return editorMsg{room: room, err: err} // Such as :cq in vim: keep the old text
		}
		data, err := os.ReadFile(path)
		return editorMsg{room: room, text: string(data), err: err}
	}), nil
}

func (m *model) handleEditor(msg editorMsg) tea.Cmd {
	m.blurred = false // The editor took the focus reports
	switch {
	case msg.err != nil:
		m.status = "editor: " + msg.err.Error()
	case msg.room != m.openRoom:
		return copyCmd(msg.text, "the text, its room was closed")
	default:
		text := strings.TrimSuffix(strings.ReplaceAll(msg.text, "\r\n", "\n"), "\n")
		if text != m.composer.Value() {
			m.remember(m.composer.Value(), "")
			m.composer.SetValue(text)
		}
	}
	return m.markRead()
}
