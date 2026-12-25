package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

func TestVerificationRequestNotifies(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fakes notify-send")
	}
	m := testModel(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	script := "#!/bin/sh\nprintf '%s|' \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	req := matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyRequested, UserID: "@bob:example.org", DeviceID: "BOB"}
	config.AppConfig.App.Notifications = false
	if _, cmd := sendMsg(t, m, req); cmd != nil {
		t.Fatal("notification while desktop_notifications is off")
	}
	config.AppConfig.App.Notifications = true
	_, cmd := sendMsg(t, m, req)
	if cmd == nil {
		t.Fatal("no notification")
	}
	cmd()
	got, _ := os.ReadFile(out)
	if !strings.Contains(string(got), "Verification request|@bob:example.org wants to verify") {
		t.Errorf("notify-send args: %q", got)
	}

	t.Setenv("PATH", t.TempDir()) // Not installed: nothing happens
	cmd()
}
