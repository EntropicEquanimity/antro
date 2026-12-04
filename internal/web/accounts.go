package web

import "time"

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
	FileHint    string // where a downloaded client file is picked up automatically
}

// BrandCard groups a brand's accounts.
type BrandCard struct {
	ID, Name, Color string
	Accounts        []AccountCard
	Connect         []ConnectLink
}

// ConnectLink is a "Connect <platform>" button.
type ConnectLink struct {
	Platform, Label string
	Ready           bool // its platform app is set up
}

// AccountCard is one connected account.
type AccountCard struct {
	ID, BrandID, Platform   string
	PlatformName            string
	Name, Handle, Avatar    string
	Status, StatusLabel     string
	Followers, Views, Posts float64
	HasStats                bool
	LastSync                *time.Time
	CanUpload               bool
}

// QuotaCard is one quota bucket.
type QuotaCard struct {
	Label       string
	Used, Limit int
	ResetsAt    time.Time
}
