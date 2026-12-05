package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EntropicEquanimity/antro/internal/session"
)

func sessionHandler() (http.Handler, *session.Manager) {
	m := session.New("0123456789abcdef0123456789abcdef")
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("dashboard")) })
	return New(Deps{Port: 7373, Store: fakeStore{}, Session: m, UI: ui}), m
}

func sdo(h http.Handler, method, path string, set func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Host = "127.0.0.1:7373"
	if set != nil {
		set(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSessionRequiredForTokenlessCalls(t *testing.T) {
	h, m := sessionHandler()
	if w := sdo(h, "GET", "/api/v1/health", nil); w.Code != 200 {
		t.Fatalf("health must stay open for the launcher: %d", w.Code)
	}
	if w := sdo(h, "GET", "/api/v1/brands", nil); w.Code != 401 {
		t.Fatalf("tokenless API call: want 401, got %d", w.Code)
	}
	if w := sdo(h, "GET", "/", nil); w.Code != 401 {
		t.Fatalf("tokenless page: want 401, got %d", w.Code)
	}
	if w := sdo(h, "GET", "/api/v1/brands", func(r *http.Request) { r.Header.Set(session.Header, m.Key()) }); w.Code == 401 {
		t.Fatal("the secret header must be accepted")
	}
	if w := sdo(h, "GET", "/api/v1/brands", func(r *http.Request) { r.Header.Set(session.Header, "wrong") }); w.Code != 401 {
		t.Fatalf("wrong secret: %d", w.Code)
	}
}

func TestSignInLinkSetsCookieOnce(t *testing.T) {
	h, m := sessionHandler()
	w := sdo(h, "POST", "/api/v1/session/code", func(r *http.Request) { r.Header.Set(session.Header, m.Key()) })
	if w.Code != 200 {
		t.Fatalf("code: %d %s", w.Code, w.Body)
	}
	code := m.NewCode()
	w = sdo(h, "GET", "/session/enter?code="+code, nil)
	if w.Code != http.StatusSeeOther || len(w.Result().Cookies()) != 1 {
		t.Fatalf("enter: %d cookies=%d", w.Code, len(w.Result().Cookies()))
	}
	ck := w.Result().Cookies()[0]
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie flags: %+v", ck)
	}
	if ck.Value == m.Key() || ck.MaxAge <= 0 || ck.MaxAge > 24*3600 {
		t.Fatalf("cookie must be a short-lived token, not the secret: %+v", ck)
	}
	if w := sdo(h, "GET", "/session/enter?code="+code, nil); w.Code != 401 {
		t.Fatalf("a code must work once: %d", w.Code)
	}
	if w := sdo(h, "GET", "/", func(r *http.Request) { r.AddCookie(ck) }); w.Code != 200 {
		t.Fatalf("cookie page: %d", w.Code)
	}
	// The secret itself is not accepted as a cookie.
	fake := &http.Cookie{Name: session.CookieName, Value: m.Key()}
	if w := sdo(h, "GET", "/", func(r *http.Request) { r.AddCookie(fake) }); w.Code != 401 {
		t.Fatalf("secret as cookie: %d", w.Code)
	}
	// A page on another site can't ride the cookie to change things.
	w = sdo(h, "POST", "/api/v1/system/stop", func(r *http.Request) { r.AddCookie(ck); r.Header.Set("Sec-Fetch-Site", "cross-site") })
	if w.Code != 403 {
		t.Fatalf("cross-site write: %d", w.Code)
	}
}

func TestTokenHoldersCannotMintSignIn(t *testing.T) {
	h, _ := sessionHandler()
	w := sdo(h, "POST", "/api/v1/session/code", func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") })
	if w.Code == 200 {
		t.Fatal("an agent token must not mint a sign-in link")
	}
}
