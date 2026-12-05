package app

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/EntropicEquanimity/antro/internal/launcher"
	"github.com/EntropicEquanimity/antro/internal/posts"
)

// Reveal opens the folder of path with the file selected, so the person can
// drag it into a platform's upload page.
func (a *App) Reveal(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", "/select,"+filepath.FromSlash(path))
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	return cmd.Start()
}

// Toast raises a Windows toast; clicking it opens the dashboard page at path.
// On other systems it only logs. Failures are logged, never fatal: the bell
// and the Manual queue show the notice anyway.
func (a *App) Toast(title, body, path string) {
	a.Log.Info("notification", "title", title, "body", body)
	if runtime.GOOS != "windows" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := launcher.Command(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", toastCommand(title, body, strings.TrimRight(a.URL(), "/")+path))
		if out, err := cmd.CombinedOutput(); err != nil {
			a.Log.Warn("toast failed", "err", err, "output", string(out))
		}
	}()
}

// Notify is what posts calls when a manual post is due.
func (a *App) Notify(n posts.Notice) {
	a.Notices.Send(a.work, "manual_due", n.Title, n.Body, n.Path)
}

// toastScript shows a toast through the Windows runtime API. The texts and
// the address are XML-escaped and single-quoted, so they can't change the script.
const toastScript = `
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml('<toast activationType="protocol" launch="%s"><visual><binding template="ToastGeneric"><text>%s</text><text>%s</text></binding></visual></toast>')
$n = [Windows.UI.Notifications.ToastNotification]::new($x)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show($n)
`

// toastCommand returns the script as a PowerShell -EncodedCommand argument.
func toastCommand(title, body, launch string) string {
	esc := func(s string) string {
		s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
		return strings.ReplaceAll(s, "'", "''") // the XML sits inside a PowerShell string
	}
	script := strings.NewReplacer("%s", "\x00").Replace(toastScript)
	for _, v := range []string{esc(launch), esc(title), esc(body)} {
		script = strings.Replace(script, "\x00", v, 1)
	}
	u := utf16.Encode([]rune(script))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return base64.StdEncoding.EncodeToString(b)
}
