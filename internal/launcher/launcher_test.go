package launcher

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunningAndOpenWhenAlreadyUp(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(404)
	}))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	if !Running(port) {
		t.Fatal("should be running")
	}
	var opened string
	if err := Open(port, nil, func(u string) { opened = u }); err != nil {
		t.Fatal(err)
	}
	if opened != URL(port) {
		t.Fatalf("opened %q", opened)
	}
	srv.Close()
	if Running(port) {
		t.Fatal("should not be running after close")
	}
}

func TestQuoteArgs(t *testing.T) {
	if got := quoteArgsForTest([]string{"serve", `C:\a b\c.toml`}); got != `serve "C:\a b\c.toml"` {
		t.Fatalf("got %s", got)
	}
}
