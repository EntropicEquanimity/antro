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
		cmd := launcher.Command(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", toastCommand())
		cmd.Env = toastEnv(os.Environ(), title, body, strings.TrimRight(a.URL(), "/")+path)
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
// the address never become script text: they arrive in environment variables
// and are set through the XML API, so no character in them can change the
// script (PowerShell treats curly quotes like ' and would otherwise end a
// quoted string).
const toastScript = `
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml('<toast activationType="protocol"><visual><binding template="ToastGeneric"><text/><text/></binding></visual></toast>')
$x.DocumentElement.SetAttribute('launch', $env:ANTRO_TOAST_LAUNCH)
$t = $x.GetElementsByTagName('text')
$t.Item(0).InnerText = $env:ANTRO_TOAST_TITLE
$t.Item(1).InnerText = $env:ANTRO_TOAST_BODY
$n = [Windows.UI.Notifications.ToastNotification]::new($x)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show($n)
`

// toastCommand returns the fixed script as a PowerShell -EncodedCommand argument.
func toastCommand() string {
	u := utf16.Encode([]rune(toastScript))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return base64.StdEncoding.EncodeToString(b)
}

// toastEnv is the variables the script reads, added to base. Control
// characters (NUL cuts an environment value short) are dropped.
func toastEnv(base []string, title, body, launch string) []string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' || r == '\t' || r >= 0x20 && r != 0x7f {
				return r
			}
			return -1
		}, s)
	}
	return append(base,
		"ANTRO_TOAST_TITLE="+clean(title),
		"ANTRO_TOAST_BODY="+clean(body),
		"ANTRO_TOAST_LAUNCH="+clean(launch))
}
