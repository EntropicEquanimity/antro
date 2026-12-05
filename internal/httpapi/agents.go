package httpapi

import (
	"context"
	"github.com/EntropicEquanimity/antro/internal/analytics"
	"net/http"
	"strconv"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/agents"
	"github.com/EntropicEquanimity/antro/internal/briefs"
	"github.com/EntropicEquanimity/antro/internal/policy"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/rules"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// AgentsService manages agents and tokens (agents.Service).
type AgentsService interface {
	List(ctx context.Context) ([]agents.Info, error)
	Create(ctx context.Context, name, role string, capabilities []string, actor string) (store.Agent, string, error)
	Rotate(ctx context.Context, agentID, actor string) (string, error)
	Revoke(ctx context.Context, agentID, actor string) error
	Delete(ctx context.Context, agentID, actor string) error
	Authenticate(ctx context.Context, token string) (store.Agent, error)
	Report(ctx context.Context, agentID, task, message string) error
}

// BriefsService stores briefs (briefs.Service).
type BriefsService interface {
	List(ctx context.Context, states []string) ([]store.Brief, error)
	Create(ctx context.Context, in briefs.New, actor string) (store.Brief, error)
	Claim(ctx context.Context, id, actor string) (store.Brief, error)
	Update(ctx context.Context, id string, p briefs.Patch, actor string) (store.Brief, error)
}

// RulesService reads and changes release rules and guardrails (rules.Service).
type RulesService interface {
	List(ctx context.Context) ([]store.Rule, error)
	Set(ctx context.Context, r store.Rule, clearAccounts bool, actor string) (store.Rule, error)
	ClearAccount(ctx context.Context, accountID, actor string) error
	Guardrails(ctx context.Context) (policy.Guardrails, error)
	SetGuardrails(ctx context.Context, p rules.GuardrailPatch, actor string) (policy.Guardrails, error)
}

func (d Deps) mountAgents(mux *http.ServeMux) {
	if d.Posts != nil {
		mux.HandleFunc("POST /api/v1/posts/{id}/submit", d.submitPost)
		mux.HandleFunc("POST /api/v1/posts/{id}/withdraw", d.withdrawPost)
		mux.HandleFunc("POST /api/v1/posts/{id}/approve", personOnly(d.approvePost))
		mux.HandleFunc("POST /api/v1/posts/{id}/veto", personOnly(d.vetoPost))
		mux.HandleFunc("GET /api/v1/approvals", d.approvals)
		mux.HandleFunc("GET /api/v1/feedback", d.feedback)
		mux.HandleFunc("GET /api/v1/overview", d.overview)
	}
	if d.Agents != nil {
		mux.HandleFunc("GET /api/v1/agents", d.listAgents)
		mux.HandleFunc("POST /api/v1/agents", personOnly(d.createAgent))
		mux.HandleFunc("POST /api/v1/agents/{id}/token", personOnly(d.rotateAgent))
		mux.HandleFunc("POST /api/v1/agents/{id}/revoke", personOnly(d.revokeAgent))
		mux.HandleFunc("DELETE /api/v1/agents/{id}", personOnly(d.deleteAgent))
		mux.HandleFunc("GET /api/v1/activity", d.listActivity)
		mux.HandleFunc("POST /api/v1/activity", d.postActivity)
	}
	if d.Rules != nil {
		mux.HandleFunc("GET /api/v1/rules", d.getRules)
		mux.HandleFunc("PUT /api/v1/rules", personOnly(d.putRule))
		mux.HandleFunc("GET /api/v1/guardrails", d.getGuardrails)
		mux.HandleFunc("PUT /api/v1/guardrails", personOnly(d.putGuardrails))
	}
	if d.Briefs != nil {
		mux.HandleFunc("GET /api/v1/briefs", d.listBriefs)
		mux.HandleFunc("POST /api/v1/briefs", personOnly(d.createBrief))
		mux.HandleFunc("POST /api/v1/briefs/{id}/claim", d.claimBrief)
		mux.HandleFunc("PATCH /api/v1/briefs/{id}", d.patchBrief)
	}
}

// ---- submit / withdraw / approve / veto

func (d Deps) submitPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Rationale string `json:"rationale"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			WriteError(w, 400, "bad_request", err.Error())
			return
		}
	}
	res, err := d.Posts.Submit(r.Context(), r.PathValue("id"), in.Rationale, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, res)
}

func (d Deps) withdrawPost(w http.ResponseWriter, r *http.Request) {
	if _, err := d.Posts.Withdraw(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.getPost(w, r)
}

func (d Deps) approvePost(w http.ResponseWriter, r *http.Request) {
	if _, err := d.Posts.Approve(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.getPost(w, r)
}

func (d Deps) vetoPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			WriteError(w, 400, "bad_request", err.Error())
			return
		}
	}
	if _, err := d.Posts.Veto(r.Context(), r.PathValue("id"), in.Note, actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.getPost(w, r)
}

func (d Deps) approvals(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := d.Store.Posts().List(ctx, store.PostFilter{States: []string{posts.AwaitingApproval, posts.VetoWindow}, Limit: 500})
	if err != nil {
		d.fail(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		a, _ := d.Store.Accounts().Get(ctx, p.AccountID)
		item, _ := d.Store.Content().Get(ctx, p.ItemID)
		pv := postView(ctx, d.Platforms, d.Posts, a, p, true)
		row := map[string]any{"post": pv, "item_title": item.Title, "item_kind": item.Kind, "item_description": item.Description}
		if ms, err := d.Store.Media().ListByItem(ctx, p.ItemID); err == nil {
			for _, m := range ms {
				if m.Role == store.RoleThumbnail {
					row["thumb"] = "/api/v1/media/" + m.ID + "/file"
				}
			}
		}
		out = append(out, row)
	}
	WriteJSON(w, 200, map[string]any{"approvals": out, "paused": d.Posts.Paused(ctx), "now": d.Clock.Now()})
}

func (d Deps) feedback(w http.ResponseWriter, r *http.Request) {
	agent := strings.TrimPrefix(r.URL.Query().Get("agent"), "agent:")
	if a, ok := strings.CutPrefix(actorOf(r), "agent:"); ok && agent == "" {
		agent = a // an agent asking with no name gets its own
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	list, err := d.Posts.Feedback(r.Context(), agent, limit)
	if err != nil {
		d.fail(w, err)
		return
	}
	if list == nil {
		list = []posts.Feedback{}
	}
	WriteJSON(w, 200, map[string]any{"feedback": list})
}

// overview is the cross-account summary, with the last 28 days' totals and top posts.
func (d Deps) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := map[string]any{"now": d.Clock.Now(), "paused": d.Posts.Paused(ctx)}
	if d.Platforms != nil {
		if v, err := ListAccountViews(ctx, d.Store, d.Platforms); err == nil {
			out["accounts"] = v
		}
	}
	count := func(states ...string) int {
		l, err := d.Store.Posts().List(ctx, store.PostFilter{States: states, Limit: 5000})
		if err != nil {
			return 0
		}
		return len(l)
	}
	out["awaiting_approval"] = count(posts.AwaitingApproval)
	out["in_veto_window"] = count(posts.VetoWindow)
	out["failed"] = count(posts.Failed)
	out["manual_waiting"] = count(posts.AwaitingManual)
	if l, err := d.Store.Posts().List(ctx, store.PostFilter{States: []string{posts.AwaitingManual}, Limit: 5000}); err == nil {
		n, now := 0, d.Clock.Now()
		for _, p := range l {
			if posts.ManualDue(p, now) {
				n++
			}
		}
		out["manual_due"] = n
	}
	from := d.Clock.Now()
	if l, err := d.Store.Posts().List(ctx, store.PostFilter{States: []string{posts.Confirmed, posts.Uploading, posts.ScheduledPlatform, posts.QueuedApp}, From: &from, Limit: 10}); err == nil {
		up := make([]PostView, 0, len(l))
		for _, p := range l {
			a, _ := d.Store.Accounts().Get(ctx, p.AccountID)
			up = append(up, postView(ctx, d.Platforms, d.Posts, a, p, false))
		}
		out["upcoming"] = up
	}
	if d.Analytics != nil {
		if rep, err := d.Analytics.Report(ctx, analytics.Scope{}, 28); err == nil {
			out["analytics"] = map[string]any{"days": rep.Days, "followers": rep.Followers, "followers_change": rep.FollowersChange,
				"views": rep.Views, "posts_in_period": rep.Posts, "top_posts": rep.TopPosts}
		}
	}
	WriteJSON(w, 200, out)
}

// ---- agents

func (d Deps) listAgents(w http.ResponseWriter, r *http.Request) {
	list, err := d.Agents.List(r.Context())
	if err != nil {
		d.fail(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, map[string]any{"id": a.ID, "role": a.Role, "capabilities": a.Capabilities, "status": a.Status, "current_task": a.CurrentTask,
			"last_seen_at": a.LastSeenAt, "created_at": a.CreatedAt, "active_tokens": a.ActiveTokens})
	}
	WriteJSON(w, 200, map[string]any{"agents": out})
}

func (d Deps) createAgent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name         string   `json:"name"`
		Role         string   `json:"role"`
		Capabilities []string `json:"capabilities"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	a, tok, err := d.Agents.Create(r.Context(), in.Name, in.Role, in.Capabilities, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	// The token is shown once; only its hash is stored.
	WriteJSON(w, 201, map[string]any{"id": a.ID, "role": a.Role, "token": tok})
}

func (d Deps) rotateAgent(w http.ResponseWriter, r *http.Request) {
	tok, err := d.Agents.Rotate(r.Context(), r.PathValue("id"), actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"id": r.PathValue("id"), "token": tok})
}

