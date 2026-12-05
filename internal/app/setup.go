package app

import (
	"context"
	"net/http"
	"runtime"

	"github.com/EntropicEquanimity/antro/internal/httpapi"
	"github.com/EntropicEquanimity/antro/internal/launcher"
	"github.com/EntropicEquanimity/antro/internal/platform/facebook"
	"github.com/EntropicEquanimity/antro/internal/platform/instagram"
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
	"github.com/EntropicEquanimity/antro/internal/platform/tiktok"
	"github.com/EntropicEquanimity/antro/internal/platform/x"
	"github.com/EntropicEquanimity/antro/internal/platform/youtube"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/update"
)

// SetupStep is one line of the Setup guide. Done is worked out from antro's
// own state each time the page opens, so the guide never goes stale.
type SetupStep struct {
	Title, Why string
	Done       bool
	Optional   bool
	Link, Text string   // where to do it in the dashboard
	How        []string // short numbered instructions, shown folded
	Action     string   // a button that records "I did this": "published" (the Google app)
	External   string   // a link to another site that opens in a new tab
	ExtText    string
}

// PlatformChoice is one tick box of the "Which platforms?" picker.
type PlatformChoice struct {
	ID, Label, Note string
	On              bool
}

// SetupPage is the Setup guide (docs/SPEC.md §16).
type SetupPage struct {
	Steps       []SetupStep
	Done, Total int
	Choices     []PlatformChoice
	Chosen      bool // the picker was answered before
}

