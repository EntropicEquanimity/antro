package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/agents"
	"github.com/EntropicEquanimity/antro/internal/analytics"
	"github.com/EntropicEquanimity/antro/internal/briefs"
	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/content"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/rules"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
)

type agentEnv struct {
	d     Deps
	dir   string
	clk   *clock.Fake
	h     func(token, method, path, body string) *httptest.ResponseRecorder
	media string
}

func newAgentEnv(t *testing.T) *agentEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := sqlite.Open(ctx, filepath.Join(dir, "antro.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.Accounts().Create(ctx, store.Account{ID: "accA", BrandID: "brand-a", Platform: "tube", DisplayName: "Entro", Mode: "auto", Status: store.StatusConnected})
	st.Accounts().Create(ctx, store.Account{ID: "accB", BrandID: "brand-b", Platform: "tube", DisplayName: "Topics", Mode: "auto", Status: store.StatusConnected})
	reg := platform.NewRegistry()
	reg.Register(tubePlatform{})
	taipei, _ := time.LoadLocation("Asia/Taipei")
	clk := clock.NewFake(time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC))
	rs := &rules.Service{Store: st, Clock: clk}
	ps := posts.New(posts.Options{Store: st, Platforms: reg, Sessions: okSessions{}, Clock: clk, Location: taipei, Rules: rs})
	rs.OnResume = ps.ShiftVetoWindows
	media := filepath.Join(dir, "media")
	allowed := filepath.Join(dir, "allowed")
	os.MkdirAll(allowed, 0o700)
	cs := content.New(content.Options{Store: st, Posts: ps, MediaDir: media, Clock: clk, AgentRoots: []string{allowed}})
	d := Deps{Port: 7373, Store: st, Clock: clk, Platforms: reg, Content: cs, Posts: ps, Location: taipei, MediaDir: media,
		Agents: &agents.Service{Store: st, Clock: clk}, Rules: rs, Briefs: &briefs.Service{Store: st, Clock: clk},
		Analytics: analytics.New(analytics.Options{Store: st, Platforms: reg, Sessions: okSessions{}, Clock: clk})}
	h := New(d)
	return &agentEnv{d: d, dir: allowed, clk: clk, media: media, h: func(token, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "127.0.0.1:7373"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}}
}

func decode(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
}

func errCode(w *httptest.ResponseRecorder) string {
	var e struct{ Error struct{ Code string } }
	json.Unmarshal(w.Body.Bytes(), &e)
	return e.Error.Code
}

func TestAgentTokensAndPersonOnly(t *testing.T) {
	e := newAgentEnv(t)
	w := e.h("", "POST", "/api/v1/agents", `{"name":"publisher","role":"posts videos"}`)
	if w.Code != 201 {
		t.Fatalf("create agent: %d %s", w.Code, w.Body)
	}
	var created struct{ Token string }
	decode(t, w, &created)
	if !strings.HasPrefix(created.Token, "antro_") {
		t.Fatalf("token: %q", created.Token)
	}
	if w := e.h("antro_nonsense", "GET", "/api/v1/agents", ""); w.Code != 401 {
		t.Fatalf("bad token: %d", w.Code)
	}
	tok := created.Token
	if w := e.h(tok, "GET", "/api/v1/agents", ""); w.Code != 200 || strings.Contains(w.Body.String(), tok) {
		t.Fatalf("agent read: %d %s", w.Code, w.Body)
	}
	// Everything the person alone may do is refused for a token, whatever the body says.
	for _, c := range [][2]string{
		{"POST", "/api/v1/agents"}, {"PUT", "/api/v1/rules"}, {"PUT", "/api/v1/guardrails"}, {"POST", "/api/v1/briefs"},
		{"POST", "/api/v1/posts/x/approve"}, {"POST", "/api/v1/posts/x/veto"}, {"POST", "/api/v1/posts/x/cancel"},
		{"POST", "/api/v1/posts/x/retry"}, {"POST", "/api/v1/content/x/confirm"}, {"DELETE", "/api/v1/content/x"},
		{"POST", "/api/v1/accounts/connect"}, {"DELETE", "/api/v1/accounts/accA"}, {"POST", "/api/v1/system/stop"},
		{"POST", "/api/v1/update/install"}, {"POST", "/api/v1/accounts/accA/stats"}, {"PUT", "/api/v1/platform-apps/google"}, {"POST", "/api/v1/agents/publisher/token"},
	} {
		if w := e.h(tok, c[0], c[1], `{"scope":"brand:brand-a","mode":"auto"}`); w.Code != 403 || errCode(w) != "person_required" {
			t.Errorf("%s %s as agent: %d %s", c[0], c[1], w.Code, w.Body)
		}
	}
	// Rotating the token stops the old one.
	w = e.h("", "POST", "/api/v1/agents/publisher/token", "")
	var rot struct{ Token string }
	decode(t, w, &rot)
	if w := e.h(tok, "GET", "/api/v1/agents", ""); w.Code != 401 {
		t.Fatalf("old token still works: %d", w.Code)
	}
	if w := e.h(rot.Token, "GET", "/api/v1/agents", ""); w.Code != 200 {
		t.Fatalf("new token: %d", w.Code)
	}
}

