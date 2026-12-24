// Package accounts connects platform accounts and hands out authorised
// sessions. It runs the OAuth browser flow generically (state, PKCE, loopback
// redirect), keeps tokens sealed by the vault, refreshes them, marks accounts
// that need a new sign-in, and syncs account stats. Platform specifics come
// from the platform modules through the optional interfaces in package platform.
package accounts

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/vault"
	"golang.org/x/oauth2"
)

// CredOAuth is the credential kind for an OAuth token (access + refresh).
const CredOAuth = "oauth_token"

// pendingTTL is how long a started sign-in stays valid.
const pendingTTL = 15 * time.Minute

// Errors shown to the person.
var (
	ErrUnknownState = errors.New("this sign-in link has expired or was already used; start Connect again")
	ErrNoConnector  = errors.New("this platform does not connect through a browser sign-in")
)

// Options configure the service.
type Options struct {
	Store     store.Store
	Vault     vault.Vault
	Platforms *platform.Registry
	Clock     clock.Clock
	Bus       events.Bus
	Log       *slog.Logger
	// BaseURL is the dashboard's address, e.g. http://127.0.0.1:7373; the
	// OAuth redirect is BaseURL + /oauth/<provider>/callback.
	BaseURL string
	// HTTPClient is used for token exchange and refresh (tests swap it).
	HTTPClient *http.Client
}

// Service implements account connection and sessions.
type Service struct {
	o        Options
	mu       sync.Mutex
	pending  map[string]pending
	sessions map[string]*session
}

type pending struct {
	platform, brandID, verifier, redirect string
	expires                               time.Time
}

// New returns the service.
func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Bus == nil {
		o.Bus = events.NewMemory()
	}
	return &Service{o: o, pending: map[string]pending{}, sessions: map[string]*session{}}
}

// RedirectURL is the OAuth callback for provider.
func (s *Service) RedirectURL(provider string) string {
	return s.redirectURL(provider, "")
}

// redirectHostOverrider is implemented by connectors whose platform only
// accepts a particular host name in the redirect (Meta accepts http only for
// "localhost", not 127.0.0.1).
type redirectHostOverrider interface{ RedirectHost() string }

func (s *Service) redirectURL(provider, host string) string {
	base := strings.TrimRight(s.o.BaseURL, "/")
	if host != "" {
		if u, err := url.Parse(base); err == nil {
			u.Host = host + ":" + u.Port()
			if u.Port() == "" {
				u.Host = host
			}
			base = u.String()
		}
	}
	return base + "/oauth/" + provider + "/callback"
}

func (s *Service) connector(platformID string) (platform.OAuthConnector, error) {
	p, ok := s.o.Platforms.Get(platformID)
	if !ok {
		return nil, fmt.Errorf("unknown platform %q", platformID)
	}
	c, ok := p.(platform.OAuthConnector)
	if !ok {
		return nil, ErrNoConnector
	}
	return c, nil
}

func (s *Service) ctx(ctx context.Context) context.Context {
	if s.o.HTTPClient != nil {
		return context.WithValue(ctx, oauth2.HTTPClient, s.o.HTTPClient)
	}
	return ctx
}

// StartConnect begins a sign-in for platformID into brandID and returns the
// URL to open in the browser.
func (s *Service) StartConnect(ctx context.Context, platformID, brandID string) (string, error) {
	if _, err := s.o.Store.Brands().Get(ctx, brandID); err != nil {
		return "", fmt.Errorf("brand %q: %w", brandID, err)
	}
	c, err := s.connector(platformID)
	if err != nil {
		return "", err
	}
	cfg, err := c.OAuthConfig(ctx)
	if err != nil {
		return "", err
	}
	host := ""
	if o, ok := c.(redirectHostOverrider); ok {
		host = o.RedirectHost()
	}
	cfg.RedirectURL = s.redirectURL(c.Provider(), host)
	state := randomToken()
	verifier := oauth2.GenerateVerifier()
	s.mu.Lock()
	now := s.o.Clock.Now()
	for k, p := range s.pending { // drop stale entries
		if now.After(p.expires) {
			delete(s.pending, k)
		}
	}
	s.pending[state] = pending{platform: platformID, brandID: brandID, verifier: verifier, redirect: cfg.RedirectURL, expires: now.Add(pendingTTL)}
	s.mu.Unlock()
	opts := append([]oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}, c.AuthOptions()...)
	return cfg.AuthCodeURL(state, opts...), nil
}

