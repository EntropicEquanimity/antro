//go:build !windows

package launcher

import (
	"context"
	"errors"
	"os/exec"
)

var errWindowsOnly = errors.New("start at sign-in and desktop shortcuts are Windows-only for now")

// InstallStartup is Windows-only.
func InstallStartup(serveArgs []string) error { return errWindowsOnly }

// StartupInstalled is always false off Windows.
func StartupInstalled() bool { return false }

// UninstallStartup is Windows-only.
func UninstallStartup() error { return errWindowsOnly }

// CreateShortcut is Windows-only.
func CreateShortcut(serveArgs []string) (string, error) { return "", errWindowsOnly }

// RemoveShortcut is Windows-only.
func RemoveShortcut() {}

// HideConsole does nothing outside Windows.
func HideConsole() {}

// StartDetached starts another copy of antro with args.
func StartDetached(args ...string) error {
	exe, err := Exe()
	if err != nil {
		return err
	}
	return exec.Command(exe, args...).Start()
}

// Command is exec.CommandContext; on Windows it opens no console window.
func Command(ctx context.Context, exe string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, exe, args...)
}
