package web

import (
	"html/template"
	"time"
)

// AccountsPage is the view model of the Accounts page. The composition root
// fills it from the services; the template only formats it.
type AccountsPage struct {
	Notice, Error string
	Warning       string // a sign-in that did not do what was asked
	Apps          []AppCard
	Brands        []BrandCard
	Quota         []QuotaCard
	Zone          string
	Reconnect     string    // account id the header link asked to reconnect
	Published     bool      // the Google app is published (no 7-day expiry)
	ShowMeta      bool      // Instagram/Facebook chosen in the platform picker
	MoreApps      []AppCard // apps for platforms not chosen, folded under "More platforms"
	Found         string    // name of a client file found in Downloads, "" = none
}

// AppCard is a platform app the person sets up once.
type AppCard struct {
	Name, Label string
	Configured  bool
	FileHint    string          // where a downloaded client file is picked up automatically
	Steps       []template.HTML // one-time setup steps (trusted, written in this program)
	Placeholder string          // example of what to paste
	Fields      []AppField      // plain input fields; when set they replace the JSON box (JSON stays under "paste JSON instead")
}

// AppField is one plain input of an app's setup form.
type AppField struct {
	Key, Label string
	Hint       template.HTML // trusted, written in this program
	Secret     bool          // masked, with a show/hide toggle
}

// BrandCard groups a brand's accounts.
type BrandProfileCard struct {
	Niche, Audience, Tone, Notes string
}

type BrandCard struct {
	ID, Name, Color string
	Profile         BrandProfileCard
	Accounts        []AccountCard
	Connect         []ConnectLink
	Manual          []ConnectLink // platforms added by typing the handle (X, TikTok)
}

// ConnectLink is a "Connect <platform>" button.
type ConnectLink struct {
	Platform, Label string
	Ready           bool // its platform app is set up
}

// AccountCard is one connected account.
type AccountCard struct {
	ID, BrandID, Platform     string
	PlatformName              string
	Name, Handle, Avatar      string
	Status, StatusLabel       string
	Followers, Views, Posts   float64
	FollowerLabel, PostsLabel string
	HasStats                  bool
	HasViews                  bool // the platform reported views, even 0
	LastSync                  *time.Time
	CanUpload                 bool
	Manual                    bool   // posts are made by hand (X, TikTok)
	Expiry                    string // "ends in 2 days" while the Google app is in Testing, else ""
	Expiring                  bool   // within a day of ending (or ended): offer Reconnect
}

// QuotaCard is one quota bucket.
type QuotaCard struct {
	Label       string
	Used, Limit int
	ResetsAt    time.Time
}