func draft(t *testing.T, e *agentEnv, tok, acct, release string) string {
	t.Helper()
	video := filepath.Join(e.dir, "clip.mp4")
	os.WriteFile(video, []byte("video"), 0o600)
	body, _ := json.Marshal(map[string]any{"kind": "long", "title": "Devlog", "brand_id": "brand-a",
		"media": []map[string]string{{"path": video}},
		"posts": []map[string]any{{"account_id": acct, "release_at": release, "settings": map[string]any{"made_for_kids": false}}}})
	w := e.h(tok, "POST", "/api/v1/content", string(body))
	if w.Code != 201 {
		t.Fatalf("agent create: %d %s", w.Code, w.Body)
	}
	var item ItemView
	decode(t, w, &item)
	return item.Posts[0].ID
}

func TestAgentSubmitRulesAndVeto(t *testing.T) {
	e := newAgentEnv(t)
	w := e.h("", "POST", "/api/v1/agents", `{"name":"publisher"}`)
	var c struct{ Token string }
	decode(t, w, &c)
	tok := c.Token

	// Brand A: Ask me. Submitting waits for the person; the agent can't approve it.
	a := draft(t, e, tok, "accA", "2026-12-07T20:00")
	w = e.h(tok, "POST", "/api/v1/posts/"+a+"/submit", `{"rationale":"fits the devlog series"}`)
	var res posts.SubmitResult
	decode(t, w, &res)
	if w.Code != 200 || res.State != posts.AwaitingApproval {
		t.Fatalf("submit ask: %d %s", w.Code, w.Body)
	}
	if w := e.h(tok, "POST", "/api/v1/posts/"+a+"/approve", ""); w.Code != 403 {
		t.Fatalf("agent approve: %d", w.Code)
	}
	if w := e.h(tok, "PATCH", "/api/v1/posts/"+a, `{"title":"sneaky"}`); w.Code == 200 {
		t.Fatalf("agent edited a submitted post")
	}
	if w := e.h("", "POST", "/api/v1/posts/"+a+"/approve", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"confirmed"`) {
		t.Fatalf("person approve: %d %s", w.Code, w.Body)
	}

	// Brand B: Auto unless I veto, 12 h window.
	b := draft(t, e, tok, "accB", "2026-12-07T20:00")
	w = e.h(tok, "POST", "/api/v1/posts/"+b+"/submit", "")
	decode(t, w, &res)
	if res.State != posts.VetoWindow || res.AutoApproveAt == nil {
		t.Fatalf("submit auto: %s", w.Body)
	}
	if want := e.clk.Now().Add(0); res.AutoApproveAt.Before(want) {
		t.Fatalf("window in the past: %v", res.AutoApproveAt)
	}
	w = e.h("", "GET", "/api/v1/approvals", "")
	if !strings.Contains(w.Body.String(), `"state":"veto_window"`) || !strings.Contains(w.Body.String(), "Devlog") {
		t.Fatalf("approvals: %s", w.Body)
	}
	if w := e.h("", "POST", "/api/v1/posts/"+b+"/veto", `{"note":"too clickbaity"}`); w.Code != 200 {
		t.Fatalf("veto: %d %s", w.Code, w.Body)
	}
	w = e.h(tok, "GET", "/api/v1/feedback", "")
	if !strings.Contains(w.Body.String(), "too clickbaity") || !strings.Contains(w.Body.String(), `"decision":"vetoed"`) {
		t.Fatalf("feedback: %s", w.Body)
	}
	// After a veto the agent can fix and resubmit.
	if w := e.h(tok, "POST", "/api/v1/posts/"+b+"/submit", ""); w.Code != 200 {
		t.Fatalf("resubmit: %d %s", w.Code, w.Body)
	}
	// Withdraw takes it back.
	if w := e.h(tok, "POST", "/api/v1/posts/"+b+"/withdraw", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"draft"`) {
		t.Fatalf("withdraw: %d %s", w.Code, w.Body)
	}

	// Agents off: submission is refused with a clear code.
	if w := e.h("", "PUT", "/api/v1/rules", `{"scope":"account:accB","mode":"off"}`); w.Code != 200 {
		t.Fatalf("set rule: %d %s", w.Code, w.Body)
	}
	if w := e.h(tok, "POST", "/api/v1/posts/"+b+"/submit", ""); w.Code != 403 || errCode(w) != "agents_off" {
		t.Fatalf("agents off: %d %s", w.Code, w.Body)
	}

	// Pause all: tokens become read-only.
	if w := e.h("", "PUT", "/api/v1/guardrails", `{"paused":true}`); w.Code != 200 {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	if w := e.h(tok, "POST", "/api/v1/activity", `{"task":"x"}`); w.Code != 403 || errCode(w) != "agents_paused" {
		t.Fatalf("paused write: %d %s", w.Code, w.Body)
	}
	if w := e.h(tok, "GET", "/api/v1/rules", ""); w.Code != 200 {
		t.Fatalf("paused read: %d", w.Code)
	}
}

func TestAgentBoundaries(t *testing.T) {
	e := newAgentEnv(t)
	w := e.h("", "POST", "/api/v1/agents", `{"name":"scout"}`)
	var c struct{ Token string }
	decode(t, w, &c)
	tok := c.Token

	// Files outside the allowed folders can't be attached by an agent.
	outside := filepath.Join(t.TempDir(), "secret.mp4")
	os.WriteFile(outside, []byte("x"), 0o600)
	body, _ := json.Marshal(map[string]any{"kind": "long", "title": "t", "media": []map[string]string{{"path": outside}}})
	if w := e.h(tok, "POST", "/api/v1/content", string(body)); w.Code != 409 || errCode(w) != "path_not_allowed" {
		t.Fatalf("outside path: %d %s", w.Code, w.Body)
	}
	// Nothing was kept.
	if w := e.h("", "GET", "/api/v1/content", ""); strings.Contains(w.Body.String(), `"title":"t"`) {
		t.Fatalf("partial item kept: %s", w.Body)
	}

	// An agent can't change the person's items.
	pb, _ := json.Marshal(map[string]any{"kind": "long", "title": "mine", "posts": []map[string]any{{"account_id": "accA"}}})
	w = e.h("", "POST", "/api/v1/content", string(pb))
	var mine ItemView
	decode(t, w, &mine)
	if w := e.h(tok, "PATCH", "/api/v1/content/"+mine.ID, `{"title":"x"}`); w.Code != 409 || errCode(w) != "person_item" {
		t.Fatalf("patch person item: %d %s", w.Code, w.Body)
	}
	if w := e.h(tok, "POST", "/api/v1/posts/"+mine.Posts[0].ID+"/submit", ""); w.Code == 200 {
		t.Fatalf("agent submitted the person's post")
	}

	// Briefs: the person asks, an agent claims and reports back, nobody else can take it.
	w = e.h("", "POST", "/api/v1/briefs", `{"title":"Devlog about wall jumps","kind":"short","brand_id":"brand-a"}`)
	var br map[string]any
	decode(t, w, &br)
	id := br["id"].(string)
	if w := e.h(tok, "POST", "/api/v1/briefs", `{"title":"x"}`); w.Code != 403 {
		t.Fatalf("agent wrote a brief: %d", w.Code)
	}
	if w := e.h(tok, "POST", "/api/v1/briefs/"+id+"/claim", ""); w.Code != 200 {
		t.Fatalf("claim: %d %s", w.Code, w.Body)
	}
	w = e.h("", "POST", "/api/v1/agents", `{"name":"other"}`)
	var o struct{ Token string }
	decode(t, w, &o)
	if w := e.h(o.Token, "POST", "/api/v1/briefs/"+id+"/claim", ""); w.Code != 409 {
		t.Fatalf("double claim: %d %s", w.Code, w.Body)
	}
	if w := e.h(o.Token, "PATCH", "/api/v1/briefs/"+id, `{"state":"done"}`); w.Code != 403 {
		t.Fatalf("other agent update: %d", w.Code)
	}
	if w := e.h(tok, "PATCH", "/api/v1/briefs/"+id, `{"title":"changed"}`); w.Code != 403 {
		t.Fatalf("agent retitled a brief: %d", w.Code)
	}
	if w := e.h(tok, "PATCH", "/api/v1/briefs/"+id, `{"state":"drafted","item_id":"`+mine.ID+`","notes":"cut 40 s"}`); w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}

	// Activity: the agent says what it is doing; the dashboard sees it.
	if w := e.h(tok, "POST", "/api/v1/activity", `{"task":"cutting video for brief","message":"started"}`); w.Code != 200 {
		t.Fatalf("activity: %d %s", w.Code, w.Body)
	}
	w = e.h("", "GET", "/api/v1/agents", "")
	if !strings.Contains(w.Body.String(), "cutting video for brief") || !strings.Contains(w.Body.String(), `"status":"working"`) {
		t.Fatalf("agent status: %s", w.Body)
	}
	if w := e.h("", "GET", "/api/v1/activity?actor=agent:", ""); !strings.Contains(w.Body.String(), "started") {
		t.Fatalf("activity list: %s", w.Body)
	}
}