// Connected is an account as a finished sign-in left it. The platform's sign-in
// window decides which accounts come back, so they may not be the ones asked for.
type Connected struct {
	store.Account
	Previous         string // its status before this sign-in; "" = the account is new
	RequestedBrandID string // the brand the sign-in was started from
}

// FinishConnect completes a sign-in from the OAuth callback. It creates the
// account (or reconnects it, in its own brand, if that channel/page was
// connected before).
func (s *Service) FinishConnect(ctx context.Context, state, code string) ([]Connected, error) {
	s.mu.Lock()
	p, ok := s.pending[state]
	delete(s.pending, state)
	s.mu.Unlock()
	if !ok || s.o.Clock.Now().After(p.expires) {
		return nil, ErrUnknownState
	}
	c, err := s.connector(p.platform)
	if err != nil {
		return nil, err
	}
	cfg, err := c.OAuthConfig(ctx)
	if err != nil {
		return nil, err
	}
	cfg.RedirectURL = p.redirect
	tok, err := cfg.Exchange(s.ctx(ctx), code, oauth2.VerifierOption(p.verifier))
	if err != nil {
		return nil, fmt.Errorf("sign-in failed: %w", err)
	}
	var grants []platform.Grant
	if gc, ok := c.(platform.GrantConnector); ok {
		// Sign-ins without refresh tokens (Meta): the platform turns this
		// token into one token per account.
		if grants, err = gc.Grants(s.ctx(ctx), oauth2.NewClient(s.ctx(context.Background()), oauth2.StaticTokenSource(tok)), tok); err != nil {
			return nil, err
		}
		for i := range grants {
			if grants[i].Platform == "" {
				grants[i].Platform = p.platform
			}
		}
	} else {
		if tok.RefreshToken == "" {
			return nil, errors.New("the platform did not grant offline access (no refresh token); remove antro's access in your account settings and connect again")
		}
		src := cfg.TokenSource(s.ctx(context.Background()), tok)
		infos, err := c.Discover(ctx, oauth2.NewClient(s.ctx(context.Background()), src))
		if err != nil {
			return nil, err
		}
		if t2, err := src.Token(); err == nil { // keep any refresh that happened during Discover
			tok = t2
		}
		for _, info := range infos {
			grants = append(grants, platform.Grant{Platform: p.platform, Account: info, Token: tok})
		}
	}
	if len(grants) == 0 {
		return nil, errors.New("the sign-in did not give access to any account; try again and tick the accounts or Pages to connect in the sign-in window")
	}
	now := s.o.Clock.Now()
	var out []Connected
	for _, g := range grants {
		info := g.Account
		a, err := s.o.Store.Accounts().FindByPlatformID(ctx, g.Platform, info.PlatformAccountID)
		isNew := errors.Is(err, store.ErrNotFound)
		if err != nil && !isNew {
			return out, err
		}
		if isNew {
			a = store.Account{ID: id.New(), BrandID: p.brandID, Platform: g.Platform, Mode: string(platform.Auto)}
		}
		previous := a.Status
		a.PlatformAccountID, a.Handle, a.DisplayName, a.AvatarURL = info.PlatformAccountID, info.Handle, info.DisplayName, info.AvatarURL
		a.Status, a.ConnectedAt = store.StatusConnected, &now
		if isNew {
			err = s.o.Store.Accounts().Create(ctx, a)
		} else {
			err = s.o.Store.Accounts().Update(ctx, a)
		}
		if err != nil {
			return out, err
		}
		if err := s.saveToken(ctx, a.ID, g.Token, cfg.Scopes); err != nil {
			return out, err
		}
		s.dropSession(a.ID)
		verb := "connected"
		if !isNew {
			verb = "reconnected"
		}
		s.log(ctx, "person", verb, a, fmt.Sprintf("%s %s %s", verb, a.Platform, a.DisplayName))
		s.o.Bus.Publish(events.Event{Type: "account." + verb, At: now, Actor: "person", Data: a.ID})
		out = append(out, Connected{Account: a, Previous: previous, RequestedBrandID: p.brandID})
	}
	return out, nil
}