func (d Deps) revokeAgent(w http.ResponseWriter, r *http.Request) {
	if err := d.Agents.Revoke(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"id": r.PathValue("id"), "revoked": true})
}

func (d Deps) deleteAgent(w http.ResponseWriter, r *http.Request) {
	if err := d.Agents.Delete(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (d Deps) listActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.ActivityFilter{Actor: q.Get("actor"), ObjectType: q.Get("object_type"), ObjectID: q.Get("object_id")}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	if s := q.Get("before"); s != "" {
		t, err := d.parseTime(s)
		if err != nil {
			WriteError(w, 400, "bad_request", "before: "+err.Error())
			return
		}
		f.Before = t
	}
	list, err := d.Store.Activity().Find(r.Context(), f)
	if err != nil {
		d.fail(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, map[string]any{"id": a.ID, "at": a.At, "actor": a.Actor, "verb": a.Verb, "object_type": a.ObjectType, "object_id": a.ObjectID, "message": a.Message})
	}
	WriteJSON(w, 200, map[string]any{"activity": out})
}

func (d Deps) postActivity(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Task    string `json:"task"`
		Message string `json:"message"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	name, ok := strings.CutPrefix(actorOf(r), "agent:")
	if !ok {
		WriteError(w, 400, "agents_only", "activity notes come from agents")
		return
	}
	if len(in.Task) > 200 || len(in.Message) > 500 {
		WriteError(w, 400, "bad_request", "task is at most 200 characters and message at most 500")
		return
	}
	if err := d.Agents.Report(r.Context(), name, in.Task, in.Message); err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"ok": true})
}

// ---- rules and guardrails

type ruleView struct {
	Scope     string  `json:"scope"`
	Mode      string  `json:"mode"`
	VetoHours float64 `json:"veto_hours"`
	DailyCap  int     `json:"daily_cap"`
}

func (d Deps) getRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := d.Rules.List(ctx)
	if err != nil {
		d.fail(w, err)
		return
	}
	byScope := map[string]store.Rule{}
	stored := make([]ruleView, 0, len(list))
	for _, x := range list {
		byScope[x.Scope] = x
		stored = append(stored, ruleView{x.Scope, x.Mode, x.VetoHours, x.DailyCap})
	}
	type eff struct {
		AccountID   string `json:"account_id"`
		AccountName string `json:"account_name"`
		Platform    string `json:"platform"`
		BrandID     string `json:"brand_id"`
		Auto        bool   `json:"auto_platform"`
		ruleView
		Source string `json:"source"` // account | brand | default
	}
	effective := []eff{}
	accts, _ := d.Store.Accounts().List(ctx)
	for _, a := range accts {
		e := eff{AccountID: a.ID, AccountName: a.DisplayName, Platform: a.Platform, BrandID: a.BrandID, Auto: a.Mode == "auto", Source: "default",
			ruleView: ruleView{Scope: "default", Mode: policy.Ask, VetoHours: 12, DailyCap: 3}}
		if x, ok := byScope["account:"+a.ID]; ok {
			e.ruleView, e.Source = ruleView{x.Scope, x.Mode, x.VetoHours, x.DailyCap}, "account"
		} else if x, ok := byScope["brand:"+a.BrandID]; ok {
			e.ruleView, e.Source = ruleView{x.Scope, x.Mode, x.VetoHours, x.DailyCap}, "brand"
		}
		effective = append(effective, e)
	}
	g, err := d.Rules.Guardrails(ctx)
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"rules": stored, "effective": effective, "guardrails": guardrailView(g)})
}

func guardrailView(g policy.Guardrails) map[string]any {
	return map[string]any{"paused": g.Paused, "paused_at": g.PausedAt, "min_veto_hours": g.MinVetoHours, "quiet_hours": g.QuietHours}
}

func (d Deps) putRule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Scope         string   `json:"scope"`
		Mode          string   `json:"mode"`
		VetoHours     *float64 `json:"veto_hours"`
		DailyCap      *int     `json:"daily_cap"`
		ClearAccounts bool     `json:"clear_accounts"` // brand rule: make its accounts follow it
		Inherit       bool     `json:"inherit"`        // account rule: drop its own rule
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	ctx := r.Context()
	if id, ok := strings.CutPrefix(in.Scope, "account:"); ok && in.Inherit {
		if err := d.Rules.ClearAccount(ctx, id, actorOf(r)); err != nil {
			d.fail(w, err)
			return
		}
		d.getRules(w, r)
		return
	}
	// Unset fields keep the current value, or the starting defaults.
	rule := store.Rule{Scope: in.Scope, Mode: in.Mode, VetoHours: 12, DailyCap: 3}
	if cur, err := d.Rules.List(ctx); err == nil {
		for _, c := range cur {
			if c.Scope == in.Scope {
				rule.VetoHours, rule.DailyCap = c.VetoHours, c.DailyCap
			}
		}
	}
	if in.VetoHours != nil {
		rule.VetoHours = *in.VetoHours
	}
	if in.DailyCap != nil {
		rule.DailyCap = *in.DailyCap
	}
	if _, err := d.Rules.Set(ctx, rule, in.ClearAccounts, actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.getRules(w, r)
}

func (d Deps) getGuardrails(w http.ResponseWriter, r *http.Request) {
	g, err := d.Rules.Guardrails(r.Context())
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, guardrailView(g))
}

func (d Deps) putGuardrails(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		Paused       *bool    `json:"paused"`
		MinVetoHours *float64 `json:"min_veto_hours"`
		QuietHours   *string  `json:"quiet_hours"`
	}
	if err := readJSON(r, &raw); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	in := rules.GuardrailPatch{Paused: raw.Paused, MinVetoHours: raw.MinVetoHours, QuietHours: raw.QuietHours}
	g, err := d.Rules.SetGuardrails(r.Context(), in, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, guardrailView(g))
}

// ---- briefs

func briefView(b store.Brief) map[string]any {
	return map[string]any{"id": b.ID, "brand_id": b.BrandID, "kind": b.Kind, "title": b.Title, "notes": b.Notes, "due_at": b.DueAt, "state": b.State,
		"claimed_by": b.ClaimedBy, "item_id": b.ItemID, "created_at": b.CreatedAt, "updated_at": b.UpdatedAt}
}

func (d Deps) listBriefs(w http.ResponseWriter, r *http.Request) {
	var states []string
	if s := r.URL.Query().Get("state"); s != "" {
		states = strings.Split(s, ",")
	} else if r.URL.Query().Get("all") == "" {
		states = []string{"open", "claimed", "drafted"}
	}
	list, err := d.Briefs.List(r.Context(), states)
	if err != nil {
		d.fail(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, b := range list {
		out = append(out, briefView(b))
	}
	WriteJSON(w, 200, map[string]any{"briefs": out})
}

type briefBody struct {
	BrandID *string `json:"brand_id"`
	Kind    *string `json:"kind"`
	Title   *string `json:"title"`
	Notes   *string `json:"notes"`
	DueAt   *string `json:"due_at"` // "" clears it
	State   *string `json:"state"`
	ItemID  *string `json:"item_id"`
}

func (d Deps) createBrief(w http.ResponseWriter, r *http.Request) {
	var in briefBody
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	n := briefs.New{BrandID: str(in.BrandID), Kind: str(in.Kind), Title: str(in.Title), Notes: str(in.Notes)}
	if in.DueAt != nil && *in.DueAt != "" {
		t, err := d.parseTime(*in.DueAt)
		if err != nil {
			WriteError(w, 400, "bad_request", "due_at: "+err.Error())
			return
		}
		n.DueAt = t
	}
	b, err := d.Briefs.Create(r.Context(), n, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 201, briefView(b))
}

func (d Deps) claimBrief(w http.ResponseWriter, r *http.Request) {
	b, err := d.Briefs.Claim(r.Context(), r.PathValue("id"), actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, briefView(b))
}

func (d Deps) patchBrief(w http.ResponseWriter, r *http.Request) {
	var in briefBody
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	p := briefs.Patch{BrandID: in.BrandID, Kind: in.Kind, Title: in.Title, Notes: in.Notes, State: in.State, ItemID: in.ItemID}
	if in.DueAt != nil {
		if *in.DueAt == "" {
			p.ClearDue = true
		} else {
			t, err := d.parseTime(*in.DueAt)
			if err != nil {
				WriteError(w, 400, "bad_request", "due_at: "+err.Error())
				return
			}
			p.DueAt = t
		}
	}
	b, err := d.Briefs.Update(r.Context(), r.PathValue("id"), p, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, briefView(b))
}
