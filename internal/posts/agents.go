package posts

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/policy"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// RuleSource gives the release rule for an account and the guardrails
// (rules.Service implements it).
type RuleSource interface {
	For(ctx context.Context, a store.Account) (policy.Rule, error)
	Guardrails(ctx context.Context) (policy.Guardrails, error)
}

// SubmitResult says what the rule did with a submission.
type SubmitResult struct {
	PostID        string     `json:"post_id"`
	State         string     `json:"state"`
	AutoApproveAt *time.Time `json:"auto_approve_at,omitempty"`
	Reasons       []string   `json:"reasons,omitempty"`
	Rule          string     `json:"rule"` // ask | auto | off, and where it came from
}

func (s *Service) guard(ctx context.Context) policy.Guardrails {
	if s.o.Rules == nil {
		return policy.DefaultGuardrails()
	}
	g, err := s.o.Rules.Guardrails(ctx)
	if err != nil {
		s.o.Log.Warn("guardrails", "err", err)
		return policy.DefaultGuardrails()
	}
	return g
}

// Paused reports whether all agents are paused (agent tokens are read-only).
func (s *Service) Paused(ctx context.Context) bool { return s.guard(ctx).Paused }

func blocking(ps []platform.Problem) []string {
	var out []string
	for _, p := range ps {
		if p.Blocking {
			out = append(out, p.Message)
		}
	}
	return out
}

// Submit is an agent asking for a draft to be released. The account's rule
// decides: wait for the person, open a veto window, or refuse. Agents can
// never approve; only the person or a rule the person set can.
func (s *Service) Submit(ctx context.Context, postID, rationale, actor string) (SubmitResult, error) {
	if !IsAgent(actor) {
		return SubmitResult{}, refuse("agents_only", "Submit is how agents ask for a release. Use Confirm instead.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return SubmitResult{}, err
	}
	if p.CreatedBy == ActorPerson {
		return SubmitResult{}, refuse("person_post", "This post was made by the person; only they can release it.")
	}
	if p.State != Draft && p.State != Vetoed {
		return SubmitResult{}, refuse("not_submittable", "Only drafts and vetoed posts can be submitted; this one is %s.", strings.ToLower(Labels[p.State]))
	}
	t, err := s.Target(ctx, p)
	if err != nil {
		return SubmitResult{}, err
	}
	rule := policy.Rule{Mode: policy.Ask, VetoHours: 12, Scope: "default"}
	if s.o.Rules != nil {
		if rule, err = s.o.Rules.For(ctx, t.Account); err != nil {
			return SubmitResult{}, err
		}
	}
	now := s.o.Clock.Now()
	d := policy.Decide(policy.Input{Now: now, Location: s.o.Location, ReleaseAt: p.ReleaseAt, Rule: rule, Guard: s.guard(ctx),
		Problems:    blocking(s.problems(t)),
		AutoThatDay: func(day time.Time) int { return s.countAutoDay(ctx, p.AccountID, p.ID, day) }})
	res := SubmitResult{PostID: p.ID, Reasons: d.Reasons, Rule: rule.Mode + " (" + rule.Scope + ")"}
	if d.Outcome == policy.Refused {
		res.State = p.State
		return res, &Error{Code: d.Code, Message: strings.Join(d.Reasons, " ")}
	}
	if rationale = strings.TrimSpace(rationale); rationale != "" {
		p.Rationale = rationale
	}
	p.SubmittedBy, p.SubmittedAt, p.AutoApproveAt, p.VetoNote = actor, &now, d.AutoApproveAt, ""
	msg := "submitted; waiting for the person (" + strings.Join(d.Reasons, " ") + ")"
	if d.Outcome == policy.VetoWindow {
		msg = "submitted; approves itself " + s.When(*d.AutoApproveAt) + " unless the person vetoes it"
	}
	if err := s.move(ctx, &p, d.Outcome, actor, msg); err != nil {
		return res, err
	}
	res.State, res.AutoApproveAt = p.State, p.AutoApproveAt
	return res, nil
}

// countAutoDay counts an account's agent posts that approved themselves, or
// will, on the local day of day (for the daily cap).
func (s *Service) countAutoDay(ctx context.Context, accountID, except string, day time.Time) int {
	loc := s.o.Location
	y, m, dd := day.In(loc).Date()
	from := time.Date(y, m, dd, 0, 0, 0, 0, loc)
	to := from.AddDate(0, 0, 1)
	in := func(t *time.Time) bool { return t != nil && !t.Before(from) && t.Before(to) }
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{AccountID: accountID})
	if err != nil {
		return 0
	}
	n := 0
	for _, p := range list {
		if p.ID == except || p.State == Cancelled || p.State == Draft || p.State == Vetoed {
			continue
		}
		if p.State == VetoWindow && in(p.AutoApproveAt) || p.ConfirmedBy == ActorRule && in(p.ConfirmedAt) {
			n++
		}
	}
	return n
}

// Withdraw takes back an agent's submission before it is approved.
func (s *Service) Withdraw(ctx context.Context, postID, actor string) (store.Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	if IsAgent(actor) && p.SubmittedBy != actor {
		return p, refuse("not_yours", "Only the agent that submitted a post can withdraw it.")
	}
	if !Submitted(p.State) && p.State != Vetoed {
		return p, refuse("not_withdrawable", "Only posts waiting for approval, in a veto window or vetoed can be withdrawn; this one is %s.", strings.ToLower(Labels[p.State]))
	}
	p.AutoApproveAt = nil
	return p, s.move(ctx, &p, Draft, actor, "withdrawn")
}