func (s *Service) log(ctx context.Context, actor, verb string, a store.Account, msg string) {
	_ = s.o.Store.Activity().Add(ctx, store.Activity{At: s.o.Clock.Now(), Actor: actor, Verb: verb, ObjectType: "account", ObjectID: a.ID, Message: msg})
}

func (s *Service) saveToken(ctx context.Context, accountID string, tok *oauth2.Token, scopes []string) error {
	b, err := json.Marshal(tok)
	if err != nil {
		return err
	}
	ct, err := s.o.Vault.Seal(b)
	if err != nil {
		return err
	}
	var exp *time.Time
	if !tok.Expiry.IsZero() {
		e := tok.Expiry
		exp = &e
	}
	return s.o.Store.Credentials().Put(ctx, store.Credential{AccountID: accountID, Kind: CredOAuth, Ciphertext: ct, ExpiresAt: exp, Scopes: strings.Join(scopes, " "), UpdatedAt: s.o.Clock.Now()})
}

func (s *Service) loadToken(ctx context.Context, accountID string) (*oauth2.Token, error) {
	c, err := s.o.Store.Credentials().Get(ctx, accountID, CredOAuth)
	if err != nil {
		return nil, err
	}
	b, err := s.o.Vault.Open(c.Ciphertext)
	if err != nil {
		return nil, err
	}
	var tok oauth2.Token
	return &tok, json.Unmarshal(b, &tok)
}

// ---- sessions

type session struct {
	sess platform.Session
}

// persistingSource saves refreshed tokens and notices a revoked sign-in.
type persistingSource struct {
	s         *Service
	accountID string
	base      oauth2.TokenSource
	mu        sync.Mutex
	last      string
	scopes    []string
}

func (p *persistingSource) Token() (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	tok, err := p.base.Token()
	ctx := context.Background()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			p.s.MarkNeedsReauth(ctx, p.accountID, "sign-in was revoked or expired")
			return nil, fmt.Errorf("%w: %v", platform.ErrReauth, err)
		}
		return nil, err
	}
	if tok.AccessToken != p.last {
		p.last = tok.AccessToken
		if err := p.s.saveToken(ctx, p.accountID, tok, p.scopes); err != nil {
			p.s.o.Log.Warn("saving refreshed token", "account", p.accountID, "err", err)
		}
	}
	return tok, nil
}

// Session returns an authorised session for an account. Sessions are cached
// so concurrent work shares one token refresh.
func (s *Service) Session(ctx context.Context, accountID string) (platform.Session, store.Account, error) {
	a, err := s.o.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return platform.Session{}, a, err
	}
	if a.Status == store.StatusNeedsReauth {
		return platform.Session{}, a, platform.ErrReauth
	}
	s.mu.Lock()
	if e, ok := s.sessions[accountID]; ok {
		s.mu.Unlock()
		return e.sess, a, nil
	}
	s.mu.Unlock()
	c, err := s.connector(a.Platform)
	if err != nil {
		return platform.Session{}, a, err
	}
	cfg, err := c.OAuthConfig(ctx)
	if err != nil {
		return platform.Session{}, a, err
	}
	tok, err := s.loadToken(ctx, accountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return platform.Session{}, a, platform.ErrReauth
		}
		return platform.Session{}, a, err
	}
	bg := s.ctx(context.Background()) // token refreshes outlive any one request
	if tok.RefreshToken == "" {       // per-account token that is never refreshed (Meta Page tokens)
		if !tok.Expiry.IsZero() && !tok.Expiry.After(s.o.Clock.Now()) {
			s.MarkNeedsReauth(ctx, accountID, "sign-in expired")
			return platform.Session{}, a, platform.ErrReauth
		}
		sess := platform.Session{AccountID: accountID, PlatformAccountID: a.PlatformAccountID, Client: oauth2.NewClient(bg, oauth2.StaticTokenSource(tok))}
		s.mu.Lock()
		s.sessions[accountID] = &session{sess: sess}
		s.mu.Unlock()
		return sess, a, nil
	}
	src := &persistingSource{s: s, accountID: accountID, base: cfg.TokenSource(bg, tok), last: tok.AccessToken, scopes: cfg.Scopes}
	sess := platform.Session{AccountID: accountID, PlatformAccountID: a.PlatformAccountID, Client: oauth2.NewClient(bg, oauth2.ReuseTokenSource(tok, src))}
	s.mu.Lock()
	s.sessions[accountID] = &session{sess: sess}
	s.mu.Unlock()
	return sess, a, nil
}

