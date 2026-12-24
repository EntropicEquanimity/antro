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
