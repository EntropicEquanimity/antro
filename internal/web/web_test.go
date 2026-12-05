package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPagesRender(t *testing.T) {
	h, err := New(Options{Version: "test", Status: func(context.Context) []StatusItem { return []StatusItem{{Label: "Database", Value: "ok"}} }})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range append([]Page{{Slug: ""}}, Pages...) {
		path := "/" + p.Slug
		if p.Slug == "home" || p.Href != "" {
			continue
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
		if path == "/" && !strings.Contains(w.Body.String(), "Database") {
			t.Fatal("home should show the status card")
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/nope", nil))
	if w.Code != 404 {
		t.Fatalf("unknown page: %d", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/static/antro.css", nil))
	if w.Code != 200 {
		t.Fatalf("css: %d", w.Code)
	}
}
