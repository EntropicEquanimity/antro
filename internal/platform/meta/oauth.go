package meta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"golang.org/x/oauth2"
)

// Provider is the OAuth app name shared by Instagram and Facebook.
const Provider = "meta"

// AppSecretName is where the Meta app's ID and secret are kept (sealed).
const AppSecretName = "meta-app"

// TokenType makes the oauth2 client send "Authorization: OAuth <token>",
// which both the Graph API and rupload.facebook.com accept.
const TokenType = "OAuth"

// Scopes asked at sign-in (docs/SPEC.md §7.2, §7.3). With the app in
// Development mode they work for the app's own admins without App Review.
var Scopes = []string{
	"instagram_basic", "instagram_content_publish", "instagram_manage_insights",
	"pages_show_list", "pages_read_engagement", "pages_manage_posts", "pages_read_user_content",
	"read_insights", "business_management",
}

// App is the Meta app's credentials.
type App struct {
	ID     string `json:"app_id"`
	Secret string `json:"app_secret"`
}

// ParseAppJSON checks the pasted app credentials: {"app_id": "...", "app_secret": "..."}.
func ParseAppJSON(b []byte) (App, error) {
	var a App
	if err := json.Unmarshal(b, &a); err != nil {
		return a, errors.New(`paste JSON like {"app_id": "123…", "app_secret": "abc…"}`)
	}
	a.ID, a.Secret = strings.TrimSpace(a.ID), strings.TrimSpace(a.Secret)
	if a.ID == "" || a.Secret == "" {
		return a, errors.New(`both "app_id" and "app_secret" are needed (Meta app dashboard → App settings → Basic)`)
	}
	for _, c := range a.ID {
		if c < '0' || c > '9' {
			return a, errors.New(`"app_id" should be only digits`)
		}
	}
	return a, nil
}

// Core is the shared Meta connector. Instagram and Facebook embed it, so a
// sign-in started from either platform connects both.
type Core struct {
	Graph Graph
	// AppConfig returns the app credentials JSON, or platform.ErrNotConfigured.
	AppConfig func(ctx context.Context) ([]byte, error)
	// DialogBase is where the sign-in page lives (tests override it).
	DialogBase string
}

func (*Core) Provider() string { return Provider }

// RedirectHost makes the sign-in come back to http://localhost:<port>.
// Meta's "Enforce HTTPS" blocks http redirects except for the host name
// "localhost" (apps in Development mode); 127.0.0.1 is refused.
func (*Core) RedirectHost() string { return "localhost" }

// OAuthConfig implements platform.OAuthConnector.
func (c *Core) OAuthConfig(ctx context.Context) (*oauth2.Config, error) {
	if c.AppConfig == nil {
		return nil, platform.ErrNotConfigured
	}
	b, err := c.AppConfig(ctx)
	if err != nil {
		return nil, err
	}
	app, err := ParseAppJSON(b)
	if err != nil {
		return nil, err
	}
	dialog := orDefault(c.DialogBase, "https://www.facebook.com")
	return &oauth2.Config{
		ClientID:     app.ID,
		ClientSecret: app.Secret,
		Endpoint:     oauth2.Endpoint{AuthURL: dialog + "/" + c.Graph.V() + "/dialog/oauth", TokenURL: c.Graph.URL("oauth/access_token", nil), AuthStyle: oauth2.AuthStyleInParams},
		Scopes:       Scopes,
	}, nil
}

// AuthOptions asks Meta to show the account and Page chooser every time.
func (*Core) AuthOptions() []oauth2.AuthCodeOption {
	return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("auth_type", "rerequest")}
}

type page struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Username    string `json:"username"`
	AccessToken string `json:"access_token"`
	Picture     struct {
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	} `json:"picture"`
	IG *struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Name     string `json:"name"`
		Picture  string `json:"profile_picture_url"`
	} `json:"instagram_business_account"`
}

// pages lists the Pages the token can manage, with their tokens.
func (c *Core) pages(ctx context.Context, hc *http.Client) ([]page, error) {
	q := url.Values{"fields": {"id,name,username,access_token,picture{url},instagram_business_account{id,username,name,profile_picture_url}"}, "limit": {"100"}}
	var out []page
	next := c.Graph.URL("me/accounts", q)
	for i := 0; next != "" && i < 10; i++ {
		req, err := http.NewRequestWithContext(ctx, "GET", next, nil)
		if err != nil {
			return nil, err
		}
		var r struct {
			Data   []page `json:"data"`
			Paging struct {
				Next string `json:"next"`
			} `json:"paging"`
		}
		if err := Do(hc, req, &r); err != nil {
			return nil, err
		}
		out = append(out, r.Data...)
		next = r.Paging.Next
	}
	return out, nil
}

