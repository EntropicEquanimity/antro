package web

import (
	"html/template"
	"time"
)

// AccountsPage is the view model of the Accounts page. The composition root
// fills it from the services; the template only formats it.
type AccountsPage struct {
	Notice, Error string
	Apps          []AppCard
	Brands        []BrandCard
	Quota         []QuotaCard
	Zone          string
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
type BrandCard struct {
	ID, Name, Color string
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
	LastSync                  *time.Time
	CanUpload                 bool
	Manual                    bool // posts are made by hand (X, TikTok)
}

// QuotaCard is one quota bucket.
type QuotaCard struct {
	Label       string
	Used, Limit int
	ResetsAt    time.Time
}
