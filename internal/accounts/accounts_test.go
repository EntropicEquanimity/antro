package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
	"github.com/EntropicEquanimity/antro/internal/vault"
	"golang.org/x/oauth2"
)

// fakeProvider is an OAuth server plus a platform API in one.
type fakeProvider struct {
	srv          *httptest.Server
	refreshFails atomic.Bool
	refreshes    atomic.Int32
	channelID    string
	lastVerifier string
}

func newProvider(t *testing.T) *fakeProvider {
	f := &fakeProvider{channelID: "UC1"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") != "good-code" {
				w.WriteHeader(400)
				io.WriteString(w, `{"error":"invalid_grant"}`)
				return
			}
			f.lastVerifier = r.Form.Get("code_verifier")
			io.WriteString(w, `{"access_token":"at1","refresh_token":"rt1","token_type":"Bearer","expires_in":1}`)
		case "refresh_token":
			f.refreshes.Add(1)
			if f.refreshFails.Load() {
				w.WriteHeader(400)
				io.WriteString(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
				return
			}
			io.WriteString(w, `{"access_token":"at2","token_type":"Bearer","expires_in":3600}`)
		}
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer at") {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"id":"`+f.channelID+`","name":"Dev","subs":42,"auth":"`+r.Header.Get("Authorization")+`"}`)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

type fakePlatform struct{ f *fakeProvider }

func (fakePlatform) ID() string                          { return "tube" }
func (fakePlatform) Mode() platform.Mode                 { return platform.Auto }
func (fakePlatform) Capabilities() platform.Capabilities { return platform.Capabilities{Name: "Tube"} }
func (fakePlatform) Provider() string                    { return "tubeauth" }
func (p fakePlatform) OAuthConfig(context.Context) (*oauth2.Config, error) {
	return &oauth2.Config{ClientID: "cid", ClientSecret: "cs", Scopes: []string{"upload"},
		Endpoint: oauth2.Endpoint{AuthURL: p.f.srv.URL + "/auth", TokenURL: p.f.srv.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}}, nil
}
func (fakePlatform) AuthOptions() []oauth2.AuthCodeOption {
	return []oauth2.AuthCodeOption{oauth2.AccessTypeOffline}
}
func (p fakePlatform) me(c *http.Client) (map[string]any, error) {
	resp, err := c.Get(p.f.srv.URL + "/me")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New(resp.Status)
	}
	var m map[string]any
	return m, json.NewDecoder(resp.Body).Decode(&m)
}
func (p fakePlatform) Discover(_ context.Context, c *http.Client) ([]platform.AccountInfo, error) {
	m, err := p.me(c)
	if err != nil {
		return nil, err
	}
	return []platform.AccountInfo{{PlatformAccountID: m["id"].(string), DisplayName: m["name"].(string)}}, nil
}
func (p fakePlatform) AccountStats(_ context.Context, s platform.Session) (platform.AccountInfo, platform.Snapshot, error) {
	m, err := p.me(s.Client)
	if err != nil {
		return platform.AccountInfo{}, platform.Snapshot{}, err
	}
	return platform.AccountInfo{PlatformAccountID: m["id"].(string), DisplayName: "Dev renamed"},
		platform.Snapshot{At: time.Now(), Values: map[string]float64{"followers": m["subs"].(float64)}}, nil
}
func (fakePlatform) PostStats(context.Context, platform.Session, []string) ([]platform.Snapshot, error) {
	return nil, nil
}

