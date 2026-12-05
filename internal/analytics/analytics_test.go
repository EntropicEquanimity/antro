package analytics

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
)

type fakeAuto struct{ daily []platform.DayStats }

func (fakeAuto) ID() string                          { return "youtube" }
func (fakeAuto) Mode() platform.Mode                 { return platform.Auto }
func (fakeAuto) Capabilities() platform.Capabilities { return platform.Capabilities{Name: "YouTube"} }
func (f fakeAuto) AccountStats(context.Context, platform.Session) (platform.AccountInfo, platform.Snapshot, error) {
	return platform.AccountInfo{}, platform.Snapshot{}, nil
}
func (fakeAuto) PostStats(_ context.Context, _ platform.Session, ids []string) ([]platform.Snapshot, error) {
	var out []platform.Snapshot
	for _, id := range ids {
		out = append(out, platform.Snapshot{RemoteID: id, At: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC),
			Values: map[string]float64{platform.MetricViews: 500, platform.MetricLikes: 40, platform.MetricComments: 3}})
	}
	return out, nil
}
func (f fakeAuto) DailyStats(context.Context, platform.Session, time.Time, time.Time) ([]platform.DayStats, error) {
	return f.daily, nil
}

type fakeManual struct{}

func (fakeManual) ID() string                          { return "x" }
func (fakeManual) Mode() platform.Mode                 { return platform.Manual }
func (fakeManual) Capabilities() platform.Capabilities { return platform.Capabilities{Name: "X"} }

type sess struct{}

func (sess) Session(_ context.Context, id string) (platform.Session, store.Account, error) {
	return platform.Session{AccountID: id}, store.Account{}, nil
}
func (sess) Check(_ context.Context, _ string, err error) error { return err }

func setup(t *testing.T) (*Service, store.Store, *clock.Fake) {
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	clk := clock.NewFake(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	reg := platform.NewRegistry()
	var days []platform.DayStats
	for i := 0; i < 3; i++ {
		days = append(days, platform.DayStats{Day: time.Date(2026, 12, 3+i, 0, 0, 0, 0, time.UTC), Values: map[string]float64{platform.MetricViewsDay: float64(10 * (i + 1)), platform.MetricWatchMinutesDay: 5}})
	}
	reg.Register(fakeAuto{daily: days})
	reg.Register(fakeManual{})
	return New(Options{Store: db, Platforms: reg, Sessions: sess{}, Clock: clk}), db, clk
}

func TestReport(t *testing.T) {
	ctx := context.Background()
	s, db, clk := setup(t)
	now := clk.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Brands().Create(ctx, store.Brand{ID: "b1", Name: "A"}))
	yt := store.Account{ID: "yt", BrandID: "b1", Platform: "youtube", Handle: "@entro", Mode: "auto", Status: store.StatusConnected}
	xa := store.Account{ID: "xa", BrandID: "b1", Platform: "x", Handle: "@e", Mode: "manual", Status: store.StatusConnected}
	must(db.Accounts().Create(ctx, yt))
	must(db.Accounts().Create(ctx, xa))
	must(db.Content().Create(ctx, store.ContentItem{ID: "i1", Kind: "short", Title: "Devlog 1", BrandID: "b1", CreatedAt: now, UpdatedAt: now}))
	pub := now.Add(-48 * time.Hour)
	must(db.Posts().Create(ctx, store.Post{ID: "p1", ItemID: "i1", AccountID: "yt", State: posts.Published, PlatformPostID: "vid1", PublishedAt: &pub, CreatedAt: now, UpdatedAt: now}))
	must(db.Posts().Create(ctx, store.Post{ID: "p2", ItemID: "i1", AccountID: "xa", State: posts.Logged, PublishedAt: &pub, CreatedAt: now, UpdatedAt: now,
		Settings: map[string]any{"manual_stats": map[string]any{"views": 120.0, "likes": 9.0}}}))
	// YouTube followers: 100 before the period, 130 now.
	must(db.Stats().Add(ctx, []store.StatPoint{
		{AccountID: "yt", Metric: platform.MetricFollowers, At: now.AddDate(0, 0, -40), Value: 100},
		{AccountID: "yt", Metric: platform.MetricFollowers, At: now.Add(-time.Hour), Value: 130}}))

	must(s.SyncAccount(ctx, "yt"))
	must(s.SyncAccount(ctx, "xa")) // manual: nothing to read, no error
	if err := s.SetFollowers(ctx, "yt", 5, time.Time{}); err != ErrNotManual {
		t.Fatalf("followers for an API account: %v", err)
	}
	must(s.SetFollowers(ctx, "xa", 50, now.AddDate(0, 0, -10)))
	must(s.SetFollowers(ctx, "xa", 58, time.Time{}))

	r, err := s.Report(ctx, Scope{}, 28)
	must(err)
	if r.Followers != 188 || r.FollowersChange != 30+8 {
		t.Fatalf("followers %v change %v", r.Followers, r.FollowersChange)
	}
	var y, x AccountReport
	for _, a := range r.Accounts {
		if a.AccountID == "yt" {
			y = a
		} else {
			x = a
		}
	}
	if y.ViewsKind != ViewsPeriod || y.Views != 60 || y.WatchMinutes != 15 || len(y.ViewsSeries) != 3 {
		t.Fatalf("youtube: %+v", y)
	}
	if y.Likes != 40 || y.Comments != 3 || y.Posts != 1 {
		t.Fatalf("youtube posts: %+v", y)
	}
	if x.ViewsKind != ViewsToDate || x.Views != 120 || x.Likes != 9 || x.FollowersChange != 8 {
		t.Fatalf("x: %+v", x)
	}
	if len(r.TopPosts) != 2 || r.TopPosts[0].Platform != "youtube" || r.TopPosts[0].Views != 500 || r.TopPosts[0].Title != "Devlog 1" || !r.TopPosts[1].Manual {
		t.Fatalf("top: %+v", r.TopPosts)
	}
	if len(r.Platforms) != 2 || len(r.FollowersSeries) != 28 || len(r.ViewsSeries) != 28 {
		t.Fatalf("platforms %d followers %d views %d", len(r.Platforms), len(r.FollowersSeries), len(r.ViewsSeries))
	}
	// A re-sync replaces the daily numbers instead of doubling them.
	must(s.SyncAccount(ctx, "yt"))
	if r2, _ := s.Report(ctx, Scope{AccountID: "yt"}, 7); r2.Views != 60 || len(r2.Accounts) != 1 {
		t.Fatalf("resync: %+v", r2.Accounts)
	}
	// A short period leaves out posts published before it.
	if r3, _ := s.Report(ctx, Scope{BrandID: "b1"}, 1); len(r3.TopPosts) != 0 {
		t.Fatalf("1-day top posts: %+v", r3.TopPosts)
	}
}
