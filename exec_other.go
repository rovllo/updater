//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
)

func shellCommand(ctx context.Context, s string) *exec.Cmd {
	return exec.CommandContext(ctx, "sh", "-c", s)
}

// grantBridge روی لینوکس گروه وب‌سرور (مثلاً www-data) را مالک گروهی پوشه می‌کند
func grantBridge(dir, who string) error {
	if err := exec.Command("chgrp", "-R", who, dir).Run(); err != nil {
		return err
	}
	return os.Chmod(dir, 0o2775)
}
