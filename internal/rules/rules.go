// Package rules stores the release rules and guardrails (docs/SPEC.md §5.3)
// and answers which rule applies to an account. The decisions themselves
// are in package policy.
package rules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/policy"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Guardrail keys.
const (
	KeyPaused     = "all_agents_paused"
	KeyPausedAt   = "paused_at"
	KeyMinVeto    = "min_veto_hours"
	KeyQuietHours = "quiet_hours"
)

// Service reads and changes rules.
type Service struct {
	Store store.Store
	Clock clock.Clock
	Bus   events.Bus
	// OnResume shifts veto-window timers by how long agents were paused.
	OnResume func(ctx context.Context, pausedFor time.Duration) error
}

// Error is a refusal the person can act on.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// For returns the rule for an account: its own, else its brand's, else Ask me.
func (s *Service) For(ctx context.Context, a store.Account) (policy.Rule, error) {
	list, err := s.Store.Rules().List(ctx)
	if err != nil {
		return policy.Rule{}, err
	}
	var brand *store.Rule
	for i, r := range list {
		if r.Scope == "account:"+a.ID {
			return toPolicy(r), nil
		}
		if r.Scope == "brand:"+a.BrandID {
			brand = &list[i]
		}
	}
	if brand != nil {
		return toPolicy(*brand), nil
	}
	return policy.Rule{Mode: policy.Ask, VetoHours: 12, DailyCap: 3, Scope: "default"}, nil
}

func toPolicy(r store.Rule) policy.Rule {
	return policy.Rule{Mode: r.Mode, VetoHours: r.VetoHours, DailyCap: r.DailyCap, Scope: r.Scope}
}

// List returns every stored rule.
func (s *Service) List(ctx context.Context) ([]store.Rule, error) { return s.Store.Rules().List(ctx) }

// Set saves a rule for "brand:<id>" or "account:<id>". Setting a brand rule
// with accounts=true also clears its accounts' own rules, so they follow it.
// Changing a rule never touches posts already submitted.
func (s *Service) Set(ctx context.Context, r store.Rule, clearAccounts bool, actor string) (store.Rule, error) {
	kind, id, _ := strings.Cut(r.Scope, ":")
	switch {
	case kind != "brand" && kind != "account" || id == "":
		return r, &Error{"scope must be brand:<id> or account:<id>"}
	case r.Mode != policy.Ask && r.Mode != policy.Auto && r.Mode != policy.Off:
		return r, &Error{"mode must be ask, auto or off"}
	case r.VetoHours < 0 || r.VetoHours > 24*30:
		return r, &Error{"the veto window must be between 0 and 720 hours"}
	case r.DailyCap < 0 || r.DailyCap > 100:
		return r, &Error{"the daily cap must be between 0 and 100"}
	}
	if kind == "brand" {
		if _, err := s.Store.Brands().Get(ctx, id); err != nil {
			return r, err
		}
	} else if _, err := s.Store.Accounts().Get(ctx, id); err != nil {
		return r, err
	}
	r.UpdatedAt = s.Clock.Now()
	if err := s.Store.Rules().Put(ctx, r); err != nil {
		return r, err
	}
	if kind == "brand" && clearAccounts {
		accts, err := s.Store.Accounts().List(ctx)
		if err != nil {
			return r, err
		}
		for _, a := range accts {
			if a.BrandID == id {
				_ = s.Store.Rules().Delete(ctx, "account:"+a.ID)
			}
		}
	}
	s.log(ctx, actor, "rule_changed", fmt.Sprintf("set %s to %s (veto window %s, cap %d a day)", r.Scope, r.Mode, policy.Hours(r.VetoHours), r.DailyCap))
	return r, nil
}

// ClearAccount removes an account's own rule so it follows its brand.
func (s *Service) ClearAccount(ctx context.Context, accountID, actor string) error {
	if err := s.Store.Rules().Delete(ctx, "account:"+accountID); err != nil {
		return err
	}
	s.log(ctx, actor, "rule_changed", "account "+accountID+" follows its brand's rule again")
	return nil
}

