package app

import (
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
	"html/template"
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
			g := appGuides[def.Name]
			hint := GoogleClientFile(a.Cfg)
			if def.Name == meta.AppSecretName {
				hint = MetaAppFile(a.Cfg)
			}
			p.Apps = append(p.Apps, web.AppCard{Name: def.Name, Label: def.Label, Configured: ok, FileHint: hint, Steps: g.steps(hint), Placeholder: g.placeholder, Fields: g.fields})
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
				manual := pl != nil && pl.Mode() == platform.Manual
				f, fok := v.Stats[platform.MetricFollowers]
				bc.Accounts = append(bc.Accounts, web.AccountCard{
					ID: v.ID, BrandID: v.BrandID, Platform: v.Platform, PlatformName: v.PlatformName,
					Name: v.DisplayName, Handle: v.Handle, Avatar: v.AvatarURL,
					Status: v.Status, StatusLabel: statusLabels[v.Status],
					FollowerLabel: followerLabel(v.Platform), PostsLabel: postsLabel(v.Platform),
					Followers: f, Views: v.Stats[platform.MetricViews], Posts: v.Stats[platform.MetricPosts], HasStats: fok,
					LastSync: v.LastSyncAt, CanUpload: (canPub || manual) && v.Status == store.StatusConnected, Manual: manual,
				})
			}
			// One account per platform per brand: offer Connect only for platforms the brand lacks.
			for _, pl := range a.Platforms.All() {
				if _, ok := pl.(platform.OAuthConnector); ok && !has[pl.ID()] {
					bc.Connect = append(bc.Connect, web.ConnectLink{Platform: pl.ID(), Label: connectLabel(pl), Ready: ready[pl.ID()]})
				}
				if pl.Mode() == platform.Manual && !has[pl.ID()] {
					bc.Manual = append(bc.Manual, web.ConnectLink{Platform: pl.ID(), Label: pl.Capabilities().Name, Ready: true})
				}
			}
			p.Brands = append(p.Brands, bc)
		}
		usage, err := a.Quota.Report(ctx)
		if err != nil {
			return nil, err
		}
		labels := map[string]string{"youtube/videos.insert": "YouTube uploads", "youtube/default": "YouTube API units", "youtube/search.list": "YouTube searches", "facebook/reels": "Facebook Reels"}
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

func followerLabel(platform string) string {
	if platform == "youtube" {
		return "subscribers"
	}
	return "followers"
}

func postsLabel(platform string) string {
	if platform == "youtube" {
		return "videos"
	}
	return "posts"
}

type appGuide struct {
	steps       func(fileHint string) []template.HTML
	placeholder string
	fields      []web.AppField
}

// appGuides are the one-time setup steps shown on the Accounts page, per
// platform app. docs/meta-setup.md has the long version for Meta.
var appGuides = map[string]appGuide{
	"google-oauth-client": {
		placeholder: `{"installed":{"client_id":"…apps.googleusercontent.com", …}}`,
		steps: func(f string) []template.HTML {
			return []template.HTML{
				`In <a href="https://console.cloud.google.com/auth/overview" target="_blank" rel="noopener">Google Auth Platform</a>, create a project with audience <b>External</b> and add your Google account under <b>Audience → Test users</b>. Then create an OAuth client of type <b>Desktop app</b>. (Personal mode only works if your channel is on your own Google account, not a Brand Account.)`,
				`In that project enable <b>YouTube Data API v3</b> and <b>YouTube Analytics API</b> (APIs &amp; Services → Library).`,
				`While the app is in <b>Testing</b>, Google ends the sign-in after 7 days and antro marks the channel "Needs reconnect". <b>Publish app</b> (Audience page) removes that limit.`,
				template.HTML(`Download the client's JSON. Either save it as <code>` + template.HTMLEscapeString(f) + `</code> and restart antro, or paste it here.`),
			}
		},
	},
	"meta-app": {
		fields: []web.AppField{
			{Key: "app_id", Label: "App ID", Hint: template.HTML(`The number at the top of your app's <a href="https://developers.facebook.com/apps/" target="_blank" rel="noopener">dashboard</a> (App settings → Basic).`)},
			{Key: "app_secret", Label: "App secret", Hint: template.HTML("On the same page: click Show next to App secret and copy it."), Secret: true},
		},
		placeholder: `{"app_id": "1234567890", "app_secret": "…"}`,
		steps: func(f string) []template.HTML {
			return []template.HTML{
				`Each brand needs a <b>Facebook Page</b>, and each Instagram account must be a <b>Creator or Business</b> account <b>linked to that Page</b> (Instagram → Edit profile → Page).`,
				`At <a href="https://developers.facebook.com/apps/" target="_blank" rel="noopener">developers.facebook.com</a> create an app (type <b>Business</b>). Add the use cases <b>Manage messaging and content on Instagram</b> (choose <i>API setup with Facebook Login</i>) and <b>Manage everything on your Page</b>, and add all their permissions.`,
				`If Meta says <b>"Invalid Scopes"</b>, a permission is missing: in <b>Use cases</b>, open each use case, <b>Customize</b>, and <b>Add</b> the missing permissions (Instagram: <i>API setup with Facebook Login → Add all required permissions</i>, plus <code>instagram_manage_insights</code>; Page: <code>pages_manage_posts</code>, <code>pages_read_user_content</code>, <code>read_insights</code>). Full list in <code>docs/meta-setup.md</code>.`,
				`Under <b>App settings → Basic</b> type <code>localhost</code> into <b>App Domains</b>, then <b>Add platform → Website</b> with Site URL <code>http://localhost:7373/</code>, and save. Under <b>Facebook Login → Settings</b> do <b>not</b> add a redirect address for antro: while your app is in <b>Development</b> mode Meta allows <code>http://localhost</code> automatically, and its dashboard refuses to add it. If you added <code>127.0.0.1</code> earlier, remove it. You are the app's admin, so no App Review is needed for your own accounts. (Publishing the app <b>Live</b> would block this sign-in, so keep it in Development.)`,
				template.HTML(`Copy <b>App ID</b> and <b>App secret</b> (App settings → Basic) into the two boxes below. (Advanced: you can also save JSON as <code>` + template.HTMLEscapeString(f) + `</code> and restart antro.)`),
				`Press <b>Connect</b> on a brand. In Meta's window pick <b>only that brand's Page and Instagram account</b>. One sign-in connects both. Full guide: <code>docs/meta-setup.md</code>.`,
			}
		},
	},
}

func connectLabel(pl platform.Platform) string {
	if pl.ID() == "youtube" {
		return "YouTube channel"
	}
	return pl.Capabilities().Name
}
