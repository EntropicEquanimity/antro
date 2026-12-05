// Package briefs holds the work the person asks agents to do (docs/SPEC.md
// §11.1). An agent claims an open brief, makes a draft for it and marks it
// drafted; the person can edit, drop or reopen any brief.
package briefs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Brief states.
const (
	Open    = "open"
	Claimed = "claimed"
	Drafted = "drafted"
	Done    = "done"
	Dropped = "dropped"
)

// Error is a refusal the caller can act on.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

func refuse(code, f string, a ...any) error { return &Error{code, fmt.Sprintf(f, a...)} }

// Service stores briefs.
type Service struct {
	Store store.Store
	Clock clock.Clock
}

// New is what the person enters.
type New struct {
	BrandID, Kind, Title, Notes string
	DueAt                       *time.Time
}

// Patch changes a brief; nil fields stay. Agents may only set State, ItemID and Notes on a brief they claimed.
type Patch struct {
	BrandID, Kind, Title, Notes, State, ItemID *string
	DueAt                                      *time.Time
	ClearDue                                   bool
}

func isAgent(actor string) bool { return strings.HasPrefix(actor, "agent:") }

// List returns briefs in the given states (none = open and claimed).
func (s *Service) List(ctx context.Context, states []string) ([]store.Brief, error) {
	return s.Store.Briefs().List(ctx, states)
}

// Get returns one brief.
func (s *Service) Get(ctx context.Context, id string) (store.Brief, error) {
	return s.Store.Briefs().Get(ctx, id)
}

// Create adds a brief (person only; the HTTP layer enforces it, and so do we).
func (s *Service) Create(ctx context.Context, in New, actor string) (store.Brief, error) {
	if isAgent(actor) {
		return store.Brief{}, refuse("person_required", "Only the person can write a brief.")
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return store.Brief{}, refuse("title_required", "A brief needs a title.")
	}
	if in.Kind != "" && in.Kind != "long" && in.Kind != "short" && in.Kind != "carousel" {
		return store.Brief{}, refuse("bad_kind", "Kind must be long, short, carousel or empty.")
	}
	if in.BrandID != "" {
		if _, err := s.Store.Brands().Get(ctx, in.BrandID); err != nil {
			return store.Brief{}, refuse("bad_brand", "No brand %q.", in.BrandID)
		}
	}
	now := s.Clock.Now()
	b := store.Brief{ID: id.New(), BrandID: in.BrandID, Kind: in.Kind, Title: in.Title, Notes: in.Notes, DueAt: in.DueAt, State: Open, CreatedAt: now, UpdatedAt: now}
	if err := s.Store.Briefs().Create(ctx, b); err != nil {
		return b, err
	}
	s.log(ctx, actor, "brief_created", b, "new brief: "+b.Title)
	return b, nil
}

// Claim lets an agent take an open brief.
func (s *Service) Claim(ctx context.Context, briefID, actor string) (store.Brief, error) {
	if !isAgent(actor) {
		return store.Brief{}, refuse("agents_only", "Briefs are claimed by agents.")
	}
	b, err := s.Store.Briefs().Get(ctx, briefID)
	if err != nil {
		return b, err
	}
	if b.State != Open {
		who := ""
		if b.ClaimedBy != "" {
			who = " by " + b.ClaimedBy
		}
		return b, refuse("not_open", "This brief is %s%s.", b.State, who)
	}
	b.State, b.ClaimedBy, b.UpdatedAt = Claimed, strings.TrimPrefix(actor, "agent:"), s.Clock.Now()
	if err := s.Store.Briefs().Update(ctx, b); err != nil {
		return b, err
	}
	s.log(ctx, actor, "brief_claimed", b, "claimed brief: "+b.Title)
	return b, nil
}

// Update edits a brief. The person can change anything and reopen or drop
// it; the agent that claimed it can add notes, link its content item and
// move it to drafted or done.
func (s *Service) Update(ctx context.Context, briefID string, p Patch, actor string) (store.Brief, error) {
	b, err := s.Store.Briefs().Get(ctx, briefID)
	if err != nil {
		return b, err
	}
	if isAgent(actor) {
		if b.ClaimedBy != strings.TrimPrefix(actor, "agent:") || b.State == Dropped {
			return b, refuse("not_yours", "Only the agent that claimed a brief can update it.")
		}
		if p.BrandID != nil || p.Kind != nil || p.Title != nil || p.DueAt != nil || p.ClearDue {
			return b, refuse("person_required", "Agents can't change what was asked; only notes, state and the linked item.")
		}
		if p.State != nil && *p.State != Claimed && *p.State != Drafted && *p.State != Done && *p.State != Open {
			return b, refuse("bad_state", "An agent can set a brief to claimed, drafted or done, or give it back (open).")
		}
	}
	if p.Title != nil {
		if t := strings.TrimSpace(*p.Title); t != "" {
			b.Title = t
		}
	}
	if p.BrandID != nil {
		b.BrandID = *p.BrandID
	}
	if p.Kind != nil {
		b.Kind = *p.Kind
	}
	if p.Notes != nil {
		b.Notes = *p.Notes
	}
	if p.DueAt != nil {
		b.DueAt = p.DueAt
	}
	if p.ClearDue {
		b.DueAt = nil
	}
	if p.ItemID != nil {
		if *p.ItemID != "" {
			if _, err := s.Store.Content().Get(ctx, *p.ItemID); err != nil {
				return b, refuse("bad_item", "No content item %q.", *p.ItemID)
			}
		}
		b.ItemID = *p.ItemID
	}
	if p.State != nil {
		switch *p.State {
		case Open, Claimed, Drafted, Done, Dropped:
		default:
			return b, refuse("bad_state", "State must be open, claimed, drafted, done or dropped.")
		}
		b.State = *p.State
		if b.State == Open {
			b.ClaimedBy = ""
		}
	}
	b.UpdatedAt = s.Clock.Now()
	if err := s.Store.Briefs().Update(ctx, b); err != nil {
		return b, err
	}
	s.log(ctx, actor, "brief_updated", b, fmt.Sprintf("brief %q is now %s", b.Title, b.State))
	return b, nil
}

func (s *Service) log(ctx context.Context, actor, verb string, b store.Brief, msg string) {
	_ = s.Store.Activity().Add(ctx, store.Activity{At: s.Clock.Now(), Actor: actor, Verb: verb, ObjectType: "brief", ObjectID: b.ID, Message: msg})
}
