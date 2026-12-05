package app

import (
	"net/http"
	"runtime"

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
}

// SetupPage is the Setup guide (docs/SPEC.md §16).
type SetupPage struct {
	Steps       []SetupStep
	Done, Total int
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
			Optional: true, Link: "/settings#notifications", Text: "Send a test",
			How: []string{"Settings → Notifications → Send a test notification. You should see it in the bell and as a Windows notification."}},
		{Title: "Keep antro up to date", Why: "New versions arrive by themselves from the releases page.",
			Done: !st.Dev && st.Mode != update.Off, Optional: st.Dev, Link: "/settings#updates", Text: "Open Updates"},
		{Title: "Backups are running", Why: "A daily copy of the database lives in the data folder.",
			Done: len(copies) > 0, Link: "/settings#backups", Text: "Open Backups"},
	}
	p := SetupPage{Steps: steps}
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
