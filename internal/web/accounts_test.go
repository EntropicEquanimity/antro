package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountsPageShowsZeroViews(t *testing.T) {
	for _, has := range []bool{true, false} {
		page := AccountsPage{
			Brands: []BrandCard{{ID: "b", Accounts: []AccountCard{{ID: "a", HasStats: true, HasViews: has}}}},
			Quota:  []QuotaCard{{Label: "q"}},
		}
		h, err := New(Options{Data: map[string]func(*http.Request) (any, error){
			"accounts": func(*http.Request) (any, error) { return page, nil },
		}})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/accounts", nil))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if got := strings.Contains(w.Body.String(), "<b>0</b> views"); got != has {
			t.Errorf("HasViews %v: views shown = %v", has, got)
		}
	}
}

// A sign-in that landed on another brand's channel must not look like success.
func TestAccountsPageSignInBanners(t *testing.T) {
	for _, c := range []struct {
		page          AccountsPage
		want, notWant string
	}{
		{AccountsPage{Notice: "Connected X to Alpha."}, `<div class="banner ok-banner">Connected X to Alpha.</div>`, "warn-banner"},
		{AccountsPage{Warning: "X already belongs to Alpha."}, `<div class="banner warn-banner">X already belongs to Alpha.</div>`, "ok-banner"},
	} {
		c.page.Quota = []QuotaCard{{Label: "q"}}
		h, err := New(Options{Data: map[string]func(*http.Request) (any, error){
			"accounts": func(*http.Request) (any, error) { return c.page, nil },
		}})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/accounts", nil))
		body := w.Body.String()
		if !strings.Contains(body, c.want) || strings.Contains(body, c.notWant) {
			t.Errorf("want %s and no %s:\n%s", c.want, c.notWant, body)
		}
	}
}
