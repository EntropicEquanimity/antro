package app

import (
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
	"github.com/EntropicEquanimity/antro/internal/platform/youtube"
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
		prefs := httpapi.LoadPrefs(ctx, a.Store)
		p := web.AccountsPage{Notice: r.URL.Query().Get("connected"), Warning: r.URL.Query().Get("warning"), Error: r.URL.Query().Get("error"), Zone: a.Cfg.Location().String(),
			Reconnect: r.URL.Query().Get("reconnect"), Published: prefs.GooglePublished, ShowMeta: prefs.Uses("instagram") || prefs.Uses("facebook")}
		exp := map[string]expiring{}
		for _, e := range a.expiringSignIns(ctx) {
			exp[e.Account.ID] = e
		}
		ready := map[string]bool{} // platform id -> app configured
		for _, def := range apps {
			ok := a.Accounts.HasAppSecret(ctx, def.Name)
			g := appGuides[def.Name]
			hint := GoogleClientFile(a.Cfg)
			if def.Name == meta.AppSecretName {
				hint = MetaAppFile(a.Cfg)
			}
			card := web.AppCard{Name: def.Name, Label: def.Label, Configured: ok, FileHint: hint, Steps: g.steps(hint), Placeholder: g.placeholder, Fields: g.fields}
			if def.Name == youtube.AppSecretName && !ok && def.Find != nil {
				if f, found := def.Find(); found {
					p.Found = f.Name
				}
			}
			if def.Name == meta.AppSecretName && !p.ShowMeta && !ok {
				p.MoreApps = append(p.MoreApps, card) // Meta is optional: keep it out of the way
			} else {
				p.Apps = append(p.Apps, card)
			}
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
			bc := web.BrandCard{
				ID: b.ID, Name: b.Name, Color: b.Color,
				Profile: web.BrandProfileCard{Niche: b.Profile.Niche, Audience: b.Profile.Audience, Tone: b.Profile.Tone, Notes: b.Profile.Notes},
			}
			has := map[string]bool{}
			for _, v := range views {
				if v.BrandID != b.ID {
					continue
				}
				has[v.Platform] = true
				pl, _ := a.Platforms.Get(v.Platform)
				_, canPub := pl.(platform.Publisher)
				manual := pl != nil && pl.Mode() == platform.Manual
				e, isExp := exp[v.ID]
				f, fok := v.Stats[platform.MetricFollowers]
				viewCount, vok := v.Stats[platform.MetricViews]
				ac := web.AccountCard{
					ID: v.ID, BrandID: v.BrandID, Platform: v.Platform, PlatformName: v.PlatformName,
					Name: v.DisplayName, Handle: v.Handle, Avatar: v.AvatarURL,
					Status: v.Status, StatusLabel: statusLabels[v.Status],
					FollowerLabel: followerLabel(v.Platform), PostsLabel: postsLabel(v.Platform),
					Followers: f, Views: viewCount, Posts: v.Stats[platform.MetricPosts], HasStats: fok, HasViews: vok,
					LastSync: v.LastSyncAt, CanUpload: (canPub || manual) && v.Status == store.StatusConnected, Manual: manual,
				}
				if isExp {
					ac.Expiry = expiryText(e)
					ac.Expiring = e.Left <= warnBefore
				}
				bc.Accounts = append(bc.Accounts, ac)
			}
			// One account per platform per brand: offer Connect only for platforms the brand lacks.
			for _, pl := range a.Platforms.All() {
				if !prefs.Uses(pl.ID()) && !has[pl.ID()] {
					continue // not chosen in the platform picker; shown again once chosen
				}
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
				`<b>Make the project.</b> Open <a href="https://console.cloud.google.com/auth/overview" target="_blank" rel="noopener">Google Auth Platform</a>, press <b>Get started</b>, name it "antro", pick <b>External</b> as the audience, and use your own email for the contact fields.`,
				`<b>Turn on YouTube.</b> Open <a href="https://console.cloud.google.com/apis/library/youtube.googleapis.com" target="_blank" rel="noopener">YouTube Data API v3</a> and press <b>Enable</b>. Then do the same for <a href="https://console.cloud.google.com/apis/library/youtubeanalytics.googleapis.com" target="_blank" rel="noopener">YouTube Analytics API</a>.`,
				`<b>Create the key.</b> Open <a href="https://console.cloud.google.com/auth/clients/create" target="_blank" rel="noopener">Create OAuth client</a>, choose <b>Desktop app</b>, name it "antro", press <b>Create</b>, then <b>Download JSON</b>. (A "Web application" client will not work.)`,
				`<b>Stop the 7-day sign-out.</b> Google won't publish until the <a href="https://console.cloud.google.com/auth/branding" target="_blank" rel="noopener">Branding page</a> has an app name ("antro"), your support email, a <b>home page</b> and a <b>privacy policy</b> link. Use <code>https://entropicequanimity.github.io/antro-releases/</code> for the home page, <code>.../privacy.html</code> for the privacy policy and <code>.../terms.html</code> for the terms, add <code>entropicequanimity.github.io</code> under Authorized domains, and Save. Then open the <a href="https://console.cloud.google.com/auth/audience" target="_blank" rel="noopener">Audience page</a>, press <b>Publish app</b> and <b>Confirm</b> until it says <b>In production</b>. Google may then show "Your app requires verification": <b>ignore it</b>, antro doesn't need it for your own channels. When you connect, Google says "hasn't verified this app": choose <b>Advanced</b>, then <b>Go to antro</b>. If you'd rather skip this step, add yourself under <b>Test users</b> instead and antro reminds you to reconnect weekly.`,
				template.HTML(`<b>Give the file to antro.</b> Drop the downloaded file in the box below (antro also looks in your Downloads folder and offers it by itself). Or save it as <code>` + template.HTMLEscapeString(f) + `</code> and restart antro, or paste the text under "Paste JSON instead".`),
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
