package notify

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
)

func setup(t *testing.T) (*Service, *clock.Fake, *[]string) {
	t.Helper()
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	loc := time.FixedZone("Taipei", 8*3600)
	fc := clock.NewFake(time.Date(2026, 12, 5, 0, 30, 0, 0, time.UTC)) // 08:30 in Taipei
	var toasts []string
	return &Service{Store: db, Clock: fc, Bus: events.NewMemory(), Log: slog.Default(), Location: loc,
		Toast: func(title, body, path string) { toasts = append(toasts, title) }}, fc, &toasts
}

func TestSendAlwaysFillsBellAndToastsByKindSetting(t *testing.T) {
	s, _, toasts := setup(t)
	ctx := context.Background()
	s.Send(ctx, "manual_due", "Time to post", "x", "/manual")
	if len(*toasts) != 1 {
		t.Fatal("toast default is on")
	}
	cur := s.Settings(ctx)
	cur.Toasts["manual_due"] = false
	if err := s.Save(ctx, cur); err != nil {
		t.Fatal(err)
	}
	s.Send(ctx, "manual_due", "Time to post again", "x", "/manual")
	if len(*toasts) != 1 {
		t.Fatal("toast should be off now")
	}
	list, _ := s.Store.Notices().List(ctx, 10)
	if len(list) != 2 {
		t.Fatalf("bell has %d notices, want both", len(list))
	}
	if n, _ := s.Store.Notices().Unread(ctx); n != 2 {
		t.Fatalf("unread %d", n)
	}
	s.Store.Notices().Dismiss(ctx, list[0].ID, s.Clock.Now())
	if n, _ := s.Store.Notices().Unread(ctx); n != 1 {
		t.Fatalf("unread after dismiss %d", n)
	}
}

func TestDigestOffByDefaultThenOncePerDayAfterNine(t *testing.T) {
	s, fc, toasts := setup(t)
	ctx := context.Background()
	fc.Advance(time.Hour) // 09:30
	s.digestIfDue(ctx)
	if len(*toasts) != 0 {
		t.Fatal("digest is off by default")
	}
	cur := s.Settings(ctx)
	cur.Digest = true
	s.Save(ctx, cur)
	s.digestIfDue(ctx)
	s.digestIfDue(ctx)
	if len(*toasts) != 1 {
		t.Fatalf("want one summary, got %d", len(*toasts))
	}
	fc.Advance(24 * time.Hour)
	s.digestIfDue(ctx)
	if len(*toasts) != 2 {
		t.Fatal("next day gets its own summary")
	}
}

func TestDigestBeforeNineWaits(t *testing.T) {
	s, _, toasts := setup(t) // 08:30
	ctx := context.Background()
	s.Save(ctx, Settings{Digest: true})
	s.digestIfDue(ctx)
	if len(*toasts) != 0 {
		t.Fatal("too early")
	}
}

func TestDigestWording(t *testing.T) {
	loc := time.FixedZone("Taipei", 8*3600)
	at := time.Date(2026, 12, 5, 4, 0, 0, 0, time.UTC)
	title, body := Digest([]store.Post{{ReleaseAt: &at}}, func(store.Post) (string, string) { return "YouTube — Brand A", "Cave tour" }, loc)
	if title != "1 release today" || body != "12:00 YouTube — Brand A: Cave tour" {
		t.Fatalf("%q %q", title, body)
	}
}

func TestWatchTurnsFailureIntoNotice(t *testing.T) {
	s, _, toasts := setup(t)
	ctx := context.Background()
	now := s.Clock.Now()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Store.Brands().Create(ctx, store.Brand{ID: "b", Name: "B", CreatedAt: now}))
	must(s.Store.Accounts().Create(ctx, store.Account{ID: "a", BrandID: "b", Platform: "youtube", Mode: "auto", Status: store.StatusConnected}))
	must(s.Store.Content().Create(ctx, store.ContentItem{ID: "c", Kind: "long", Title: "T", CreatedAt: now, UpdatedAt: now}))
	must(s.Store.Posts().Create(ctx, store.Post{ID: "p", ItemID: "c", AccountID: "a", State: "failed", Error: "quota", CreatedAt: now, UpdatedAt: now}))
	stop := s.Watch()
	defer stop()
	s.Bus.Publish(events.Event{Type: "post.failed", Data: "p"})
	if len(*toasts) != 1 {
		t.Fatalf("toasts %v", *toasts)
	}
	l, _ := s.Store.Notices().List(ctx, 5)
	if len(l) != 1 || l[0].Kind != "upload_failed" || l[0].Path != "/content/c" {
		t.Fatalf("%+v", l)
	}
}
