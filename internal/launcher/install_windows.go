//go:build windows

package launcher

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func quoteArgs(args []string) string { return quoteArgsForTest(args) }

// InstallStartup starts antro at sign-in for the current user (per-user Run
// key), in the background with no window. It runs as you, not as a service, so
// it can use your DPAPI-protected secrets.
func InstallStartup(serveArgs []string) error {
	exe, err := Exe()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	args := append([]string{"serve", "--background", "--no-browser"}, serveArgs...)
	return k.SetStringValue(Name, fmt.Sprintf(`"%s" %s`, exe, quoteArgs(args)))
}

// StartupInstalled reports whether antro starts at sign-in.
func StartupInstalled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(Name)
	return err == nil
}

// UninstallStartup removes the Run key value.
func UninstallStartup() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if err := k.DeleteValue(Name); err != nil && err != registry.ErrNotExist {
		return err
	}
	return nil
}

// StartDetached starts another copy of antro with args, with no window,
// independent of this process.
func StartDetached(args ...string) error {
	exe, err := Exe()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW | windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
	return cmd.Start()
}

// HideConsole detaches from the console window when running in the background.
func HideConsole() {
	syscall.NewLazyDLL("kernel32.dll").NewProc("FreeConsole").Call()
}

func desktopDir() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Desktop, 0) // follows OneDrive-redirected desktops
}

// CreateShortcut puts antro.lnk on the desktop; it runs "antro open".
func CreateShortcut(serveArgs []string) (string, error) {
	exe, err := Exe()
	if err != nil {
		return "", err
	}
	desk, err := desktopDir()
	if err != nil {
		return "", err
	}
	return createShortcutIn(desk, exe, append([]string{"open"}, serveArgs...))
}

// createShortcutIn writes the shortcut through the WScript.Shell COM object, via
// PowerShell. Values go through environment variables, so paths need no escaping.
func createShortcutIn(dir, exe string, args []string) (string, error) {
	lnk := filepath.Join(dir, Name+".lnk")
	script := `$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:ANTRO_LNK); ` +
		`$s.TargetPath = $env:ANTRO_EXE; $s.Arguments = $env:ANTRO_ARGS; $s.WorkingDirectory = $env:ANTRO_DIR; ` +
		`$s.IconLocation = $env:ANTRO_EXE + ',0'; $s.Description = 'Open the antro dashboard'; $s.WindowStyle = 7; $s.Save()`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(), "ANTRO_LNK="+lnk, "ANTRO_EXE="+exe, "ANTRO_DIR="+filepath.Dir(exe), "ANTRO_ARGS="+quoteArgs(args))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%v: %s", err, out)
	}
	return lnk, nil
}

// RemoveShortcut deletes the desktop shortcut if it exists.
func RemoveShortcut() {
	if desk, err := desktopDir(); err == nil {
		os.Remove(filepath.Join(desk, Name+".lnk"))
	}
}

// Command is exec.CommandContext with no console window.
func Command(ctx context.Context, exe string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, HideWindow: true}
	return cmd
}