func handle(username, name string) string {
	if username != "" {
		return "@" + username
	}
	return name
}

func infos(ps []page) (fb, ig []platform.AccountInfo) {
	for _, p := range ps {
		fb = append(fb, platform.AccountInfo{PlatformAccountID: p.ID, Handle: handle(p.Username, p.Name), DisplayName: p.Name, AvatarURL: p.Picture.Data.URL})
		if p.IG != nil {
			n := p.IG.Name
			if n == "" {
				n = p.IG.Username
			}
			ig = append(ig, platform.AccountInfo{PlatformAccountID: p.IG.ID, Handle: handle(p.IG.Username, n), DisplayName: n, AvatarURL: p.IG.Picture})
		}
	}
	return
}

// Discover implements platform.OAuthConnector: the Pages and Instagram
// accounts the signed-in client can reach.
func (c *Core) Discover(ctx context.Context, hc *http.Client) ([]platform.AccountInfo, error) {
	ps, err := c.pages(ctx, hc)
	if err != nil {
		return nil, err
	}
	fb, ig := infos(ps)
	return append(fb, ig...), nil
}

// Grants implements platform.GrantConnector. It swaps the short-lived sign-in
// token for a long-lived one, then lists the Pages (and the Instagram accounts
// linked to them) with their Page tokens, which do not expire while the
// person stays an admin of the Page and the app stays installed.
func (c *Core) Grants(ctx context.Context, _ *http.Client, signIn *oauth2.Token) ([]platform.Grant, error) {
	cfg, err := c.OAuthConfig(ctx)
	if err != nil {
		return nil, err
	}
	hc := http.DefaultClient
	if v, ok := ctx.Value(oauth2.HTTPClient).(*http.Client); ok && v != nil {
		hc = v
	}
	var long struct {
		AccessToken string `json:"access_token"`
	}
	q := url.Values{"grant_type": {"fb_exchange_token"}, "client_id": {cfg.ClientID}, "client_secret": {cfg.ClientSecret}, "fb_exchange_token": {signIn.AccessToken}}
	if err := c.Graph.Get(ctx, hc, "oauth/access_token", q, &long); err != nil {
		return nil, fmt.Errorf("could not get a long-lived Meta token: %w", err)
	}
	user := oauth2.NewClient(context.WithValue(ctx, oauth2.HTTPClient, hc), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: long.AccessToken, TokenType: TokenType}))
	ps, err := c.pages(ctx, user)
	if err != nil {
		return nil, err
	}
	if len(ps) == 0 {
		return nil, c.noPagesError(ctx, user)
	}
	var out []platform.Grant
	for _, p := range ps {
		if p.AccessToken == "" {
			continue // the person can't publish as this Page
		}
		tok := &oauth2.Token{AccessToken: p.AccessToken, TokenType: TokenType}
		fb, ig := infos([]page{p})
		out = append(out, platform.Grant{Platform: "facebook", Account: fb[0], Token: tok})
		if len(ig) > 0 {
			out = append(out, platform.Grant{Platform: "instagram", Account: ig[0], Token: tok})
		}
	}
	return out, nil
}

// noPagesHelp is the checklist shown when a Meta sign-in returns no Page.
const noPagesHelp = "Check: (1) the brand has a Facebook Page and your Facebook account is its admin; " +
	"(2) the Instagram account is a Creator or Business account linked to that Page (Instagram: Edit profile > Page); " +
	"(3) in Meta's sign-in window, choose Edit settings and tick the Page and the Instagram account " +
	"(if the Page belongs to a business portfolio, tick that business as well); then press Connect again."

// noPagesError explains an empty Page list: it asks Meta which permissions
// the person actually granted, so the message can say whether they unticked
// the Pages or Meta never offered them.
func (c *Core) noPagesError(ctx context.Context, hc *http.Client) error {
	var r struct {
		Data []struct {
			Permission string `json:"permission"`
			Status     string `json:"status"`
		} `json:"data"`
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.Graph.URL("me/permissions", nil), nil)
	if err == nil {
		err = Do(hc, req, &r)
	}
	if err == nil {
		granted := map[string]bool{}
		for _, d := range r.Data {
			granted[d.Permission] = d.Status == "granted"
		}
		if !granted["pages_show_list"] {
			return errors.New("Meta did not grant permission to list your Pages (pages_show_list). In the sign-in window keep every permission ticked. " + noPagesHelp)
		}
	}
	return errors.New("Meta signed you in but returned no Facebook Page. " + noPagesHelp)
}