func (s *Service) dropSession(accountID string) {
	s.mu.Lock()
	delete(s.sessions, accountID)
	s.mu.Unlock()
}

// MarkNeedsReauth flags an account whose sign-in stopped working.
func (s *Service) MarkNeedsReauth(ctx context.Context, accountID, why string) {
	a, err := s.o.Store.Accounts().Get(ctx, accountID)
	if err != nil || a.Status == store.StatusNeedsReauth {
		return
	}
	a.Status = store.StatusNeedsReauth
	if err := s.o.Store.Accounts().Update(ctx, a); err != nil {
		return
	}
	s.dropSession(accountID)
	s.log(ctx, "system", "needs_reauth", a, a.DisplayName+" needs to be connected again: "+why)
	s.o.Bus.Publish(events.Event{Type: "account.needs_reauth", At: s.o.Clock.Now(), Actor: "system", Data: accountID})
}

// Check maps an error from platform work: a lost sign-in marks the account.
func (s *Service) Check(ctx context.Context, accountID string, err error) error {
	if errors.Is(err, platform.ErrReauth) {
		s.MarkNeedsReauth(ctx, accountID, err.Error())
	}
	return err
}

// Disconnect forgets an account's credentials and removes it from antro. An
// account that has posts is kept as "not connected" so their history stays;
// connecting it again picks it back up. The channel itself is untouched;
// access can be removed on the platform side too.
func (s *Service) Disconnect(ctx context.Context, accountID string) error {
	a, err := s.o.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return err
	}
	s.dropSession(accountID)
	if err := s.o.Store.Credentials().DeleteAll(ctx, accountID); err != nil {
		return err
	}
	if n, err := s.o.Store.Posts().CountByAccount(ctx, accountID); err != nil {
		return err
	} else if n > 0 {
		a.Status = store.StatusNotConnected
		err = s.o.Store.Accounts().Update(ctx, a)
	} else {
		err = s.o.Store.Accounts().Delete(ctx, accountID)
	}
	if err != nil {
		return err
	}
	s.log(ctx, "person", "disconnected", a, "disconnected "+a.Platform+" "+a.DisplayName)
	return nil
}

// ---- stats

// Sync refreshes an account's profile and stats.
func (s *Service) Sync(ctx context.Context, accountID string) error {
	if a, err := s.o.Store.Accounts().Get(ctx, accountID); err == nil && a.Mode == string(platform.Manual) {
		return nil // nothing to read from: the person posts by hand
	}
	sess, a, err := s.Session(ctx, accountID)
	if err != nil {
		return err
	}
	p, _ := s.o.Platforms.Get(a.Platform)
	src, ok := p.(platform.StatsSource)
	if !ok {
		return nil
	}
	info, snap, err := src.AccountStats(ctx, sess)
	if err != nil {
		return s.Check(ctx, accountID, err)
	}
	now := s.o.Clock.Now()
	a.Handle, a.DisplayName, a.AvatarURL, a.LastSyncAt = info.Handle, info.DisplayName, info.AvatarURL, &now
	if err := s.o.Store.Accounts().Update(ctx, a); err != nil {
		return err
	}
	pts := make([]store.StatPoint, 0, len(snap.Values))
	for m, v := range snap.Values {
		pts = append(pts, store.StatPoint{AccountID: accountID, Metric: m, At: snap.At, Value: v})
	}
	return s.o.Store.Stats().Add(ctx, pts)
}

// SyncAll syncs every connected account, logging failures.
func (s *Service) SyncAll(ctx context.Context) {
	list, err := s.o.Store.Accounts().List(ctx)
	if err != nil {
		s.o.Log.Warn("stats sync", "err", err)
		return
	}
	for _, a := range list {
		if a.Status != store.StatusConnected || a.Mode != string(platform.Auto) {
			continue
		}
		if err := s.Sync(ctx, a.ID); err != nil {
			s.o.Log.Warn("stats sync", "account", a.ID, "err", err)
		}
	}
}

// RunSync syncs every interval until ctx ends. The first run happens after a
// short delay so start-up stays fast.
func (s *Service) RunSync(ctx context.Context, interval time.Duration) {
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.SyncAll(ctx)
			t.Reset(interval)
		}
	}
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
