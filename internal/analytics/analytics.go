// Package analytics reads stats from the platforms, stores them over time and
// answers "how are we doing" for one account, a brand or everything.
//
// Sources, per platform:
//   - YouTube, Instagram, Facebook: the platform's API (account numbers every
//     6 hours in accounts.Service, post numbers and YouTube daily history here).
//   - X, TikTok: numbers the person types in (followers on the account, views
//     and likes on each post when marking it posted or changing it later).
package analytics

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Options configure the service.
type Options struct {
	Store     store.Store
	Platforms *platform.Registry
	Sessions  interface {
		Session(ctx context.Context, accountID string) (platform.Session, store.Account, error)
		Check(ctx context.Context, accountID string, err error) error
	}
	Clock clock.Clock
	Log   *slog.Logger
}

// Service collects and reports analytics.
type Service struct{ o Options }

// New returns the service.
func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Service{o: o}
}

// historyDays is how far back the first daily sync reaches; later syncs
// refresh the last 14 days because platforms correct recent numbers.
const (
	historyDays = 90
	refreshDays = 14
)

// SyncAccount reads post numbers (and daily history where the platform has it)
// for one connected account.
func (s *Service) SyncAccount(ctx context.Context, accountID string) error {
	a, err := s.o.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return err
	}
	if a.Mode == string(platform.Manual) || a.Status != store.StatusConnected {
		return nil
	}
	p, ok := s.o.Platforms.Get(a.Platform)
	if !ok {
		return nil
	}
	sess, _, err := s.o.Sessions.Session(ctx, accountID)
	if err != nil {
		return err
	}
	now := s.o.Clock.Now()
	if src, ok := p.(platform.StatsSource); ok {
		if err := s.syncPosts(ctx, a, src, sess); err != nil {
			return s.o.Sessions.Check(ctx, accountID, err)
		}
	}
	if d, ok := p.(platform.DailyReporter); ok {
		from := day(now).AddDate(0, 0, -refreshDays)
		if has, _ := s.o.Store.Stats().Series(ctx, accountID, "", platform.MetricViewsDay, day(now).AddDate(0, 0, -historyDays), from); len(has) == 0 {
			from = day(now).AddDate(0, 0, -historyDays)
		}
		days, err := d.DailyStats(ctx, sess, from, day(now))
		if err != nil {
			return s.o.Sessions.Check(ctx, accountID, err)
		}
		for _, m := range []string{platform.MetricViewsDay, platform.MetricWatchMinutesDay} {
			var pts []store.StatPoint
			for _, ds := range days {
				if v, ok := ds.Values[m]; ok {
					pts = append(pts, store.StatPoint{AccountID: accountID, Metric: m, At: ds.Day, Value: v})
				}
			}
			if err := s.o.Store.Stats().Replace(ctx, accountID, m, from, day(now).Add(24*time.Hour-time.Nanosecond), pts); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) syncPosts(ctx context.Context, a store.Account, src platform.StatsSource, sess platform.Session) error {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{AccountID: a.ID, States: []string{posts.Published}})
	if err != nil {
		return err
	}
	var ids []string
	for _, p := range list {
		if p.PlatformPostID != "" {
			ids = append(ids, p.PlatformPostID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	snaps, err := src.PostStats(ctx, sess, ids)
	var pts []store.StatPoint
	for _, sn := range snaps {
		for m, v := range sn.Values {
			pts = append(pts, store.StatPoint{AccountID: a.ID, RemoteID: sn.RemoteID, Metric: m, At: sn.At, Value: v})
		}
	}
	if len(pts) > 0 {
		if e := s.o.Store.Stats().Add(ctx, pts); e != nil {
			return e
		}
	}
	return err
}

// SyncAll syncs every connected account's analytics, logging failures.
func (s *Service) SyncAll(ctx context.Context) {
	list, err := s.o.Store.Accounts().List(ctx)
	if err != nil {
		s.o.Log.Warn("analytics sync", "err", err)
		return
	}
	for _, a := range list {
		if err := s.SyncAccount(ctx, a.ID); err != nil {
			s.o.Log.Warn("analytics sync", "account", a.ID, "err", err)
		}
	}
}

// RunSync syncs every interval until ctx ends; the first run is a minute
// after start, after the account sync.
func (s *Service) RunSync(ctx context.Context, interval time.Duration) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.SyncAll(ctx)
			t.Reset(interval)
		}
	}
}

// SetFollowers records a follower count the person typed for a manual account.
func (s *Service) SetFollowers(ctx context.Context, accountID string, n float64, at time.Time) error {
	a, err := s.o.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return err
	}
	if a.Mode != string(platform.Manual) {
		return ErrNotManual
	}
	if n < 0 {
		return ErrNegative
	}
	if at.IsZero() {
		at = s.o.Clock.Now()
	}
	return s.o.Store.Stats().Add(ctx, []store.StatPoint{{AccountID: accountID, Metric: platform.MetricFollowers, At: at, Value: n}})
}

func day(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Errors shown to the person.
var (
	ErrNotManual = errors.New("followers are typed in only for X and TikTok accounts; the others are read from the platform")
	ErrNegative  = errors.New("a follower count cannot be negative")
)
