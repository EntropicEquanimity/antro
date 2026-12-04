package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/quota"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/uploads"
)

type fakeAccounts struct {
	finishErr error
	secrets   map[string][]byte
}

func (f *fakeAccounts) StartConnect(_ context.Context, p, b string) (string, error) {
	if p != "youtube" {
		return "", platform.ErrNotConfigured
	}
	return "https://accounts.example/auth?state=s", nil
}
func (f *fakeAccounts) FinishConnect(_ context.Context, state, code string) ([]store.Account, error) {
	if f.finishErr != nil {
		return nil, f.finishErr
	}
	return []store.Account{{DisplayName: "Dev Channel"}}, nil
}
func (f *fakeAccounts) Sync(context.Context, string) error       { return quota.ErrExceeded }
func (f *fakeAccounts) Disconnect(context.Context, string) error { return nil }
func (f *fakeAccounts) SetAppSecret(_ context.Context, n string, raw []byte, check func([]byte) error) error {
	if check != nil {
		if err := check(raw); err != nil {
			return err
		}
	}
	f.secrets[n] = raw
	return nil
}
func (f *fakeAccounts) HasAppSecret(_ context.Context, n string) bool { return f.secrets[n] != nil }

type fakeUploads struct{ got platform.Post }

func (f *fakeUploads) Start(_ context.Context, id string, p platform.Post) (uploads.Job, error) {
	f.got = p
	if p.Title == "" {
		return uploads.Job{}, &uploads.ErrInvalid{Problems: []platform.Problem{{Field: "title", Message: "A title is required.", Blocking: true}}}
	}
	return uploads.Job{ID: "j1", State: uploads.Queued}, nil
}
func (f *fakeUploads) Get(id string) uploads.Job { return uploads.Job{} }
func (f *fakeUploads) List() []uploads.Job       { return nil }

func call(d Deps, method, path, body string) *httptest.ResponseRecorder {
	h := New(d)
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:7373"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAccountsEndpoints(t *testing.T) {
	taipei, _ := time.LoadLocation("Asia/Taipei")
	fa := &fakeAccounts{secrets: map[string][]byte{}}
	fu := &fakeUploads{}
	d := Deps{Port: 7373, Store: fakeStore{}, Accounts: fa, Uploads: fu, Location: taipei,
		Clock: clock.NewFake(time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)),
		Apps: []AppDef{{Name: "google-oauth-client", Label: "Google", Check: func(b []byte) error {
			if !strings.Contains(string(b), "installed") {
				return errors.New("not a desktop client")
			}
			return nil
		}}}}

	w := call(d, "POST", "/api/v1/accounts/connect", `{"platform":"youtube","brand_id":"brand-a"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "auth_url") {
		t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	if w := call(d, "POST", "/api/v1/accounts/connect", `{"platform":"x","brand_id":"brand-a"}`); w.Code != 409 {
		t.Fatalf("unconfigured app should be 409, got %d", w.Code)
	}
	if w := call(d, "POST", "/api/v1/accounts/connect", `{"nope":1}`); w.Code != 400 {
		t.Fatalf("unknown field should be 400, got %d", w.Code)
	}

	w = call(d, "GET", "/oauth/google/callback?state=s&code=c", "")
	if w.Code != 303 || w.Header().Get("Location") != "/accounts?connected=Dev+Channel" {
		t.Fatalf("callback: %d %s", w.Code, w.Header().Get("Location"))
	}
	w = call(d, "GET", "/oauth/google/callback?error=access_denied", "")
	if !strings.Contains(w.Header().Get("Location"), "error=Sign-in+was+cancelled") {
		t.Fatalf("cancel: %s", w.Header().Get("Location"))
	}

	if w := call(d, "PUT", "/api/v1/platform-apps/google-oauth-client", `{"web":{}}`); w.Code != 422 {
		t.Fatalf("bad client: %d", w.Code)
	}
	if w := call(d, "PUT", "/api/v1/platform-apps/google-oauth-client", `{"installed":{}}`); w.Code != 200 {
		t.Fatalf("good client: %d %s", w.Code, w.Body)
	}
	if w := call(d, "GET", "/api/v1/platform-apps", ""); !strings.Contains(w.Body.String(), `"configured":true`) {
		t.Fatalf("apps: %s", w.Body)
	}
	if w := call(d, "POST", "/api/v1/accounts/a1/sync", ""); w.Code != 429 {
		t.Fatalf("quota error should be 429, got %d", w.Code)
	}

	// Local release time is read in antro's zone (Taipei, UTC+8); quotes from "Copy as path" are stripped.
	w = call(d, "POST", "/api/v1/accounts/a1/uploads", `{"file":"\"D:\\v.mp4\"","title":"Devlog","release_at":"2026-12-24T18:00","fields":{"made_for_kids":false}}`)
	if w.Code != 202 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if fu.got.ReleaseAt == nil || !fu.got.ReleaseAt.Equal(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)) || fu.got.MediaPath != `D:\v.mp4` {
		t.Fatalf("post %+v", fu.got)
	}
	w = call(d, "POST", "/api/v1/accounts/a1/uploads", `{"file":"x.mp4","title":""}`)
	var e struct {
		Error struct {
			Details []platform.Problem `json:"details"`
		} `json:"error"`
	}
	json.Unmarshal(w.Body.Bytes(), &e)
	if w.Code != 422 || len(e.Error.Details) != 1 || e.Error.Details[0].Field != "title" {
		t.Fatalf("problems: %d %s", w.Code, w.Body)
	}
	if w := call(d, "POST", "/api/v1/accounts/a1/uploads", `{"file":"x.mp4","title":"t","release_at":"2020-01-01T00:00"}`); w.Code != 422 {
		t.Fatalf("past release: %d", w.Code)
	}
}

type fakeBrands struct{}

func (fakeBrands) Create(_ context.Context, name, color string) (store.Brand, error) {
	if name == "" {
		return store.Brand{}, errors.Join(errors.New("invalid brand"), errors.New("a brand name needs 1 to 60 characters"))
	}
	return store.Brand{ID: "b3", Name: name}, nil
}
func (fakeBrands) Update(_ context.Context, id, name, color string) (store.Brand, error) {
	if id == "nope" {
		return store.Brand{}, store.ErrNotFound
	}
	return store.Brand{ID: id, Name: name}, nil
}

func TestBrandEndpoints(t *testing.T) {
	d := Deps{Port: 7373, Store: fakeStore{}, Accounts: &fakeAccounts{secrets: map[string][]byte{}}, Brands: fakeBrands{}}
	if w := call(d, "POST", "/api/v1/brands", `{"name":"Blondie Games"}`); w.Code != 201 || !strings.Contains(w.Body.String(), "Blondie Games") {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	w := call(d, "POST", "/api/v1/brands", `{"name":""}`)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "1 to 60 characters") || strings.Contains(w.Body.String(), "invalid brand") {
		t.Fatalf("invalid: %d %s", w.Code, w.Body)
	}
	if w := call(d, "PATCH", "/api/v1/brands/brand-a", `{"name":"Dev Logs"}`); w.Code != 200 {
		t.Fatalf("rename: %d", w.Code)
	}
	if w := call(d, "PATCH", "/api/v1/brands/nope", `{"name":"x"}`); w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
}
