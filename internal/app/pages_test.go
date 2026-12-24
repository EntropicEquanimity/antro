package app

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/config"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/web"
)

// A reported 0 views is a figure to show; no views metric at all is not.
func TestAccountsPageViewsPresence(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Dir = t.TempDir()
	cfg.Data.MediaDir = cfg.Data.Dir + "/media"
	ctx := context.Background()
	a, err := New(ctx, cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(a.Store.Brands().Create(ctx, store.Brand{ID: "bv", Name: "Views", CreatedAt: time.Now()}))
	must(a.Store.Accounts().Create(ctx, store.Account{ID: "zero", BrandID: "bv", Platform: "youtube", PlatformAccountID: "1", Mode: "auto", Status: store.StatusConnected}))
	must(a.Store.Accounts().Create(ctx, store.Account{ID: "none", BrandID: "bv", Platform: "instagram", PlatformAccountID: "2", Mode: "auto", Status: store.StatusConnected}))
	must(a.Store.Stats().Add(ctx, []store.StatPoint{
		{AccountID: "zero", Metric: platform.MetricViews, At: time.Now(), Value: 0},
		{AccountID: "none", Metric: platform.MetricFollowers, At: time.Now(), Value: 3},
	}))
	data, err := a.accountsPage(nil)(httptest.NewRequest("GET", "/accounts", nil))
	must(err)
	has := map[string]bool{}
	for _, b := range data.(web.AccountsPage).Brands {
		for _, c := range b.Accounts {
			has[c.ID] = c.HasViews
		}
	}
	if len(has) != 2 || !has["zero"] || has["none"] {
		t.Fatalf("HasViews = %v", has)
	}
}

// The sign-in callback hands its sentences to the Accounts page in the address.
func TestAccountsPageSignInMessages(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Dir = t.TempDir()
	cfg.Data.MediaDir = cfg.Data.Dir + "/media"
	a, err := New(context.Background(), cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	data, err := a.accountsPage(nil)(httptest.NewRequest("GET", "/accounts?connected=Done.&warning=Careful.", nil))
	if err != nil {
		t.Fatal(err)
	}
	if p := data.(web.AccountsPage); p.Notice != "Done." || p.Warning != "Careful." {
		t.Fatalf("notice %q, warning %q", p.Notice, p.Warning)
	}
}
