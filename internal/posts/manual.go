package posts

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Notice is a message for the person that should reach them even when the
// dashboard is closed. Path is the dashboard page to open when they click it.
type Notice struct {
	Title, Body, Path string
}

// ManualStatKeys are the optional numbers the person may enter for a post
// they made by hand (docs/SPEC.md §7.4).
var ManualStatKeys = []string{platform.MetricViews, platform.MetricLikes, platform.MetricComments}

// releaseManual turns confirmed posts of manual platforms into kits waiting
// for the person. Nothing is uploaded; the release time only decides when the
// reminder fires.
func (s *Service) releaseManual(ctx context.Context) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{Confirmed}})
	if err != nil || len(list) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range list {
		if p.ConfirmedAt == nil || s.holdOf(ctx, p) != platform.HoldManual {
			continue // never release what nobody confirmed (§8)
		}
		msg := "the kit is ready; post it by hand"
		if p.ReleaseAt != nil {
			msg += " at " + s.When(*p.ReleaseAt)
		}
		p.Error, p.RemoteState, p.RemindedAt = "", "waiting for you to post it", nil
		_ = s.move(ctx, &p, AwaitingManual, ActorSystem, msg)
	}
}

// ManualDue reports whether the person should post now: the release time has
// come, or the post has none.
func ManualDue(p store.Post, now time.Time) bool {
	return p.ReleaseAt == nil || !p.ReleaseAt.After(now)
}

// remind raises one notification per due kit, once, even across restarts.
func (s *Service) remind(ctx context.Context) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{AwaitingManual}})
	if err != nil {
		return
	}
	now := s.o.Clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range list {
		if p.RemindedAt != nil || !ManualDue(p, now) {
			continue
		}
		p.RemindedAt = &now
		if err := s.o.Store.Posts().Update(ctx, p); err != nil {
			continue
		}
		t, err := s.Target(ctx, p)
		if err != nil {
			continue
		}
		who := t.Platform.Capabilities().Name
		if b, err := s.o.Store.Brands().Get(ctx, t.Account.BrandID); err == nil {
			who += " — " + b.Name
		}
		title := t.Publish.Title
		if title == "" {
			title = "a post"
		}
		s.event(ctx, p, p.State, p.State, ActorSystem, "reminder: time to post on "+t.Platform.Capabilities().Name)
		s.o.Bus.Publish(events.Event{Type: "post.reminder", At: now, Actor: ActorSystem, Data: p.ID})
		if s.o.Notify != nil {
			s.o.Notify(Notice{Title: "Time to post on " + who, Body: title, Path: "/manual#post-" + p.ID})
		}
	}
}

// ManualEntry is one post in the Manual queue with its kit.
type ManualEntry struct {
	Target Target
	Kit    platform.Kit
	Due    bool
}

// Kit builds the kit of a post on a manual platform.
func (s *Service) Kit(ctx context.Context, postID string) (ManualEntry, error) {
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return ManualEntry{}, err
	}
	return s.entry(ctx, p)
}

func (s *Service) entry(ctx context.Context, p store.Post) (ManualEntry, error) {
	t, err := s.Target(ctx, p)
	if err != nil {
		return ManualEntry{}, err
	}
	mh, ok := t.Platform.(platform.ManualHelper)
	if !ok {
		return ManualEntry{}, refuse("not_manual", "%s posts are made by antro, not by hand.", t.Platform.Capabilities().Name)
	}
	k := mh.PrepareManual(t.Publish)
	for _, pr := range mh.ValidateManual(t.Publish) {
		if pr.Message != "" {
			k.Warnings = append(k.Warnings, pr.Message)
		}
	}
	return ManualEntry{Target: t, Kit: k, Due: ManualDue(p, s.o.Clock.Now())}, nil
}

