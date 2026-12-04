package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/store"
)

type fakeStore struct {
	store.Store // unused repos panic if called
	pingErr     error
}

func (f fakeStore) Settings() store.SettingsRepo { return nil }
func (f fakeStore) Ping(context.Context) error   { return f.pingErr }
func (f fakeStore) Close() error                 { return nil }

func do(h http.Handler, host, origin, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = host
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHealth(t *testing.T) {
	h := New(Deps{Version: "test", Port: 7373, Store: fakeStore{}, Clock: clock.NewFake(time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))})
	w := do(h, "127.0.0.1:7373", "", "/api/v1/health")
	if w.Code != 200 {
		t.Fatalf("code %d: %s", w.Code, w.Body)
	}
	var body map[string]string
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["status"] != "ok" || body["version"] != "test" || body["time"] != "2026-12-04T00:00:00Z" {
		t.Fatalf("body %v", body)
	}
}

func TestHealthDegraded(t *testing.T) {
	h := New(Deps{Port: 7373, Store: fakeStore{pingErr: errors.New("db gone")}})
	if w := do(h, "localhost:7373", "", "/api/v1/health"); w.Code != 503 {
		t.Fatalf("code %d", w.Code)
	}
}

func TestRejectsForeignHostAndOrigin(t *testing.T) {
	h := New(Deps{Port: 7373, Store: fakeStore{}})
	if w := do(h, "evil.example:7373", "", "/api/v1/health"); w.Code != 403 {
		t.Fatalf("foreign host: code %d", w.Code)
	}
	if w := do(h, "127.0.0.1:7373", "https://evil.example", "/api/v1/health"); w.Code != 403 {
		t.Fatalf("foreign origin: code %d", w.Code)
	}
	if w := do(h, "127.0.0.1:7373", "http://127.0.0.1:7373", "/api/v1/health"); w.Code != 200 {
		t.Fatalf("own origin: code %d", w.Code)
	}
}

func TestUnknownAPIIs404JSON(t *testing.T) {
	h := New(Deps{Port: 7373, Store: fakeStore{}})
	w := do(h, "127.0.0.1:7373", "", "/api/v1/nope")
	if w.Code != 404 || w.Header().Get("Content-Type") == "" {
		t.Fatalf("code %d", w.Code)
	}
}

type fakeSystem struct{ stops, restarts int }

func (f *fakeSystem) Stop()    { f.stops++ }
func (f *fakeSystem) Restart() { f.restarts++ }

func TestSystemEndpoints(t *testing.T) {
	sys := &fakeSystem{}
	h := New(Deps{Port: 7373, Store: fakeStore{}, System: sys})
	for _, path := range []string{"/api/v1/system/stop", "/api/v1/system/restart"} {
		r := httptest.NewRequest("POST", path, nil)
		r.Host = "127.0.0.1:7373"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if sys.stops != 1 || sys.restarts != 1 {
		t.Fatalf("stops %d restarts %d", sys.stops, sys.restarts)
	}
	// A page on another site can't stop antro.
	r := httptest.NewRequest("POST", "/api/v1/system/stop", nil)
	r.Host = "127.0.0.1:7373"
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || sys.stops != 1 {
		t.Fatalf("cross-site stop: %d, stops %d", w.Code, sys.stops)
	}
}
