package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
)

func TestReceiveMedia(t *testing.T) {
	dir := t.TempDir()
	h := New(Deps{Port: 7373, Store: fakeStore{}, MediaDir: dir, Clock: clock.NewFake(time.Date(2026, 12, 4, 23, 50, 0, 0, time.UTC))})
	post := func(name, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/v1/media?name="+name, strings.NewReader(body))
		r.Host = "127.0.0.1:7373"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := post("Movie_015.mp4", "video-bytes")
	if w.Code != 201 {
		t.Fatalf("code %d %s", w.Code, w.Body)
	}
	var out struct{ Path string }
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Path != filepath.Join(dir, "incoming", "20261204-235000-Movie_015.mp4") {
		t.Fatalf("path %q", out.Path)
	}
	if b, _ := os.ReadFile(out.Path); string(b) != "video-bytes" {
		t.Fatalf("content %q", b)
	}
	// Same name in the same second gets its own file.
	var out2 struct{ Path string }
	json.Unmarshal(post("Movie_015.mp4", "again").Body.Bytes(), &out2)
	if out2.Path == "" || out2.Path == out.Path {
		t.Fatalf("second path %q", out2.Path)
	}
	// A name can't escape the folder.
	var out3 struct{ Path string }
	json.Unmarshal(post("..%2F..%2Fevil.exe", "x").Body.Bytes(), &out3)
	if filepath.Dir(out3.Path) != filepath.Join(dir, "incoming") {
		t.Fatalf("escaped: %q", out3.Path)
	}
	if w := post("empty.mp4", ""); w.Code != 400 {
		t.Fatalf("empty: %d", w.Code)
	}
	if w := post("", "x"); w.Code != 400 {
		t.Fatalf("no name: %d", w.Code)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\x\clip.mp4`: "clip.mp4",
		`a:b*c?.png`:          "a_b_c_.png",
		` .hidden. `:          "hidden",
		"..":                  "",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}
