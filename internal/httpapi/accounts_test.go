package httpapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/accounts"
	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/quota"
	"github.com/EntropicEquanimity/antro/internal/store"
)

type fakeAccounts struct {
	finishErr error
	finished  []accounts.Connected
	secrets   map[string][]byte
}

func (f *fakeAccounts) StartConnect(_ context.Context, p, b string) (string, error) {
	if p != "youtube" {
		return "", platform.ErrNotConfigured
	}
	return "https://accounts.example/auth?state=s", nil
}
func (f *fakeAccounts) FinishConnect(_ context.Context, state, code string) ([]accounts.Connected, error) {
	if f.finishErr != nil {
		return nil, f.finishErr
	}
	return f.finished, nil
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
	fa := &fakeAccounts{secrets: map[string][]byte{}, finished: []accounts.Connected{
		connected("youtube", "Dev Channel", "", "brand-a", "brand-a", ""),
	}}
	d := Deps{Port: 7373, Store: brandNames{}, Accounts: fa, Location: taipei,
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
	if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/accounts?connected=Connected+Dev+Channel+to+Alpha.") {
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
func (fakeBrands) UpdateProfile(_ context.Context, id string, p store.BrandProfile) (store.Brand, error) {
	if id == "nope" {
		return store.Brand{}, store.ErrNotFound
	}
	return store.Brand{ID: id, Profile: p}, nil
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

func (f *fakeAccounts) AddManual(_ context.Context, platformID, brandID, handle, _ string) (store.Account, error) {
	return store.Account{ID: "m1", Platform: platformID, BrandID: brandID, Handle: handle, Status: store.StatusConnected, Mode: "manual"}, nil
}

type brandNames struct{ fakeStore }

func (brandNames) Brands() store.BrandRepo { return brandRepo{} }

type brandRepo struct{ store.BrandRepo }

func (brandRepo) Get(_ context.Context, id string) (store.Brand, error) {
	name, ok := map[string]string{"brand-a": "Alpha", "brand-b": "Beta"}[id]
	if !ok {
		return store.Brand{}, store.ErrNotFound
	}
	return store.Brand{ID: id, Name: name}, nil
}

func connected(platformID, name, handle, brandID, requested, previous string) accounts.Connected {
	return accounts.Connected{Account: store.Account{Platform: platformID, DisplayName: name, Handle: handle, BrandID: brandID},
		RequestedBrandID: requested, Previous: previous}
}

func TestOAuthCallbackSaysWhatWasConnected(t *testing.T) {
	const brandName = " Google's list shows a Brand Account channel under the Brand Account's name, which can differ from the channel's name (see myaccount.google.com/brandaccounts)."
	for _, c := range []struct {
		name            string
		accounts        []accounts.Connected
		connected, warn string
	}{
		{"new channel", []accounts.Connected{connected("youtube", "Entropy", "@entropy", "brand-a", "brand-a", "")},
			"Connected Entropy (@entropy) to Alpha. Not the channel you meant? Disconnect it and press Connect again." + brandName, ""},
		{"reconnect", []accounts.Connected{connected("youtube", "Entropy", "@entropy", "brand-a", "brand-a", store.StatusNeedsReauth)},
			"Reconnected Entropy (@entropy) under Alpha.", ""},
		{"other brand", []accounts.Connected{connected("youtube", "Entropy", "@entropy", "brand-a", "brand-b", store.StatusConnected)},
			"", "Google returned Entropy (@entropy), which already belongs to Alpha. Its sign-in was refreshed and nothing was added to Beta. Try again and pick the other channel in Google's window." + brandName},
		{"disconnected, other brand", []accounts.Connected{connected("youtube", "Entropy", "", "brand-a", "brand-b", store.StatusNotConnected)},
			"", "Google returned Entropy, which already belongs to Alpha (it was disconnected there and kept for its post history). This sign-in connected it under Alpha again, and nothing was added to Beta. Try again and pick the other channel in Google's window." + brandName},
		{"several accounts", []accounts.Connected{
			connected("facebook", "New Page", "", "brand-b", "brand-b", ""),
			connected("instagram", "Mine", "@mine", "brand-b", "brand-b", store.StatusConnected),
			connected("facebook", "Old Page", "", "brand-a", "brand-b", store.StatusConnected),
		}, "Connected New Page to Beta. Reconnected Mine (@mine) under Beta.",
			"The sign-in returned Old Page, which already belongs to Alpha. Its sign-in was refreshed and it was not added to Beta."},
		{"only other brands, not YouTube", []accounts.Connected{connected("facebook", "Old Page", "", "brand-a", "brand-b", store.StatusConnected)},
			"", "The sign-in returned Old Page, which already belongs to Alpha. Its sign-in was refreshed and nothing was added to Beta. Try again and pick the other account in the sign-in window."},
	} {
		fa := &fakeAccounts{finished: c.accounts}
		w := call(Deps{Port: 7373, Store: brandNames{}, Accounts: fa}, "GET", "/oauth/google/callback?state=s&code=c", "")
		u, err := url.Parse(w.Header().Get("Location"))
		if w.Code != 303 || err != nil || u.Path != "/accounts" {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Header().Get("Location"))
		}
		if got := u.Query().Get("connected"); got != c.connected {
			t.Errorf("%s: connected\n got %q\nwant %q", c.name, got, c.connected)
		}
		if got := u.Query().Get("warning"); got != c.warn {
			t.Errorf("%s: warning\n got %q\nwant %q", c.name, got, c.warn)
		}
	}
}
