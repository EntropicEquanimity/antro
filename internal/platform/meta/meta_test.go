package meta

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"golang.org/x/oauth2"
)

func TestParseAppJSON(t *testing.T) {
	if _, err := ParseAppJSON([]byte(`{"app_id":"123","app_secret":"s"}`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`nope`, `{"app_id":"123"}`, `{"app_id":"abc","app_secret":"s"}`} {
		if _, err := ParseAppJSON([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestGrantsListsPagesAndInstagram(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v23.0/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("grant_type") != "fb_exchange_token" || r.URL.Query().Get("fb_exchange_token") != "short" {
			w.WriteHeader(400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "long"})
	})
	mux.HandleFunc("/v23.0/me/accounts", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "OAuth long" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "P1", "name": "Brand A", "access_token": "pt1", "instagram_business_account": map[string]any{"id": "IG1", "username": "branda", "name": "Brand A IG"}},
			{"id": "P2", "name": "No token", "username": "p2"},
			{"id": "P3", "name": "Page only", "username": "p3", "access_token": "pt3"},
		}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := &Core{Graph: Graph{Base: srv.URL}, AppConfig: func(context.Context) ([]byte, error) { return []byte(`{"app_id":"1","app_secret":"s"}`), nil }}
	gs, err := c.Grants(context.Background(), nil, &oauth2.Token{AccessToken: "short"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 3 {
		t.Fatalf("grants: %+v", gs)
	}
	if gs[0].Platform != "facebook" || gs[0].Account.PlatformAccountID != "P1" || gs[0].Token.AccessToken != "pt1" || gs[0].Token.Type() != "OAuth" {
		t.Fatalf("page grant: %+v", gs[0])
	}
	if gs[1].Platform != "instagram" || gs[1].Account.PlatformAccountID != "IG1" || gs[1].Account.Handle != "@branda" || gs[1].Token.AccessToken != "pt1" {
		t.Fatalf("ig grant: %+v", gs[1])
	}
	if gs[2].Account.PlatformAccountID != "P3" {
		t.Fatalf("page without instagram: %+v", gs[2])
	}
}

func TestOAuthConfigNotConfigured(t *testing.T) {
	c := &Core{AppConfig: func(context.Context) ([]byte, error) { return nil, platform.ErrNotConfigured }}
	if _, err := c.OAuthConfig(context.Background()); !errors.Is(err, platform.ErrNotConfigured) {
		t.Fatal(err)
	}
	c = &Core{AppConfig: func(context.Context) ([]byte, error) { return []byte(`{"app_id":"9","app_secret":"x"}`), nil }}
	cfg, err := c.OAuthConfig(context.Background())
	if err != nil || cfg.Endpoint.AuthURL != "https://www.facebook.com/v23.0/dialog/oauth" || cfg.ClientID != "9" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestAPIErrorMapping(t *testing.T) {
	err := parseError(400, []byte(`{"error":{"message":"Invalid OAuth access token.","type":"OAuthException","code":190}}`))
	if !errors.Is(err, platform.ErrReauth) {
		t.Fatal("code 190 should be ErrReauth")
	}
	var tmp interface{ Temporary() bool }
	if !errors.As(parseError(500, []byte(`{"error":{"message":"x","code":2}}`)), &tmp) || !tmp.Temporary() {
		t.Fatal("code 2 should be temporary")
	}
	if errors.Is(parseError(400, []byte(`{"error":{"message":"bad","code":100}}`)), platform.ErrReauth) {
		t.Fatal("code 100 is not a reauth")
	}
}

func TestGrantsNoPagesExplains(t *testing.T) {
	for _, tc := range []struct {
		perms, want string
	}{
		{`[{"permission":"pages_show_list","status":"declined"}]`, "pages_show_list"},
		{`[{"permission":"pages_show_list","status":"granted"}]`, "no Facebook Page"},
	} {
		mux := http.NewServeMux()
		mux.HandleFunc("/v23.0/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{"access_token": "long"})
		})
		mux.HandleFunc("/v23.0/me/accounts", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[]}`)) })
		perms := tc.perms
		mux.HandleFunc("/v23.0/me/permissions", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":` + perms + `}`)) })
		srv := httptest.NewServer(mux)
		c := &Core{Graph: Graph{Base: srv.URL}, AppConfig: func(context.Context) ([]byte, error) { return []byte(`{"app_id":"1","app_secret":"s"}`), nil }}
		_, err := c.Grants(context.Background(), nil, &oauth2.Token{AccessToken: "short"})
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "linked to that Page") {
			t.Errorf("want %q in %v", tc.want, err)
		}
	}
}
