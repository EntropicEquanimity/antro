package analytics

import (
	"context"
	"sort"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Scope picks accounts: all (zero value), one brand, or one account.
type Scope struct{ BrandID, AccountID string }

// Point is one chart point.
type Point struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// Views kinds: where an account's Views number comes from.
const (
	ViewsPeriod  = "period"        // daily history from the platform, summed over the period
	ViewsToDate  = "posts_to_date" // latest views of the account's posts, all time
	ViewsUnknown = ""
)

// AccountReport is one account's numbers for the period.
type AccountReport struct {
	AccountID       string  `json:"account_id"`
	BrandID         string  `json:"brand_id"`
	Platform        string  `json:"platform"`
	Handle          string  `json:"handle"`
	Manual          bool    `json:"manual"`
	HasFollowers    bool    `json:"has_followers"`
	Followers       float64 `json:"followers"`
	FollowersChange float64 `json:"followers_change"`
	Views           float64 `json:"views"`
	ViewsKind       string  `json:"views_kind"`
	WatchMinutes    float64 `json:"watch_minutes,omitempty"`
	Likes           float64 `json:"likes"`    // on its posts, to date
	Comments        float64 `json:"comments"` // on its posts, to date
	Posts           int     `json:"posts_in_period"`
	FollowersSeries []Point `json:"followers_series"`
	ViewsSeries     []Point `json:"views_series"`
}

// TopPost is one post with its latest numbers.
type TopPost struct {
	PostID      string    `json:"post_id"`
	ItemID      string    `json:"item_id"`
	Title       string    `json:"title"`
	AccountID   string    `json:"account_id"`
	Platform    string    `json:"platform"`
	Handle      string    `json:"handle"`
	PublishedAt time.Time `json:"published_at"`
	Link        string    `json:"link,omitempty"`
	Views       float64   `json:"views"`
	Likes       float64   `json:"likes"`
	Comments    float64   `json:"comments"`
	Manual      bool      `json:"manual"`
}

// PlatformTotal sums the accounts of one platform.
type PlatformTotal struct {
	Platform        string  `json:"platform"`
	Accounts        int     `json:"accounts"`
	Followers       float64 `json:"followers"`
	FollowersChange float64 `json:"followers_change"`
	Views           float64 `json:"views"`
	Likes           float64 `json:"likes"`
	Comments        float64 `json:"comments"`
	Posts           int     `json:"posts_in_period"`
}

// Report is the Analytics page and get_analytics answer.
type Report struct {
	Days            int             `json:"days"`
	From            time.Time       `json:"from"`
	To              time.Time       `json:"to"`
	Followers       float64         `json:"followers"`
	FollowersChange float64         `json:"followers_change"`
	Views           float64         `json:"views"`
	Posts           int             `json:"posts_in_period"`
	Accounts        []AccountReport `json:"accounts"`
	Platforms       []PlatformTotal `json:"platforms"`
	TopPosts        []TopPost       `json:"top_posts"`
	FollowersSeries []Point         `json:"followers_series"` // all accounts together
	ViewsSeries     []Point         `json:"views_series"`     // daily views, accounts that report them
}

// topLimit is how many posts the report lists.
const topLimit = 10

// Report builds the numbers for a scope over the last `days` days (1..365).
func (s *Service) Report(ctx context.Context, sc Scope, days int) (Report, error) {
	if days < 1 {
		days = 28
	}
	if days > 365 {
		days = 365
	}
	now := s.o.Clock.Now()
	today := day(now)
	from := today.AddDate(0, 0, -(days - 1))
	r := Report{Days: days, From: from, To: now, Accounts: []AccountReport{}, Platforms: []PlatformTotal{}, TopPosts: []TopPost{}}

	accts, err := s.o.Store.Accounts().List(ctx)
	if err != nil {
		return r, err
	}
	byPlat := map[string]*PlatformTotal{}
	var allFollowers, allViews [][]Point
	for _, a := range accts {
		if (sc.AccountID != "" && a.ID != sc.AccountID) || (sc.BrandID != "" && a.BrandID != sc.BrandID) {
			continue
		}
		ar := AccountReport{AccountID: a.ID, BrandID: a.BrandID, Platform: a.Platform, Handle: a.Handle, Manual: a.Mode == string(platform.Manual),
			FollowersSeries: []Point{}, ViewsSeries: []Point{}}

		// Followers: last value of each day, plus the value just before the period for the change.
		fpts, err := s.o.Store.Stats().Series(ctx, a.ID, "", platform.MetricFollowers, from.AddDate(-1, 0, 0), now)
		if err != nil {
			return r, err
		}
		if len(fpts) > 0 {
			ar.HasFollowers = true
			ar.Followers = fpts[len(fpts)-1].Value
			var before *store.StatPoint
			for i := range fpts {
				if fpts[i].At.Before(from) {
					before = &fpts[i]
				}
			}
			ar.FollowersSeries = dailyLast(fpts, from, today)
			switch {
			case before != nil:
				ar.FollowersChange = ar.Followers - before.Value
			case len(ar.FollowersSeries) > 0:
				ar.FollowersChange = ar.Followers - ar.FollowersSeries[0].Value
			}
		}

		// Daily views where the platform reports a history.
		vpts, err := s.o.Store.Stats().Series(ctx, a.ID, "", platform.MetricViewsDay, from, now)
		if err != nil {
			return r, err
		}
		for _, p := range vpts {
			ar.Views += p.Value
			ar.ViewsSeries = append(ar.ViewsSeries, Point{At: day(p.At), Value: p.Value})
		}
		if len(vpts) > 0 {
			ar.ViewsKind = ViewsPeriod
			if wpts, err := s.o.Store.Stats().Series(ctx, a.ID, "", platform.MetricWatchMinutesDay, from, now); err == nil {
				for _, p := range wpts {
					ar.WatchMinutes += p.Value
				}
			}
		}

		// Posts and their numbers.
		tops, postViews, err := s.postNumbers(ctx, a, from, &ar)
		if err != nil {
			return r, err
		}
		if ar.ViewsKind == ViewsUnknown && len(tops) > 0 {
			ar.ViewsKind, ar.Views = ViewsToDate, postViews
		}
		r.TopPosts = append(r.TopPosts, tops...)
		r.Accounts = append(r.Accounts, ar)

		pt := byPlat[a.Platform]
		if pt == nil {
			pt = &PlatformTotal{Platform: a.Platform}
			byPlat[a.Platform] = pt
		}
		pt.Accounts++
		pt.Followers += ar.Followers
		pt.FollowersChange += ar.FollowersChange
		pt.Views += ar.Views
		pt.Likes += ar.Likes
		pt.Comments += ar.Comments
		pt.Posts += ar.Posts
		r.Followers += ar.Followers
		r.FollowersChange += ar.FollowersChange
		r.Views += ar.Views
		r.Posts += ar.Posts
		if len(ar.FollowersSeries) > 0 {
			allFollowers = append(allFollowers, ar.FollowersSeries)
		}
		if len(ar.ViewsSeries) > 0 {
			allViews = append(allViews, ar.ViewsSeries)
		}
	}
	for _, pt := range byPlat {
		r.Platforms = append(r.Platforms, *pt)
	}
	sort.Slice(r.Platforms, func(i, j int) bool { return r.Platforms[i].Platform < r.Platforms[j].Platform })
	sort.SliceStable(r.TopPosts, func(i, j int) bool { return r.TopPosts[i].Views > r.TopPosts[j].Views })
	if len(r.TopPosts) > topLimit {
		r.TopPosts = r.TopPosts[:topLimit]
	}
	r.FollowersSeries = sumSeries(allFollowers, from, today, true)
	r.ViewsSeries = sumSeries(allViews, from, today, false)
	return r, nil
}

// postNumbers adds the account's likes, comments and posts-in-period to ar and
// returns its posts published in the period with their numbers, and the views
// of all its posts to date.
func (s *Service) postNumbers(ctx context.Context, a store.Account, from time.Time, ar *AccountReport) ([]TopPost, float64, error) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{AccountID: a.ID, States: []string{posts.Published, posts.Logged}})
	if err != nil {
		return nil, 0, err
	}
	remote, err := s.o.Store.Stats().LatestByRemote(ctx, a.ID)
	if err != nil {
		return nil, 0, err
	}
	var out []TopPost
	var total float64
	for _, p := range list {
		var views, likes, comments float64
		manual := p.State == posts.Logged
		if manual {
			m := posts.ManualStats(p)
			views, likes, comments = m[platform.MetricViews], m[platform.MetricLikes], m[platform.MetricComments]
		} else {
			m := remote[p.PlatformPostID]
			views, likes, comments = m[platform.MetricViews].Value, m[platform.MetricLikes].Value, m[platform.MetricComments].Value
		}
		total += views
		ar.Likes += likes
		ar.Comments += comments
		if p.PublishedAt == nil || p.PublishedAt.Before(from) {
			continue
		}
		ar.Posts++
		title := p.Title
		var itemID string
		if it, err := s.o.Store.Content().Get(ctx, p.ItemID); err == nil {
			itemID = it.ID
			if title == "" {
				title = it.Title
			}
		}
		out = append(out, TopPost{PostID: p.ID, ItemID: itemID, Title: title, AccountID: a.ID, Platform: a.Platform, Handle: a.Handle,
			PublishedAt: *p.PublishedAt, Link: p.Permalink, Views: views, Likes: likes, Comments: comments, Manual: manual})
	}
	return out, total, nil
}

