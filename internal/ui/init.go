package ui

import (
	"log"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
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
		drafts:      make(map[place]draft),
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
	if m.client != nil {
		m.client.Start()
	}

	return tea.Batch(textinput.Blink, tea.RequestBackgroundColor)
}

func initialLoginInputs() []textinput.Model {
	inputs := make([]textinput.Model, 3)

	inputs[inputHomeserver] = newInput("Homeserver: ")
	inputs[inputHomeserver].Placeholder = "optional, found from user ID"

	inputs[inputUser] = newInput("User:       ")
	inputs[inputUser].Placeholder = "@user:example.org"
	inputs[inputUser].Focus()

	inputs[inputPassword] = newInput("Password:   ")
	inputs[inputPassword].Placeholder = "password"
	inputs[inputPassword].EchoMode = textinput.EchoPassword

	if config.AppCredentials.Account.Homeserver != "" {
		inputs[inputHomeserver].SetValue(config.AppCredentials.Account.Homeserver)
	}
	if config.AppCredentials.Account.UserID != "" {
		inputs[inputUser].SetValue(config.AppCredentials.Account.UserID)
	}

	return inputs
}

// Close ends sync and saves its state, once the program has given the
// terminal back: this can take some seconds.
func Close(final tea.Model) {
	if m, ok := final.(model); ok && m.client != nil {
		m.client.Stop()
	}
}
