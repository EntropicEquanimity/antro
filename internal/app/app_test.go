package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strconv"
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
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
