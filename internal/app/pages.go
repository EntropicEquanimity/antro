package app

import (
	"net/http"
	"time"

	"github.com/EntropicEquanimity/antro/internal/httpapi"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/web"
)

var statusLabels = map[string]string{
	store.StatusConnected:    "Connected",
	store.StatusNeedsReauth:  "Needs reconnect",
	store.StatusNotConnected: "Not connected",
	store.StatusDisabled:     "Disabled",
}

// accountsPage builds the Accounts page view model.
func (a *App) accountsPage(apps []httpapi.AppDef) func(*http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		ctx := r.Context()
		p := web.AccountsPage{Notice: r.URL.Query().Get("connected"), Error: r.URL.Query().Get("error"), Zone: a.Cfg.Location().String()}
		ready := map[string]bool{} // platform id -> app configured
		for _, def := range apps {
			ok := a.Accounts.HasAppSecret(ctx, def.Name)
			p.Apps = append(p.Apps, web.AppCard{Name: def.Name, Label: def.Label, Configured: ok, FileHint: GoogleClientFile(a.Cfg)})
			for _, pl := range def.Platforms {
				ready[pl] = ok
			}
		}
		views, err := httpapi.ListAccountViews(ctx, a.Store, a.Platforms)
		if err != nil {
			return nil, err
		}
		brands, err := a.Store.Brands().List(ctx)
		if err != nil {
			return nil, err
		}
		for _, b := range brands {
			bc := web.BrandCard{ID: b.ID, Name: b.Name, Color: b.Color}
			has := map[string]bool{}
			for _, v := range views {
				if v.BrandID != b.ID {
					continue
				}
				has[v.Platform] = true
				pl, _ := a.Platforms.Get(v.Platform)
				_, canPub := pl.(platform.Publisher)
				f, fok := v.Stats[platform.MetricFollowers]
				bc.Accounts = append(bc.Accounts, web.AccountCard{
					ID: v.ID, BrandID: v.BrandID, Platform: v.Platform, PlatformName: v.PlatformName,
					Name: v.DisplayName, Handle: v.Handle, Avatar: v.AvatarURL,
					Status: v.Status, StatusLabel: statusLabels[v.Status],
					Followers: f, Views: v.Stats[platform.MetricViews], Posts: v.Stats[platform.MetricPosts], HasStats: fok,
					LastSync: v.LastSyncAt, CanUpload: canPub && v.Status == store.StatusConnected,
				})
			}
			// One account per platform per brand: offer Connect only for platforms the brand lacks.
			for _, pl := range a.Platforms.All() {
				if _, ok := pl.(platform.OAuthConnector); ok && !has[pl.ID()] {
					bc.Connect = append(bc.Connect, web.ConnectLink{Platform: pl.ID(), Label: pl.Capabilities().Name + " channel", Ready: ready[pl.ID()]})
				}
			}
			p.Brands = append(p.Brands, bc)
		}
		usage, err := a.Quota.Report(ctx)
		if err != nil {
			return nil, err
		}
		labels := map[string]string{"youtube/videos.insert": "YouTube uploads", "youtube/default": "YouTube API units", "youtube/search.list": "YouTube searches"}
		for _, u := range usage {
			if u.Bucket == "search.list" {
				continue // antro doesn't search
			}
			l := labels[u.Platform+"/"+u.Bucket]
			if l == "" {
				l = u.Platform + " " + u.Bucket
			}
			p.Quota = append(p.Quota, web.QuotaCard{Label: l, Used: u.Used, Limit: u.Limit, ResetsAt: u.ResetsAt.In(time.Local)})
		}
		if len(p.Quota) == 0 {
			p.Quota = []web.QuotaCard{{Label: "No platforms", ResetsAt: a.Clock.Now()}}
		}
		return p, nil
	}
}