func (a *App) setupPage(r *http.Request) (any, error) {
	ctx := r.Context()
	accts, err := a.Store.Accounts().List(ctx)
	if err != nil {
		return nil, err
	}
	connected := func(plats ...string) bool {
		for _, ac := range accts {
			for _, p := range plats {
				if ac.Platform == p && ac.Status == store.StatusConnected {
					return true
				}
			}
		}
		return false
	}
	prefs := httpapi.LoadPrefs(ctx, a.Store)
	ags, _ := a.Agents.List(ctx)
	st := a.Updates.Status(ctx)
	copies := a.Backups.List()

	steps := []SetupStep{
		{Title: "Start antro when you sign in to Windows", Why: "Scheduled releases that antro holds itself (Instagram) and reminders only happen while antro runs.",
			Done: launcher.StartupInstalled(), Optional: runtime.GOOS != "windows", Link: "", Text: "",
			How: []string{"Open a terminal (Windows key, type \"terminal\").", "Run: antro install", "It adds the desktop shortcut too, and opens the dashboard."}},
		{Title: "Google: save the app that lets antro upload to YouTube", Why: "Needed once. antro uses your own Google app, so no one else sees your channels.",
			Done: a.Accounts.HasAppSecret(ctx, youtube.AppSecretName), Link: "/accounts#app-" + youtube.AppSecretName, Text: "Open the Google app step",
			How: []string{"The Accounts page walks you through it: a Google Auth Platform project, an External app with you as test user, a Desktop app client, and the YouTube Data and Analytics APIs.", "Paste the client JSON there (or save it as google-client.json in the data folder)."}},
		{Title: "Publish the Google app so YouTube stays connected", Why: "While the app is in Testing, Google ends the sign-in every 7 days. Publishing it ends that. You will see a one-time \"Google hasn't verified this app\" screen when you reconnect: choose Advanced, then Go to antro.",
			Done: prefs.GooglePublished, Optional: true, Action: "published", External: "https://console.cloud.google.com/auth/audience", ExtText: "Open Google's Audience page",
			How: []string{"On the Audience page press Publish app, then Confirm.", "Then come back and press the button below. antro stops warning you about the 7 days.", "Reconnect your channel once afterwards (Accounts) so it gets a sign-in that does not expire."}},
		{Title: "Connect your YouTube channel", Why: "A Brand Account channel needs the External app above; sign in with the Google account that manages it.",
			Done: connected(youtube.ID), Link: "/accounts", Text: "Open Accounts",
			How: []string{"While the Google app is in Testing, Google ends the sign-in after 7 days: reconnect here, or publish the app to stop that."}},
		{Title: "Meta: save the app for Instagram and Facebook", Why: "Needed once. Skip this if you won't post to Instagram or Facebook from antro.",
			Done: a.Accounts.HasAppSecret(ctx, meta.AppSecretName), Optional: true, Link: "/accounts#app-" + meta.AppSecretName, Text: "Open the Meta app step",
			How: []string{"Make a Facebook Page per brand and switch each Instagram account to Creator or Business, linked to that Page.", "The Accounts page and docs/meta-setup.md list the rest."}},
		{Title: "Connect Instagram and Facebook", Why: "One Meta sign-in connects the brand's Page and its Instagram account.",
			Done: connected(instagram.ID, facebook.ID), Optional: true, Link: "/accounts", Text: "Open Accounts"},
		{Title: "Add your X and TikTok accounts", Why: "antro prepares each post and reminds you; you paste it into the app. Nothing to sign in to.",
			Done: connected(x.ID, tiktok.ID), Optional: true, Link: "/accounts", Text: "Open Accounts"},
		{Title: "Set up your first agent", Why: "Agents make drafts and submit them. Your release rules decide whether you approve each one or can veto it.",
			Done: len(ags) > 0, Link: "/agents", Text: "Open Agents",
			How: []string{"Run: antro agent add <name> (or use the Agents page). It prints a token once and the .mcp.json to give the agent."}},
		{Title: "Check that notifications reach you", Why: "Failed releases and posts that are due should not depend on you looking at the dashboard.",
			Done: notifyTested(ctx, a), Optional: true, Link: "/settings#notifications", Text: "Send a test",
			How: []string{"Settings → Notifications → Send a test notification. You should see it in the bell and as a Windows notification. This step turns green once a test has been sent."}},
		{Title: "Keep antro up to date", Why: "New versions arrive by themselves from the releases page.",
			Done: !st.Dev && st.Mode != update.Off, Optional: st.Dev, Link: "/settings#updates", Text: "Open Updates"},
		{Title: "Backups are running", Why: "A daily copy of the database lives in the data folder.",
			Done: len(copies) > 0, Link: "/settings#backups", Text: "Open Backups"},
	}
	// Show only the steps for the platforms the person uses.
	uses := func(ids ...string) bool {
		for _, id := range ids {
			if prefs.Uses(id) {
				return true
			}
		}
		return false
	}
	hide := map[string]bool{}
	if !uses(youtube.ID) {
		hide["Google: save the app that lets antro upload to YouTube"] = true
		hide["Publish the Google app so YouTube stays connected"] = true
		hide["Connect your YouTube channel"] = true
	}
	if !uses(instagram.ID, facebook.ID) {
		hide["Meta: save the app for Instagram and Facebook"] = true
		hide["Connect Instagram and Facebook"] = true
	}
	if !uses(x.ID, tiktok.ID) {
		hide["Add your X and TikTok accounts"] = true
	}
	var shown []SetupStep
	for _, st := range steps {
		if !hide[st.Title] {
			shown = append(shown, st)
		}
	}
	steps = shown
	p := SetupPage{Steps: steps, Chosen: prefs.Chosen, Choices: []PlatformChoice{
		{ID: "youtube", Label: "YouTube", Note: "antro uploads for you", On: prefs.Uses("youtube")},
		{ID: "x", Label: "X", Note: "antro prepares a kit, you post", On: prefs.Uses("x")},
		{ID: "tiktok", Label: "TikTok", Note: "antro prepares a kit, you post", On: prefs.Uses("tiktok")},
		{ID: "instagram", Label: "Instagram", Note: "needs a Meta app (set up later)", On: prefs.Uses("instagram")},
		{ID: "facebook", Label: "Facebook", Note: "needs a Meta app (set up later)", On: prefs.Uses("facebook")},
	}}
	for _, s := range steps {
		if s.Optional && !s.Done {
			continue
		}
		p.Total++
		if s.Done {
			p.Done++
		}
	}
	return p, nil
}

// notifyTested reports whether the person has sent themselves a test notification.
func notifyTested(ctx context.Context, a *App) bool {
	v, ok, _ := a.Store.Settings().Get(ctx, httpapi.KeyNotifyTested)
	return ok && v == "1"
}
