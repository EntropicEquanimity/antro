// Package content manages content items and antro's media library
// (docs/SPEC.md §3.4, §4). Media is copied into the library when added, so
// moving or deleting the original never breaks a scheduled post.
package content

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Options configure the service.
type Options struct {
	Store    store.Store
	Posts    *posts.Service
	MediaDir string // the library root; items live in <MediaDir>/<item id>/
	Clock    clock.Clock
	Bus      events.Bus
	Log      *slog.Logger
	// Probe reads a video's size and length; nil = only size and type are known.
	Probe func(ctx context.Context, path string) (Probe, error)
	// AgentRoots are the folders agents may attach files from (docs/SPEC.md
	// §12). Empty = the incoming folder only. The person is not limited.
	AgentRoots []string
}

// Probe is what a media probe found.
type Probe struct {
	Width, Height int
	DurationMS    int64
}

// Service manages content items.
type Service struct{ o Options }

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
	return &Service{o: o}
}

// Error is a refusal the person can act on.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

func refuse(code, format string, a ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

// MediaIn is a file to add: a path on this PC (or one returned by a drag and
// drop) and its role.
type MediaIn struct {
	Path string `json:"path"`
	Role string `json:"role"` // main (default) | thumbnail | carousel_slide
}

// PostIn is a target account for a new item.
type PostIn struct {
	AccountID string
	Fields    posts.DraftFields
}

// NewItem is everything needed to create a content item in one go.
type NewItem struct {
	Kind, Title, Description string
	Tags                     []string
	BrandID, Notes           string
	SourceRef                string
	Media                    []MediaIn
	Posts                    []PostIn
}

// Create makes a content item with its media and draft posts. If any part
// fails, nothing is kept.
func (s *Service) Create(ctx context.Context, in NewItem, actor string) (store.ContentItem, error) {
	if in.Kind == "" {
		in.Kind = string(platform.Long)
	}
	if !validKind(in.Kind) {
		return store.ContentItem{}, refuse("bad_kind", "Kind must be long, short or carousel.")
	}
	if in.BrandID != "" {
		if _, err := s.o.Store.Brands().Get(ctx, in.BrandID); err != nil {
			return store.ContentItem{}, refuse("bad_brand", "No brand %q.", in.BrandID)
		}
	}
	now := s.o.Clock.Now()
	c := store.ContentItem{ID: id.New(), Kind: in.Kind, Title: strings.TrimSpace(in.Title), Description: in.Description,
		Tags: cleanTags(in.Tags), BrandID: in.BrandID, Notes: in.Notes, SourceRef: in.SourceRef, CreatedBy: actor, CreatedAt: now, UpdatedAt: now}
	if err := s.o.Store.Content().Create(ctx, c); err != nil {
		return c, err
	}
	undo := func(err error) (store.ContentItem, error) {
		_ = s.remove(context.WithoutCancel(ctx), c.ID)
		return store.ContentItem{}, err
	}
	for _, m := range in.Media {
		if _, err := s.AddMedia(ctx, c.ID, m, actor); err != nil {
			return undo(err)
		}
	}
	for _, p := range in.Posts {
		if _, err := s.o.Posts.Create(ctx, c.ID, p.AccountID, p.Fields, actor); err != nil {
			return undo(err)
		}
	}
	_ = s.o.Store.Activity().Add(ctx, store.Activity{At: now, Actor: actor, Verb: "content_created", ObjectType: "content", ObjectID: c.ID,
		Message: fmt.Sprintf("created %s %q", in.Kind, c.Title)})
	s.o.Bus.Publish(events.Event{Type: "content.created", At: now, Actor: actor, Data: c.ID})
	return c, nil
}

func validKind(k string) bool {
	return k == string(platform.Long) || k == string(platform.Short) || k == string(platform.Carousel)
}

func cleanTags(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			out = append(out, t)
		}
	}
	return out
}

// ItemPatch is an edit to an item; nil fields are unchanged.
type ItemPatch struct {
	Kind, Title, Description, BrandID, Notes *string
	Tags                                     *[]string
}

