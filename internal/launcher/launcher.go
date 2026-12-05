// Package launcher makes antro feel like a desktop app on Windows: a desktop
// shortcut that opens the dashboard (starting antro first if needed), start at
// sign-in with no console window, and one running copy per PC. It mirrors how
// BlondieBuilder does it.
package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/session"
)

// Name is used for the Run key value and the shortcut file name.
const Name = "antro"

// exePath is antro.exe as started. It is resolved once, because an update
// renames the running file and later lookups could return the new name.
var exePath, exeErr = os.Executable()

// Exe returns the path antro.exe was started from.
func Exe() (string, error) { return exePath, exeErr }

// URL is the dashboard address for port.
func URL(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) + "/" }

var dataDir string

// SetDataDir tells the launcher where antro's session secret is, so calls to
// the running antro are made as the person (internal/session).
func SetDataDir(dir string) { dataDir = dir }

// Authorize marks req as made by the person, if the secret file exists.
// The secret is only sent to a listener that identifies itself as antro, so
// another program that grabbed the port never sees it.
func Authorize(req *http.Request) {
	if dataDir == "" || !isAntro(req.URL.Scheme+"://"+req.URL.Host) {
		return
	}
	if k, err := session.ReadKey(dataDir); err == nil {
		req.Header.Set(session.Header, k)
	}
}

// isAntro asks base's health endpoint who answers. The endpoint is open and
// carries no secret; antro names itself in it.
func isAntro(base string) bool {
	resp, err := (&http.Client{Timeout: 1500 * time.Millisecond}).Get(base + "/api/v1/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var h struct {
		App      string `json:"app"`
		Instance string `json:"instance"`
		Database string `json:"database"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&h) != nil {
		return false
	}
	// Copies before the "app" field existed answered with instance + database.
	return h.App == "antro" || (h.Instance != "" && h.Database != "")
}

// SignedInURL is the address to open the dashboard in a browser, signed in:
// a one-time link that sets the session cookie. If antro can't make one it is
// the plain address (the page then says how to sign in).
func SignedInURL(port int) string {
	req, err := http.NewRequest(http.MethodPost, URL(port)+"api/v1/session/code", nil)
	if err != nil {
		return URL(port)
	}
	Authorize(req)
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return URL(port)
	}
	defer resp.Body.Close()
	var out struct{ Path string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil || out.Path == "" {
		return URL(port)
	}
	return strings.TrimRight(URL(port), "/") + out.Path
}

// Running reports whether an antro answers on port.
func Running(port int) bool {
	c := http.Client{Timeout: 700 * time.Millisecond}
	resp, err := c.Get(URL(port) + "api/v1/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusServiceUnavailable
}

// BackgroundArgs are the arguments for a copy of antro with no window.
func BackgroundArgs(serveArgs []string) []string {
	return append([]string{"serve", "--background", "--no-browser"}, serveArgs...)
}

// Start starts antro in the background if it isn't running, and waits until it
// answers.
func Start(port int, serveArgs []string) error {
	if Running(port) {
		return nil
	}
	if err := StartDetached(BackgroundArgs(serveArgs)...); err != nil {
		return err
	}
	if !waitFor(func() bool { return Running(port) }, 25*time.Second) {
		return errors.New("antro did not start within 25 seconds; see the log in %APPDATA%\\antro\\logs")
	}
	return nil
}

// Open is what the desktop shortcut runs: Start, then open the dashboard.
func Open(port int, serveArgs []string, openBrowser func(string)) error {
	if err := Start(port, serveArgs); err != nil {
		return err
	}
	openBrowser(SignedInURL(port))
	return nil
}

// StopTimeout covers a graceful stop: open requests finish and uploads save
// their place, which can take up to a minute.
const StopTimeout = 75 * time.Second

// Stop asks the running antro on port to shut down and waits until it has.
// It reports false if antro wasn't running.
func Stop(port int) (bool, error) {
	if !Running(port) {
		return false, nil
	}
	c := http.Client{Timeout: 5 * time.Second}
	req, _ := http.NewRequest(http.MethodPost, URL(port)+"api/v1/system/stop", nil)
	Authorize(req)
	resp, err := c.Do(req)
	if err != nil {
		return true, err
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return true, errors.New("antro would not take the stop request from this account; run it as the Windows user that started antro")
	case resp.StatusCode == http.StatusNotFound:
		return true, errors.New("this copy of antro is too old to stop this way; end antro.exe in Task Manager once")
	case resp.StatusCode != http.StatusAccepted:
		return true, fmt.Errorf("antro refused to stop: %s", resp.Status)
	}
	if !waitFor(func() bool { return !Running(port) }, StopTimeout) {
		return true, errors.New("antro is still running after 75 seconds; end antro.exe in Task Manager")
	}
	return true, nil
}

func waitFor(ok func() bool, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for !ok() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
	return true
}