// Guardrails returns the current guardrails.
func (s *Service) Guardrails(ctx context.Context) (policy.Guardrails, error) {
	g := policy.DefaultGuardrails()
	m, err := s.Store.Guardrails().All(ctx)
	if err != nil {
		return g, err
	}
	g.Paused = m[KeyPaused] == "true"
	if t, err := time.Parse(time.RFC3339Nano, m[KeyPausedAt]); err == nil {
		g.PausedAt = &t
	}
	if v, err := strconv.ParseFloat(m[KeyMinVeto], 64); err == nil {
		g.MinVetoHours = v
	}
	g.QuietHours = m[KeyQuietHours]
	return g, nil
}

// GuardrailPatch changes guardrails; nil fields are unchanged.
type GuardrailPatch struct {
	Paused       *bool
	MinVetoHours *float64
	QuietHours   *string
}

// SetGuardrails saves guardrails. Pausing stops veto-window timers;
// resuming moves them on by the time agents were paused.
func (s *Service) SetGuardrails(ctx context.Context, p GuardrailPatch, actor string) (policy.Guardrails, error) {
	g, err := s.Guardrails(ctx)
	if err != nil {
		return g, err
	}
	if p.MinVetoHours != nil {
		if *p.MinVetoHours < 0 || *p.MinVetoHours > 72 {
			return g, &Error{"the minimum veto window must be between 0 and 72 hours"}
		}
		if err := s.Store.Guardrails().Set(ctx, KeyMinVeto, strconv.FormatFloat(*p.MinVetoHours, 'f', -1, 64)); err != nil {
			return g, err
		}
		s.log(ctx, actor, "guardrail_changed", "minimum veto window "+policy.Hours(*p.MinVetoHours))
	}
	if p.QuietHours != nil {
		q := strings.TrimSpace(*p.QuietHours)
		if _, _, ok := policy.ParseQuiet(q); q != "" && !ok {
			return g, &Error{`quiet hours look like "23:00-08:00"`}
		}
		if err := s.Store.Guardrails().Set(ctx, KeyQuietHours, q); err != nil {
			return g, err
		}
		s.log(ctx, actor, "guardrail_changed", "quiet hours "+map[bool]string{true: "off", false: q}[q == ""])
	}
	if p.Paused != nil && *p.Paused != g.Paused {
		now := s.Clock.Now()
		if *p.Paused {
			if err := s.Store.Guardrails().Set(ctx, KeyPausedAt, now.Format(time.RFC3339Nano)); err != nil {
				return g, err
			}
		} else if g.PausedAt != nil && s.OnResume != nil {
			if err := s.OnResume(ctx, now.Sub(*g.PausedAt)); err != nil {
				return g, err
			}
		}
		if err := s.Store.Guardrails().Set(ctx, KeyPaused, strconv.FormatBool(*p.Paused)); err != nil {
			return g, err
		}
		verb := map[bool]string{true: "agents_paused", false: "agents_resumed"}[*p.Paused]
		s.log(ctx, actor, verb, map[bool]string{true: "paused all agents", false: "agents running again"}[*p.Paused])
		if s.Bus != nil {
			s.Bus.Publish(events.Event{Type: "agents." + strings.TrimPrefix(verb, "agents_"), At: now, Actor: actor})
		}
	}
	return s.Guardrails(ctx)
}

func (s *Service) log(ctx context.Context, actor, verb, msg string) {
	_ = s.Store.Activity().Add(ctx, store.Activity{At: s.Clock.Now(), Actor: actor, Verb: verb, ObjectType: "rules", Message: msg})
}

// IsError reports whether err is a refusal.
func IsError(err error) bool {
	var e *Error
	return errors.As(err, &e)
}
