package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/config"
)

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestServeEndToEnd(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Dir = t.TempDir()
	cfg.Data.MediaDir = cfg.Data.Dir + "/media"
	cfg.Server.Port = freePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	a, err := New(ctx, cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if !a.FirstRun(ctx) || a.FirstRun(ctx) {
		t.Fatal("FirstRun should be true once, then false")
	}
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx, func() { close(ready) }) }()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start")
	}
	base := "http://127.0.0.1:" + strconv.Itoa(cfg.Server.Port)
	res, err := http.Get(base + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	var h map[string]string
	json.NewDecoder(res.Body).Decode(&h)
	res.Body.Close()
	if h["status"] != "ok" || h["database"] != "ok" {
		t.Fatalf("health = %v", h)
	}
	// Without signing in, the dashboard is refused; the one-time link signs a browser in.
	res, err = http.Get(base + "/")
	if err != nil || res.StatusCode != 401 {
		t.Fatalf("dashboard without sign-in: %v %v", res.StatusCode, err)
	}
	res.Body.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	res, err = client.Get(a.SignedInURL())
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("dashboard after sign-in: %v %v", res.StatusCode, err)
	}
	res.Body.Close()
	// The pages this change touched render, and the picker choice sticks.
	for _, path := range []string{"/setup", "/accounts", "/accounts?reconnect=nobody"} {
		res, err = client.Get(base + path)
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || len(body) < 500 {
			t.Fatalf("GET %s: %v %v (%d bytes)", path, res.StatusCode, err, len(body))
		}
		if path == "/setup" && !strings.Contains(string(body), "Which platforms") {
			t.Fatal("setup page lacks the platform picker")
		}
		if path == "/accounts" && strings.Contains(string(body), "Meta app") && !strings.Contains(string(body), "More platforms") {
			t.Fatal("Meta app should sit under More platforms until chosen")
		}
	}
	req, _ := http.NewRequest("PUT", base+"/api/v1/prefs", strings.NewReader(`{"platforms":["youtube"],"google_published":true}`))
	req.Header.Set("Content-Type", "application/json")
	res, err = client.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("PUT prefs: %v %v", res.StatusCode, err)
	}
	var pr struct {
		Platforms       []string `json:"platforms"`
		Chosen          bool     `json:"chosen"`
		GooglePublished bool     `json:"google_published"`
	}
	json.NewDecoder(res.Body).Decode(&pr)
	res.Body.Close()
	if !pr.Chosen || !pr.GooglePublished || len(pr.Platforms) != 1 || pr.Platforms[0] != "youtube" {
		t.Fatalf("prefs = %+v", pr)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
