package ui

import (
	"log"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// InitialModel builds the model. send delivers messages from background
// goroutines (p.Send in main).
func InitialModel(send func(tea.Msg)) model {
	m := model{
		send:        send,
		viewMode:    viewLogin,
		focus:       focusRooms,
		syncMode:    matrix.ModeConnecting,
		atStart:     make(map[string]bool),
		loginInputs: initialLoginInputs(),
		loginFocus:  inputUser,
		composer:    newComposer(),
		readSent:    make(map[string]string),
		revealed:    make(map[string]bool),
		art:         newArtStore(),
		bodies:      make(map[bodyKey][]string),
		reactInput:  newInput("emoji or :shortcode: "),
		filter:      newInput("/ "),
		recentEmoji: append([]string(nil), defaultEmoji...),
	}

	if config.AppCredentials.Account.LoggedIn() {
		if err := m.startClient(config.AppCredentials.Account); err != nil {
			log.Printf("[UI] Could not start client: %v", err)
			m.loginErr = err.Error()
		}
	}

	return m
}

// startClient creates the Matrix client and switches to the main view. The
// sync loop starts in Init or right after login.
func (m *model) startClient(acc config.Account) error {
	send := m.send
	client, err := matrix.New(acc, func(msg any) { send(msg) })
	if err != nil {
		return err
	}
	m.client = client
	m.viewMode = viewMain
	return nil
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{textinput.Blink}

	if m.client != nil {
		m.client.Start()
	}

	if config.AppConfig.App.MouseSupport {
		cmds = append(cmds, tea.EnableMouseCellMotion)
	}

	return tea.Batch(cmds...)
}

func initialLoginInputs() []textinput.Model {
	inputs := make([]textinput.Model, 3)

	inputs[inputHomeserver] = textinput.New()
	inputs[inputHomeserver].Placeholder = "optional, found from user ID"
	inputs[inputHomeserver].Width = 30
	inputs[inputHomeserver].Prompt = "Homeserver: "

	inputs[inputUser] = textinput.New()
	inputs[inputUser].Placeholder = "@user:example.org"
	inputs[inputUser].Width = 30
	inputs[inputUser].Prompt = "User:       "
	inputs[inputUser].Focus()

	inputs[inputPassword] = textinput.New()
	inputs[inputPassword].Placeholder = "password"
	inputs[inputPassword].EchoMode = textinput.EchoPassword
	inputs[inputPassword].Width = 30
	inputs[inputPassword].Prompt = "Password:   "

	if config.AppCredentials.Account.Homeserver != "" {
		inputs[inputHomeserver].SetValue(config.AppCredentials.Account.Homeserver)
	}
	if config.AppCredentials.Account.UserID != "" {
		inputs[inputUser].SetValue(config.AppCredentials.Account.UserID)
	}

	return inputs
}
