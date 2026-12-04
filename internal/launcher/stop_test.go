package launcher

import (
	"net"
	"net/http"
	"testing"
)

func TestStop(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("POST /api/v1/system/stop", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		go srv.Close()
	})
	srv.Handler = mux
	go srv.Serve(ln)

	was, err := Stop(port)
	if err != nil || !was {
		t.Fatalf("Stop: %v %v", was, err)
	}
	if Running(port) {
		t.Fatal("still running")
	}
	if was, err := Stop(port); was || err != nil {
		t.Fatalf("second Stop: %v %v", was, err)
	}
}