func TestAnalyticsEndpoints(t *testing.T) {
	e := newAgentEnv(t)
	ctx := context.Background()
	e.d.Store.Accounts().Create(ctx, store.Account{ID: "accX", BrandID: "brand-a", Platform: "x", Handle: "@e", Mode: "manual", Status: store.StatusConnected})
	if w := e.h("", "POST", "/api/v1/accounts/accX/stats", `{"followers":-3}`); w.Code != 409 {
		t.Fatalf("negative: %d %s", w.Code, w.Body)
	}
	if w := e.h("", "POST", "/api/v1/accounts/accX/stats", `{}`); w.Code != 400 {
		t.Fatalf("missing: %d", w.Code)
	}
	if w := e.h("", "POST", "/api/v1/accounts/accA/stats", `{"followers":5}`); w.Code != 409 {
		t.Fatalf("API account: %d %s", w.Code, w.Body)
	}
	w := e.h("", "POST", "/api/v1/accounts/accX/stats", `{"followers":58}`)
	var rep struct {
		Followers float64 `json:"followers"`
		Accounts  []struct {
			Followers float64 `json:"followers"`
		} `json:"accounts"`
	}
	decode(t, w, &rep)
	if w.Code != 200 || rep.Followers != 58 || len(rep.Accounts) != 1 {
		t.Fatalf("set followers: %d %s", w.Code, w.Body)
	}
	// An agent may read everything: the report, one account, and the overview's summary.
	a := e.h("", "POST", "/api/v1/agents", `{"name":"analyst","role":"reads numbers"}`)
	var tok struct{ Token string }
	decode(t, a, &tok)
	for _, path := range []string{"/api/v1/analytics?days=7", "/api/v1/analytics?brand=brand-a", "/api/v1/accounts/accX/stats?days=90"} {
		if w := e.h(tok.Token, "GET", path, ""); w.Code != 200 {
			t.Errorf("agent GET %s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := e.h("", "GET", "/api/v1/accounts/nope/stats", ""); w.Code != 404 {
		t.Errorf("unknown account: %d", w.Code)
	}
	if w := e.h(tok.Token, "GET", "/api/v1/overview", ""); !strings.Contains(w.Body.String(), `"analytics"`) {
		t.Errorf("overview lacks analytics: %s", w.Body)
	}
}