// Approve releases a submitted post. Only the person may (the HTTP layer
// refuses agent tokens).
func (s *Service) Approve(ctx context.Context, postID, actor string) (store.Post, error) {
	if IsAgent(actor) {
		return store.Post{}, refuse("person_required", "Only the person can approve a post.")
	}
	s.mu.Lock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		s.mu.Unlock()
		return p, err
	}
	if !Submitted(p.State) {
		s.mu.Unlock()
		return p, refuse("not_submitted", "Only posts waiting for approval or in a veto window can be approved; this one is %s.", strings.ToLower(Labels[p.State]))
	}
	t, err := s.Target(ctx, p)
	if err != nil {
		s.mu.Unlock()
		return p, err
	}
	if ps := s.problems(t); platform.HasProblems(ps) {
		s.mu.Unlock()
		return p, &Error{Code: "invalid_post", Message: ps[0].Message, Problems: ps}
	}
	now := s.o.Clock.Now()
	p.ConfirmedAt, p.ConfirmedBy, p.AutoApproveAt, p.Error, p.Attempts, p.NextAttemptAt = &now, actor, nil, "", 0, nil
	err = s.move(ctx, &p, Confirmed, actor, "approved: "+s.Plan(t))
	s.mu.Unlock()
	s.work.kick()
	return p, err
}

// Veto sends a submitted post back to its agent with an optional note.
func (s *Service) Veto(ctx context.Context, postID, note, actor string) (store.Post, error) {
	if IsAgent(actor) {
		return store.Post{}, refuse("person_required", "Only the person can veto a post.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	if !Submitted(p.State) {
		return p, refuse("not_submitted", "Only posts waiting for approval or in a veto window can be vetoed; this one is %s.", strings.ToLower(Labels[p.State]))
	}
	p.VetoNote, p.AutoApproveAt = strings.TrimSpace(note), nil
	msg := "vetoed"
	if p.VetoNote != "" {
		msg += ": " + p.VetoNote
	}
	return p, s.move(ctx, &p, Vetoed, actor, msg)
}

// ShiftVetoWindows moves every running veto window on by d (used when
// agents are resumed after a pause, so timers continue where they stopped).
func (s *Service) ShiftVetoWindows(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{VetoWindow}})
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.AutoApproveAt == nil {
			continue
		}
		t := p.AutoApproveAt.Add(d)
		p.AutoApproveAt = &t
		p.UpdatedAt = s.o.Clock.Now()
		if err := s.o.Store.Posts().Update(ctx, p); err != nil {
			return err
		}
		s.event(ctx, p, p.State, p.State, ActorSystem, fmt.Sprintf("agents were paused for %s; now approves itself %s", d.Round(time.Minute), s.When(t)))
	}
	return nil
}

// autoApprove ends veto windows whose time has come (worker).
func (s *Service) autoApprove(ctx context.Context) {
	g := s.guard(ctx)
	if g.Paused {
		return
	}
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{VetoWindow}})
	if err != nil {
		return
	}
	now := s.o.Clock.Now()
	approved := false
	s.mu.Lock()
	for _, p := range list {
		if p.AutoApproveAt == nil || p.AutoApproveAt.After(now) {
			continue
		}
		t, err := s.Target(ctx, p)
		if err != nil {
			continue
		}
		ok, why := policy.CanAutoApprove(now, s.o.Location, g, blocking(s.problems(t)))
		if !ok {
			p.AutoApproveAt = nil
			_ = s.move(ctx, &p, AwaitingApproval, ActorRule, why)
			continue
		}
		p.ConfirmedAt, p.ConfirmedBy, p.AutoApproveAt = &now, ActorRule, nil
		_ = s.move(ctx, &p, Confirmed, ActorRule, "veto window ended with no veto; approved by the rule: "+s.Plan(t))
		approved = true
	}
	s.mu.Unlock()
	if approved {
		s.work.kick()
	}
}

// Feedback is a person's decision on an agent's post.
type Feedback struct {
	PostID   string    `json:"post_id"`
	ItemID   string    `json:"item_id"`
	Title    string    `json:"title"`
	Account  string    `json:"account"`
	Decision string    `json:"decision"` // vetoed | approved | approved_by_rule | edited
	Note     string    `json:"note,omitempty"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
	State    string    `json:"state"`
}

// Feedback lists the person's (and rules') decisions on posts an agent
// submitted, newest first. agent "" = every agent.
func (s *Service) Feedback(ctx context.Context, agent string, limit int) ([]Feedback, error) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{})
	if err != nil {
		return nil, err
	}
	var out []Feedback
	for _, p := range list {
		if p.SubmittedBy == "" || agent != "" && strings.TrimPrefix(p.SubmittedBy, "agent:") != strings.TrimPrefix(agent, "agent:") {
			continue
		}
		evs, err := s.o.Store.PostEvents().List(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		item, _ := s.o.Store.Content().Get(ctx, p.ItemID)
		acct, _ := s.o.Store.Accounts().Get(ctx, p.AccountID)
		for _, e := range evs {
			f := Feedback{PostID: p.ID, ItemID: p.ItemID, Title: item.Title, Account: acct.DisplayName, By: e.Actor, At: e.At, State: p.State}
			switch {
			case e.State == Vetoed && e.FromState != Vetoed:
				f.Decision, f.Note = "vetoed", strings.TrimPrefix(strings.TrimPrefix(e.Message, "vetoed"), ": ")
			case e.State == Confirmed && (e.FromState == AwaitingApproval || e.FromState == VetoWindow):
				f.Decision = "approved"
				if e.Actor == ActorRule {
					f.Decision = "approved_by_rule"
				}
			default:
				continue
			}
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
