// Package notify tells the person things that need them (docs/SPEC.md §10).
// Every notice goes in the dashboard's bell and stays until dismissed. Which
// kinds also raise a Windows toast, and whether a 9:00 summary is sent, are
// the person's settings.
package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Kind is what a notice is about; each can have its toast switched off.
type Kind struct {
	ID, Label string
	ToastOn   bool // default
}

// Kinds lists every notice kind in the order the settings show them.
var Kinds = []Kind{
	{"manual_due", "A post on X or TikTok is due", true},
	{"upload_failed", "An upload or release failed", true},
	{"needs_reconnect", "An account needs to be connected again", true},
	{"missed", "A release was missed (antro was off)", true},
	{"backup_failed", "The daily backup failed", true},
	{"digest", "Daily summary of today's releases", true},
}

// DigestHour is when the summary is sent, in the person's time zone.
const DigestHour = 9

const (
	keyToast      = "notify.toast."
	keyDigest     = "notify.digest"      // "1" = send the daily summary
	keyDigestLast = "notify.digest_last" // date of the last summary
)

// Settings are the person's notification choices.
type Settings struct {
	Toasts map[string]bool `json:"toasts"` // by kind
	Digest bool            `json:"digest"`
}

// Service stores notices and decides which raise a toast.
type Service struct {
	Store    store.Store
	Clock    clock.Clock
	Bus      events.Bus
	Log      *slog.Logger
	Location *time.Location
	// Toast raises the desktop notification; nil = bell only.
	Toast func(title, body, path string)
	// Describe names a post for people: "<Platform — Brand>" and its title.
	Describe func(ctx context.Context, p store.Post) (who, title string)
}

// Send adds a notice to the bell and, if the kind's toast is on, raises a toast.
func (s *Service) Send(ctx context.Context, kind, title, body, path string) {
	n := store.Notice{ID: id.New(), Kind: kind, Title: title, Body: body, Path: path, At: s.Clock.Now()}
	if err := s.Store.Notices().Add(ctx, n); err != nil {
		s.Log.Warn("notice not saved", "err", err)
	}
	if s.Toast != nil && s.toastOn(ctx, kind) {
		s.Toast(title, body, path)
	}
}

func (s *Service) toastOn(ctx context.Context, kind string) bool {
	if v, ok, _ := s.Store.Settings().Get(ctx, keyToast+kind); ok {
		return v == "1"
	}
	for _, k := range Kinds {
		if k.ID == kind {
			return k.ToastOn
		}
	}
	return true
}

// Settings returns the current choices.
func (s *Service) Settings(ctx context.Context) Settings {
	out := Settings{Toasts: map[string]bool{}}
	for _, k := range Kinds {
		out.Toasts[k.ID] = s.toastOn(ctx, k.ID)
	}
	v, _, _ := s.Store.Settings().Get(ctx, keyDigest)
	out.Digest = v == "1"
	return out
}

// Save stores the choices; unknown kinds are ignored.
func (s *Service) Save(ctx context.Context, in Settings) error {
	for _, k := range Kinds {
		if on, ok := in.Toasts[k.ID]; ok {
			if err := s.Store.Settings().Set(ctx, keyToast+k.ID, flag(on)); err != nil {
				return err
			}
		}
	}
	return s.Store.Settings().Set(ctx, keyDigest, flag(in.Digest))
}

func flag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// Watch turns events into notices: failed and missed posts, accounts that
// need to be connected again. It returns the function that stops watching.
func (s *Service) Watch() (stop func()) {
	var unsub []func()
	post := func(state, kind, title string) {
		unsub = append(unsub, s.Bus.Subscribe("post."+state, func(e events.Event) {
			pid, _ := e.Data.(string)
			p, err := s.Store.Posts().Get(context.Background(), pid)
			if err != nil {
				return
			}
			who, name := s.describe(context.Background(), p)
			body := name
			if state == "failed" && p.Error != "" {
				body += ": " + p.Error
			}
			s.Send(context.Background(), kind, title+" on "+who, body, "/content/"+p.ItemID)
		}))
	}
	post("failed", "upload_failed", "Release failed")
	post("missed", "missed", "Release missed")
	unsub = append(unsub, s.Bus.Subscribe("account.needs_reauth", func(e events.Event) {
		aid, _ := e.Data.(string)
		name := "An account"
		if a, err := s.Store.Accounts().Get(context.Background(), aid); err == nil {
			name = a.DisplayName
			if name == "" {
				name = a.Handle
			}
		}
		s.Send(context.Background(), "needs_reconnect", name+" needs to be connected again", "Posting there is paused until you sign in again.", "/accounts")
	}))
	return func() {
		for _, u := range unsub {
			u()
		}
	}
}

func (s *Service) describe(ctx context.Context, p store.Post) (who, title string) {
	if s.Describe != nil {
		who, title = s.Describe(ctx, p)
	}
	if who == "" {
		who = "an account"
	}
	if title == "" {
		title = p.Title
	}
	if title == "" {
		title = "a post"
	}
	return who, title
}

// Run sends the daily summary at 9:00 if it is switched on. It returns when ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.digestIfDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) digestIfDue(ctx context.Context) {
	if !s.Settings(ctx).Digest {
		return
	}
	now := s.Clock.Now().In(s.Location)
	if now.Hour() < DigestHour {
		return
	}
	day := now.Format("2006-01-02")
	if last, _, _ := s.Store.Settings().Get(ctx, keyDigestLast); last == day {
		return
	}
	_ = s.Store.Settings().Set(ctx, keyDigestLast, day)
	s.SendDigest(ctx)
}

// releasing are the states in which a post still has a release ahead of it.
var releasing = []string{"awaiting_approval", "veto_window", "confirmed", "scheduled_platform", "queued_app", "awaiting_manual"}

// SendDigest sends today's summary now.
func (s *Service) SendDigest(ctx context.Context) {
	now := s.Clock.Now().In(s.Location)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.Location)
	to := from.AddDate(0, 0, 1)
	list, err := s.Store.Posts().List(ctx, store.PostFilter{States: releasing, From: &from, To: &to})
	if err != nil {
		s.Log.Warn("digest", "err", err)
		return
	}
	title, body := Digest(list, func(p store.Post) (string, string) { return s.describe(ctx, p) }, s.Location)
	s.Send(ctx, "digest", title, body, "/content")
}

// Digest words the summary for posts releasing today.
func Digest(list []store.Post, describe func(store.Post) (who, title string), loc *time.Location) (title, body string) {
	if len(list) == 0 {
		return "Nothing releases today", "No posts are scheduled for today."
	}
	title = fmt.Sprintf("%d release%s today", len(list), map[bool]string{true: "", false: "s"}[len(list) == 1])
	var lines []string
	for i, p := range list {
		if i == 5 {
			lines = append(lines, fmt.Sprintf("and %d more", len(list)-5))
			break
		}
		who, name := describe(p)
		at := ""
		if p.ReleaseAt != nil {
			at = p.ReleaseAt.In(loc).Format("15:04") + " "
		}
		lines = append(lines, at+who+": "+name)
	}
	return title, strings.Join(lines, "\n")
}