// Update edits an item. Its kind can change only while no post has gone
// past draft. Posts already on a platform keep their old text until the
// person applies the change to them.
func (s *Service) Update(ctx context.Context, itemID string, p ItemPatch, actor string) (store.ContentItem, error) {
	c, err := s.o.Store.Content().Get(ctx, itemID)
	if err != nil {
		return c, err
	}
	if err := s.agentGuard(ctx, c, actor); err != nil {
		return c, err
	}
	if p.Kind != nil && *p.Kind != c.Kind {
		if !validKind(*p.Kind) {
			return c, refuse("bad_kind", "Kind must be long, short or carousel.")
		}
		list, err := s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: itemID})
		if err != nil {
			return c, err
		}
		for _, po := range list {
			if po.State != posts.Draft {
				return c, refuse("kind_locked", "The kind can't change once a post has been confirmed.")
			}
		}
		c.Kind = *p.Kind
	}
	if p.Title != nil {
		c.Title = strings.TrimSpace(*p.Title)
	}
	if p.Description != nil {
		c.Description = *p.Description
	}
	if p.Tags != nil {
		c.Tags = cleanTags(*p.Tags)
	}
	if p.BrandID != nil {
		if *p.BrandID != "" {
			if _, err := s.o.Store.Brands().Get(ctx, *p.BrandID); err != nil {
				return c, refuse("bad_brand", "No brand %q.", *p.BrandID)
			}
		}
		c.BrandID = *p.BrandID
	}
	if p.Notes != nil {
		c.Notes = *p.Notes
	}
	c.UpdatedAt = s.o.Clock.Now()
	if err := s.o.Store.Content().Update(ctx, c); err != nil {
		return c, err
	}
	s.o.Bus.Publish(events.Event{Type: "content.updated", At: c.UpdatedAt, Actor: actor, Data: c.ID})
	return c, nil
}

// Delete removes an item, its draft posts and its media files. Items with a
// post that is uploading or on a platform can't be deleted: cancel those
// first (the history stays).
func (s *Service) Delete(ctx context.Context, itemID, actor string) error {
	c, err := s.o.Store.Content().Get(ctx, itemID)
	if err != nil {
		return err
	}
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: itemID})
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.PlatformPostID != "" || p.State == posts.Uploading || p.State == posts.Confirmed {
			return refuse("has_live_posts", "This item has posts that are uploading or on a platform. Cancel them first; items that were published are kept for their history.")
		}
	}
	if err := s.remove(ctx, itemID); err != nil {
		return err
	}
	now := s.o.Clock.Now()
	_ = s.o.Store.Activity().Add(ctx, store.Activity{At: now, Actor: actor, Verb: "content_deleted", ObjectType: "content", ObjectID: itemID,
		Message: fmt.Sprintf("deleted %q", c.Title)})
	s.o.Bus.Publish(events.Event{Type: "content.deleted", At: now, Actor: actor, Data: itemID})
	return nil
}

func (s *Service) remove(ctx context.Context, itemID string) error {
	if err := s.o.Store.Content().Delete(ctx, itemID); err != nil {
		return err
	}
	if s.o.MediaDir != "" {
		if err := os.RemoveAll(filepath.Join(s.o.MediaDir, itemID)); err != nil {
			s.o.Log.Warn("removing media folder", "item", itemID, "err", err)
		}
	}
	return nil
}

// View is an item with its media and posts.
type View struct {
	store.ContentItem
	Media []store.Media
	Posts []store.Post
}

// Get returns an item with its media and posts.
func (s *Service) Get(ctx context.Context, itemID string) (View, error) {
	c, err := s.o.Store.Content().Get(ctx, itemID)
	if err != nil {
		return View{}, err
	}
	v := View{ContentItem: c}
	if v.Media, err = s.o.Store.Media().ListByItem(ctx, itemID); err != nil {
		return v, err
	}
	v.Posts, err = s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: itemID})
	byCreated(v.Posts)
	return v, err
}

// byCreated keeps an item's posts in the order they were added, so cards
// don't jump around when a release time changes.
func byCreated(ps []store.Post) {
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].CreatedAt.Before(ps[j].CreatedAt) })
}

// List returns items with their media and posts, newest first.
func (s *Service) List(ctx context.Context, f store.ContentFilter) ([]View, error) {
	items, err := s.o.Store.Content().List(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(items))
	for _, c := range items {
		v := View{ContentItem: c}
		if v.Media, err = s.o.Store.Media().ListByItem(ctx, c.ID); err != nil {
			return nil, err
		}
		if v.Posts, err = s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: c.ID}); err != nil {
			return nil, err
		}
		byCreated(v.Posts)
		out = append(out, v)
	}
	return out, nil
}

// ErrNoFile means a media path doesn't point to a file.
var ErrNoFile = errors.New("file not found")

// agentGuard stops an agent from changing the person's items, or an item
// that has a post past draft (withdraw it first).
func (s *Service) agentGuard(ctx context.Context, item store.ContentItem, actor string) error {
	if !posts.IsAgent(actor) {
		return nil
	}
	if item.CreatedBy == posts.ActorPerson {
		return refuse("person_item", "This item was made by the person; agents can't change it.")
	}
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: item.ID})
	if err != nil {
		return err
	}
	for _, po := range list {
		if !posts.AgentEditable(po.State) {
			return refuse("not_editable", "A post of this item is already submitted or released; withdraw it before changing the item.")
		}
	}
	return nil
}