// ManualQueue lists the kits waiting for the person, soonest first, and the
// last few posts they logged.
func (s *Service) ManualQueue(ctx context.Context, loggedLimit int) (waiting, logged []ManualEntry, err error) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{AwaitingManual, Logged}})
	if err != nil {
		return nil, nil, err
	}
	sort.SliceStable(list, func(i, j int) bool { // waiting first (already soonest first), then newest logged
		wi, wj := list[i].State == AwaitingManual, list[j].State == AwaitingManual
		if wi != wj {
			return wi
		}
		if !wi {
			return stamp(list[i]).After(stamp(list[j]))
		}
		return false
	})
	for _, p := range list {
		if p.State == Logged && len(logged) >= loggedLimit {
			continue
		}
		e, err := s.entry(ctx, p)
		if err != nil {
			continue // an account or platform that went away
		}
		if p.State == Logged {
			logged = append(logged, e)
		} else {
			waiting = append(waiting, e)
		}
	}
	return waiting, logged, nil
}

func stamp(p store.Post) time.Time {
	if p.PublishedAt != nil {
		return *p.PublishedAt
	}
	return p.UpdatedAt
}

// Logged is what the person reports when they have posted by hand.
type LoggedPost struct {
	Link  string             // address of the live post; may be empty
	Stats map[string]float64 // optional views, likes, comments
}

// MarkPosted records that the person posted by hand. Calling it again on a
// logged post corrects the link or the numbers.
func (s *Service) MarkPosted(ctx context.Context, postID string, in LoggedPost, actor string) (store.Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	if IsAgent(actor) {
		return p, refuse("person_required", "Only the person can say a post was made.")
	}
	if p.State != AwaitingManual && p.State != Logged {
		return p, refuse("not_manual", "Only a post waiting to be made by hand can be marked as posted; this one is %s.", strings.ToLower(Labels[p.State]))
	}
	link := strings.TrimSpace(in.Link)
	if link != "" {
		u, err := url.Parse(link)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return p, refuse("bad_link", "That doesn't look like a web address. Paste the full link of the post (starting with https://) or leave it empty.")
		}
	}
	stats := map[string]any{}
	for _, k := range ManualStatKeys {
		if v, ok := in.Stats[k]; ok {
			if v < 0 {
				return p, refuse("bad_stats", "%s can't be negative.", k)
			}
			stats[k] = v
		}
	}
	if p.Settings == nil {
		p.Settings = map[string]any{}
	}
	if len(stats) > 0 {
		p.Settings["manual_stats"] = stats
	} else {
		delete(p.Settings, "manual_stats")
	}
	p.Permalink = link
	if p.State == Logged {
		p.UpdatedAt = s.o.Clock.Now()
		if err := s.o.Store.Posts().Update(ctx, p); err != nil {
			return p, err
		}
		s.event(ctx, p, p.State, p.State, actor, "changed the link or numbers of the post")
		return p, nil
	}
	now := s.o.Clock.Now()
	p.PublishedAt, p.RemoteState, p.Error = &now, "posted by hand", ""
	msg := "posted by hand"
	if link != "" {
		msg += ": " + link
	}
	return p, s.move(ctx, &p, Logged, actor, msg)
}

// Reopen takes a logged post back to the queue (a mistaken click).
func (s *Service) Reopen(ctx context.Context, postID, actor string) (store.Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	if p.State != Logged {
		return p, refuse("not_logged", "Only a post marked as posted can go back to the queue.")
	}
	p.Permalink, p.PublishedAt, p.RemoteState = "", nil, "waiting for you to post it"
	delete(p.Settings, "manual_stats")
	return p, s.move(ctx, &p, AwaitingManual, actor, "back in the queue")
}

// KitFilePath returns the path of file i of a post's kit, for "Show file".
// Only files that belong to the post can be asked for.
func (s *Service) KitFilePath(ctx context.Context, postID string, i int) (string, error) {
	e, err := s.Kit(ctx, postID)
	if err != nil {
		return "", err
	}
	if i < 0 || i >= len(e.Kit.Files) {
		return "", refuse("no_such_file", "This post has no file number %d.", i+1)
	}
	return e.Kit.Files[i].Path, nil
}

// ManualStats returns the numbers the person entered for a logged post.
func ManualStats(p store.Post) map[string]float64 {
	m, _ := p.Settings["manual_stats"].(map[string]any)
	out := map[string]float64{}
	for k, v := range m {
		if f, ok := v.(float64); ok {
			out[k] = f
		}
	}
	return out
}