// dailyLast reduces points (oldest first) to the last value of each day from
// `from`, carrying a value forward over days without a new one. Days before
// the first known value are left out.
func dailyLast(pts []store.StatPoint, from, today time.Time) []Point {
	var out []Point
	i, have := 0, false
	var cur float64
	for d := from; !d.After(today); d = d.AddDate(0, 0, 1) {
		end := d.AddDate(0, 0, 1)
		for i < len(pts) && pts[i].At.Before(end) {
			cur, have = pts[i].Value, true
			i++
		}
		if have {
			out = append(out, Point{At: d, Value: cur})
		}
	}
	return out
}

// sumSeries adds series day by day. With backfill, an account that starts
// late counts its first value for the earlier days (so a new account does not
// look like a jump); without it missing days count as zero.
func sumSeries(all [][]Point, from, today time.Time, backfill bool) []Point {
	if len(all) == 0 {
		return []Point{}
	}
	sum := map[time.Time]float64{}
	for _, ser := range all {
		m := map[time.Time]float64{}
		for _, p := range ser {
			m[p.At] = p.Value
		}
		first := ser[0]
		for d := from; !d.After(today); d = d.AddDate(0, 0, 1) {
			if v, ok := m[d]; ok {
				sum[d] += v
			} else if backfill && d.Before(first.At) {
				sum[d] += first.Value
			}
		}
	}
	out := []Point{}
	for d := from; !d.After(today); d = d.AddDate(0, 0, 1) {
		if v, ok := sum[d]; ok {
			out = append(out, Point{At: d, Value: v})
		} else if !backfill {
			out = append(out, Point{At: d, Value: 0})
		}
	}
	return out
}
