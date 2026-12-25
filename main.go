package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/ui"
)

var (
	version = "dev"
	commit  = "none"
)

func main() {
	// Precedence: cli flag > ENV variable > default
	home, _ := os.UserHomeDir()
	defaultConfig := filepath.Join(home, ".config", "mxtui")
	if envConfig := os.Getenv("MXTUI_CONFIG"); envConfig != "" {
		defaultConfig = envConfig
	}

	configPath := flag.String("c", defaultConfig, "Custom config folder path")
	debug := flag.Bool("debug", false, "Enable debug logging to mxtui.log")
	showVersion := flag.Bool("v", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("Version: %s | Commit: %s\n", version, commit)
		os.Exit(0)
	}

	if *debug {
		f, err := tea.LogToFile("mxtui.log", "debug")
		if err != nil {
			fmt.Println("fatal:", err)
			os.Exit(1)
		}
		defer func() { _ = f.Close() }()

		log.Printf("=== MxTUI Started ===")
		log.Printf("Version: %s | Commit: %s", version, commit)
	} else {
		log.SetOutput(io.Discard)
	}

	if err := config.LoadConfig(*configPath); err != nil {
		fmt.Printf("Fatal error loading config: %v\n", err)
		os.Exit(1)
	}

	// Two processes on one crypto store corrupt Olm sessions: refuse to start.
	release, err := acquireInstanceLock()
	if err != nil {
		fmt.Println("Error:", err)
		os.Exit(1)
	}
	defer release()

	ui.InitStyles(true) // Until the terminal reports its background

	var p *tea.Program
	p = tea.NewProgram(ui.InitialModel(func(msg tea.Msg) { p.Send(msg) }))

	final, err := p.Run()
	ui.Close(final)
	if err != nil {
		fmt.Println("Error while running program:", err)
		os.Exit(1)
	}
}

func acquireInstanceLock() (func(), error) {
	dir, err := config.DataDir()
	if err != nil {
		return nil, fmt.Errorf("could not create data dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "mxtui.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("could not open lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another MxTUI instance is already running")
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