func setup(t *testing.T) (*Service, *fakeProvider, store.Store) {
	dir := t.TempDir()
	db, err := sqlite.Open(context.Background(), filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	v, err := vault.NewKeyFile(filepath.Join(dir, "key"))
	if err != nil {
		t.Fatal(err)
	}
	f := newProvider(t)
	reg := platform.NewRegistry()
	reg.Register(fakePlatform{f})
	s := New(Options{Store: db, Vault: v, Platforms: reg, Clock: clock.Real{}, BaseURL: "http://127.0.0.1:7373", HTTPClient: f.srv.Client()})
	return s, f, db
}

func connect(t *testing.T, s *Service) []Connected {
	return connectTo(t, s, "brand-a")
}

func connectTo(t *testing.T, s *Service, brandID string) []Connected {
	ctx := context.Background()
	u, err := s.StartConnect(ctx, "tube", brandID)
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	q := pu.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != "http://127.0.0.1:7373/oauth/tubeauth/callback" || q.Get("access_type") != "offline" {
		t.Fatalf("auth url %s", u)
	}
	accts, err := s.FinishConnect(ctx, q.Get("state"), "good-code")
	if err != nil {
		t.Fatal(err)
	}
	return accts
}

func TestConnectSessionRefreshAndReauth(t *testing.T) {
	s, f, db := setup(t)
	ctx := context.Background()
	accts := connect(t, s)
	if len(accts) != 1 || accts[0].PlatformAccountID != "UC1" || accts[0].Status != store.StatusConnected || accts[0].BrandID != "brand-a" {
		t.Fatalf("%+v", accts)
	}
	if f.lastVerifier == "" {
		t.Fatal("PKCE verifier not sent")
	}
	cred, err := db.Credentials().Get(ctx, accts[0].ID, CredOAuth)
	if err != nil || strings.Contains(string(cred.Ciphertext), "rt1") {
		t.Fatalf("token must be stored sealed: %v", err)
	}

	// The first token expires within oauth2's 10 s margin, so it was refreshed
	// during Discover; the refreshed one (at2) must be what got stored.
	if err := s.Sync(ctx, accts[0].ID); err != nil {
		t.Fatal(err)
	}
	if f.refreshes.Load() != 1 {
		t.Fatalf("refreshes %d", f.refreshes.Load())
	}
	tok, _ := s.loadToken(ctx, accts[0].ID)
	if tok.AccessToken != "at2" || tok.RefreshToken != "rt1" {
		t.Fatalf("refreshed token not persisted: %+v", tok)
	}
	a, _ := db.Accounts().Get(ctx, accts[0].ID)
	if a.DisplayName != "Dev renamed" || a.LastSyncAt == nil {
		t.Fatalf("profile not synced: %+v", a)
	}
	st, _ := db.Stats().Latest(ctx, a.ID, "")
	if st["followers"].Value != 42 {
		t.Fatalf("stats %+v", st)
	}

	// Revoked sign-in: next refresh fails with invalid_grant -> needs_reauth.
	f.refreshFails.Store(true)
	expired := *tok
	expired.Expiry = time.Now().Add(-time.Minute)
	s.saveToken(ctx, a.ID, &expired, nil)
	s.dropSession(a.ID)
	if err := s.Sync(ctx, a.ID); !errors.Is(err, platform.ErrReauth) {
		t.Fatalf("want ErrReauth, got %v", err)
	}
	a, _ = db.Accounts().Get(ctx, a.ID)
	if a.Status != store.StatusNeedsReauth {
		t.Fatalf("status %s", a.Status)
	}
	if _, _, err := s.Session(ctx, a.ID); !errors.Is(err, platform.ErrReauth) {
		t.Fatalf("session for needs_reauth account: %v", err)
	}

	// Connecting the same channel again repairs the same account.
	f.refreshFails.Store(false)
	again := connect(t, s)
	if again[0].ID != a.ID || again[0].Status != store.StatusConnected {
		t.Fatalf("reconnect should reuse the account: %+v", again[0])
	}
	all, _ := db.Accounts().List(ctx)
	if len(all) != 1 {
		t.Fatalf("accounts %d", len(all))
	}
	acts, _ := db.Activity().List(ctx, 10)
	if len(acts) < 3 {
		t.Fatalf("activity %+v", acts)
	}

	if err := s.Disconnect(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Credentials().Get(ctx, a.ID, CredOAuth); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("credentials should be gone")
	}
}

// The platform's sign-in window decides which account comes back, so the result
// says whether it was already in antro and where the sign-in was started.
func TestConnectReportsExistingAccounts(t *testing.T) {
	s, _, db := setup(t)
	ctx := context.Background()
	got := connectTo(t, s, "brand-a")[0]
	if got.Previous != "" || got.RequestedBrandID != "brand-a" || got.BrandID != "brand-a" {
		t.Fatalf("new: %+v", got)
	}
	got = connectTo(t, s, "brand-b")[0]
	if got.Previous != store.StatusConnected || got.RequestedBrandID != "brand-b" || got.BrandID != "brand-a" {
		t.Fatalf("already under another brand: %+v", got)
	}
	a, err := db.Accounts().Get(ctx, got.ID)
	if err != nil || a.BrandID != "brand-a" {
		t.Fatalf("must stay in its brand: %+v %v", a, err)
	}
	a.Status = store.StatusNotConnected
	if err := db.Accounts().Update(ctx, a); err != nil {
		t.Fatal(err)
	}
	got = connectTo(t, s, "brand-b")[0]
	if got.Previous != store.StatusNotConnected || got.Status != store.StatusConnected || got.BrandID != "brand-a" {
		t.Fatalf("disconnected earlier: %+v", got)
	}
}

func TestStateIsSingleUse(t *testing.T) {
	s, _, _ := setup(t)
	ctx := context.Background()
	u, _ := s.StartConnect(ctx, "tube", "brand-a")
	pu, _ := url.Parse(u)
	state := pu.Query().Get("state")
	if _, err := s.FinishConnect(ctx, state, "bad-code"); err == nil {
		t.Fatal("bad code accepted")
	}
	if _, err := s.FinishConnect(ctx, state, "good-code"); !errors.Is(err, ErrUnknownState) {
		t.Fatalf("state reused: %v", err)
	}
	if _, err := s.StartConnect(ctx, "tube", "no-such-brand"); err == nil {
		t.Fatal("unknown brand accepted")
	}
	if _, err := s.StartConnect(ctx, "nope", "brand-a"); err == nil {
		t.Fatal("unknown platform accepted")
	}
}

func TestAppSecrets(t *testing.T) {
	s, _, db := setup(t)
	ctx := context.Background()
	if _, err := s.AppSecret(ctx, "google"); !errors.Is(err, platform.ErrNotConfigured) {
		t.Fatalf("%v", err)
	}
	if err := s.SetAppSecret(ctx, "google", []byte("bad"), func([]byte) error { return errors.New("nope") }); err == nil {
		t.Fatal("check ignored")
	}
	if err := s.SetAppSecret(ctx, "google", []byte(`{"installed":{}}`), nil); err != nil {
		t.Fatal(err)
	}
	ct, _ := db.AppSecrets().Get(ctx, "google")
	if strings.Contains(string(ct), "installed") {
		t.Fatal("app secret stored in the clear")
	}
	b, err := s.AppSecret(ctx, "google")
	if err != nil || string(b) != `{"installed":{}}` {
		t.Fatalf("%v %s", err, b)
	}
	if ok, err := s.ImportAppSecretFile(ctx, "google", "/does/not/exist", nil); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
}

// grantPlatform grants two accounts per sign-in, each with its own token that
// is never refreshed (like Meta Pages).
type grantPlatform struct{ fakePlatform }

func (grantPlatform) ID() string { return "gram" }
func (grantPlatform) Grants(_ context.Context, _ *http.Client, signIn *oauth2.Token) ([]platform.Grant, error) {
	return []platform.Grant{
		{Platform: "gram", Account: platform.AccountInfo{PlatformAccountID: "UC1", DisplayName: "Page one"}, Token: &oauth2.Token{AccessToken: "at-page1", TokenType: "Bearer"}},
		{Platform: "gram", Account: platform.AccountInfo{PlatformAccountID: "UC2", DisplayName: "Page two"}, Token: &oauth2.Token{AccessToken: "at-page2", TokenType: "Bearer", Expiry: time.Now().Add(-time.Hour)}},
	}, nil
}

func TestGrantConnectorKeepsPerAccountTokens(t *testing.T) {
	s, f, _ := setup(t)
	s.o.Platforms.Register(grantPlatform{fakePlatform{f}})
	ctx := context.Background()
	u, err := s.StartConnect(ctx, "gram", "brand-a")
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	accts, err := s.FinishConnect(ctx, pu.Query().Get("state"), "good-code")
	if err != nil || len(accts) != 2 {
		t.Fatalf("%v %v", accts, err)
	}
	sess, _, err := s.Session(ctx, accts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := (fakePlatform{f}).me(sess.Client); err != nil || m["id"] == nil {
		t.Fatalf("session with the page token: %v %v", m, err)
	}
	// An account whose stored token has expired needs a new sign-in, not a refresh.
	if _, _, err := s.Session(ctx, accts[1].ID); !errors.Is(err, platform.ErrReauth) {
		t.Fatalf("expired page token: %v", err)
	}
}
