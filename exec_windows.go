//go:build windows

package main

import (
	"context"
	"os/exec"
	"syscall"
)

// shellCommand دستور را دقیقاً همان‌طور که در cmd نوشته می‌شود اجرا می‌کند
func shellCommand(ctx context.Context, s string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /S /C "` + s + `"`, HideWindow: true}
	return cmd
}

func grantBridge(dir, who string) error {
	return exec.Command("icacls", dir, "/grant", who+":(OI)(CI)M").Run()
}
