// Package launcher makes antro feel like a desktop app on Windows: a desktop
// shortcut that opens the dashboard (starting antro first if needed), start at
// sign-in with no console window, and one running copy per PC. It mirrors how
// BlondieBuilder does it.
package launcher

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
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
	openBrowser(URL(port))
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
	resp, err := c.Post(URL(port)+"api/v1/system/stop", "application/json", nil)
	if err != nil {
		return true, err
	}
	resp.Body.Close()
	switch {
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
