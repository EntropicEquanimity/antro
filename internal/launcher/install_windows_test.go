//go:build windows

package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCreateShortcutIn(t *testing.T) {
	if _, err := exec.LookPath("powershell"); err != nil {
		t.Skip("no PowerShell")
	}
	dir := t.TempDir()
	exe, _ := os.Executable()
	lnk, err := createShortcutIn(dir, exe, []string{"open", "--config", `C:\some dir\config.toml`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lnk); err != nil || filepath.Base(lnk) != "antro.lnk" {
		t.Fatalf("shortcut missing: %v", err)
	}
}
