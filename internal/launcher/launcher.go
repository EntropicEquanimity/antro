// Package launcher makes antro feel like a desktop app on Windows: a desktop
// shortcut that opens the dashboard (starting antro first if needed), start at
// sign-in with no console window, and one running copy per PC. It mirrors how
// BlondieBuilder does it.
package launcher

import (
	"errors"
	"net/http"
	"strconv"
	"time"
)

// Name is used for the Run key value and the shortcut file name.
const Name = "antro"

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

// Open is what the desktop shortcut runs: start antro in the background if it
// isn't running, wait until it answers, then open the dashboard.
func Open(port int, serveArgs []string, openBrowser func(string)) error {
	if !Running(port) {
		if err := StartDetached(append([]string{"serve", "--background", "--no-browser"}, serveArgs...)...); err != nil {
			return err
		}
		deadline := time.Now().Add(15 * time.Second)
		for !Running(port) {
			if time.Now().After(deadline) {
				return errors.New("antro did not start within 15 seconds; see the log in %APPDATA%\\antro\\logs")
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	openBrowser(URL(port))
	return nil
}
