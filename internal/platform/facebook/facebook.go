// Package facebook publishes videos, Reels and photo posts to Facebook Pages
// through the Graph API. The Page token comes from the same Meta sign-in as
// Instagram. Scheduling is platform-held (scheduled_publish_time), so the PC
// can be off at release time.
package facebook

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
	"github.com/EntropicEquanimity/antro/internal/quota"
)

// ID is the registry id.
const ID = "facebook"

// CostReel counts one API-published Reel against Facebook's limit of 30 per
// 24 hours per Page. antro counts per calendar day (UTC), which is close but
// not the same as Meta's rolling window.
var CostReel = quota.Cost{Bucket: "reels", Units: 1}

// Buckets returns Facebook's daily allowances.
func Buckets() []quota.Bucket { return []quota.Bucket{{Name: "reels", Limit: 30, Reset: time.UTC}} }

// Scheduling window Facebook accepts for scheduled_publish_time.
const (
	MinLead = 10 * time.Minute
	MaxLead = 180 * 24 * time.Hour // "6 months"
)

// Options configure the module.
type Options struct {
	Core   *meta.Core
	Quota  quota.Spender
	Resume platform.ResumeStore
	Clock  clock.Clock
	// ChunkSize is the size of a Page video upload chunk; default 8 MiB.
	ChunkSize int64
	// PollEvery and PollFor control waiting for a Reel to finish processing.
	PollEvery, PollFor time.Duration
}

// Facebook implements platform.Platform, OAuthConnector, GrantConnector,
// Publisher and StatsSource.
type Facebook struct {
	*meta.Core
	o Options
}

var (
	_ platform.Platform       = (*Facebook)(nil)
	_ platform.GrantConnector = (*Facebook)(nil)
	_ platform.Publisher      = (*Facebook)(nil)
	_ platform.StatsSource    = (*Facebook)(nil)
)

// New returns the module.
func New(o Options) *Facebook {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.ChunkSize <= 0 {
		o.ChunkSize = 8 << 20
	}
	if o.PollEvery <= 0 {
		o.PollEvery = 5 * time.Second
	}
	if o.PollFor <= 0 {
		o.PollFor = 10 * time.Minute
	}
	return &Facebook{Core: o.Core, o: o}
}

func (*Facebook) ID() string          { return ID }
func (*Facebook) Mode() platform.Mode { return platform.Auto }

// Capabilities implements platform.Platform.
func (*Facebook) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		Name: "Facebook Page",
		Formats: map[platform.Format]string{
			platform.Long: "Page video", platform.Short: "Page Reel", platform.Carousel: "Photo post",
		},
		Hold:          platform.HoldPlatform,
		CancelDeletes: true,
		CaptionLimit:  63000,
		TitleLimit:    255,
	}
}

func (f *Facebook) scheduled(p platform.Post) bool {
	return p.ReleaseAt != nil && p.ReleaseAt.After(f.o.Clock.Now().Add(time.Minute))
}

// Validate implements platform.Publisher.
func (f *Facebook) Validate(_ context.Context, p platform.Post) []platform.Problem {
	var ps []platform.Problem
	bad := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg, Blocking: true}) }
	warn := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg}) }
	if n := utf8.RuneCountInString(p.Title); n > 255 {
		bad("title", "Title is longer than 255 characters.")
	}
	if f.scheduled(p) {
		lead := p.ReleaseAt.Sub(f.o.Clock.Now())
		switch {
		case lead < MinLead:
			bad("release_at", "Facebook needs a scheduled post at least 10 minutes ahead. Pick a later time, or clear it to post on Confirm.")
		case lead > MaxLead:
			bad("release_at", "Facebook can schedule at most 6 months ahead.")
		}
	}
	switch p.Format {
	case platform.Long, platform.Short:
		m := p.Main
		if m.Path == "" {
			m.Path, m.Video = p.MediaPath, true
		}
		if fileProblem(bad, "media", m.Path) && !m.Video {
			bad("media", "A video post needs a video file.")
		}
		if p.Format == platform.Short {
			if m.DurationMS > 0 && m.DurationMS < 3000 {
				bad("media", "Reels must be at least 3 seconds long.")
			}
			if m.DurationMS > 90*1000 {
				warn("media", "Facebook Reels are documented as 3 to 90 seconds; a longer video may be refused.")
			}
			if m.Width > 0 && m.Height > 0 && m.Width >= m.Height {
				warn("media", "This video isn't vertical (9:16); Facebook may refuse it as a Reel.")
			}
		}
	case platform.Carousel:
		slides := p.Slides
		if len(slides) == 0 && p.Main.Path != "" {
			slides = []platform.MediaFile{p.Main}
		}
		if len(slides) == 0 {
			bad("media", "Add at least one image.")
		}
		if len(slides) > 10 {
			bad("media", "A Facebook photo post holds up to 10 photos here.")
		}
		for n, s := range slides {
			field := fmt.Sprintf("slide %d", n+1)
			fileProblem(bad, field, s.Path)
			if s.Video {
				bad(field, "Facebook photo posts take images only. Use a video post instead.")
			}
		}
	default:
		bad("format", "Facebook Pages take videos, Reels and photo posts.")
	}
	return ps
}

// fileProblem reports a missing or empty file; it returns true when the file is usable.
func fileProblem(bad func(string, string), field, path string) bool {
	if path == "" {
		bad(field, "File is missing.")
		return false
	}
	fi, err := os.Stat(path)
	switch {
	case err != nil:
		bad(field, "File not found: "+path)
	case fi.Size() == 0:
		bad(field, "File is empty: "+path)
	default:
		return true
	}
	return false
}

func (f *Facebook) spend(ctx context.Context, c quota.Cost) error {
	if f.o.Quota == nil {
		return nil
	}
	return f.o.Quota.Spend(ctx, ID, c)
}

// ---- stats

// AccountStats implements platform.StatsSource.
func (f *Facebook) AccountStats(ctx context.Context, s platform.Session) (platform.AccountInfo, platform.Snapshot, error) {
	var r struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Username  string `json:"username"`
		Followers int    `json:"followers_count"`
		Fans      int    `json:"fan_count"`
		Picture   struct {
			Data struct {
				URL string `json:"url"`
			} `json:"data"`
		} `json:"picture"`
	}
	q := url.Values{"fields": {"id,name,username,followers_count,fan_count,picture{url}"}}
	if err := f.Graph.Get(ctx, s.Client, s.PlatformAccountID, q, &r); err != nil {
		return platform.AccountInfo{}, platform.Snapshot{}, err
	}
	h := r.Name
	if r.Username != "" {
		h = "@" + r.Username
	}
	n := r.Followers
	if n == 0 {
		n = r.Fans
	}
	info := platform.AccountInfo{PlatformAccountID: s.PlatformAccountID, Handle: h, DisplayName: r.Name, AvatarURL: r.Picture.Data.URL}
	return info, platform.Snapshot{At: f.o.Clock.Now(), Values: map[string]float64{platform.MetricFollowers: float64(n)}}, nil
}

// PostStats implements platform.StatsSource: reactions, comments and shares
// of a post or video, plus views for videos.
func (f *Facebook) PostStats(ctx context.Context, s platform.Session, ids []string) ([]platform.Snapshot, error) {
	var out []platform.Snapshot
	for _, id := range ids {
		var r struct {
			Reactions struct {
				Summary struct {
					Total int `json:"total_count"`
				} `json:"summary"`
			} `json:"reactions"`
			Comments struct {
				Summary struct {
					Total int `json:"total_count"`
				} `json:"summary"`
			} `json:"comments"`
		}
		q := url.Values{"fields": {"reactions.summary(true).limit(0),comments.summary(true).limit(0)"}}
		if err := f.Graph.Get(ctx, s.Client, id, q, &r); err != nil {
			return out, err
		}
		v := map[string]float64{platform.MetricLikes: float64(r.Reactions.Summary.Total), platform.MetricComments: float64(r.Comments.Summary.Total)}
		var ins struct {
			Data []struct {
				Name   string `json:"name"`
				Values []struct {
					Value float64 `json:"value"`
				} `json:"values"`
			} `json:"data"`
		}
		// Only videos have this; for a photo post the call fails and that is fine.
		if err := f.Graph.Get(ctx, s.Client, id+"/video_insights", url.Values{"metric": {"total_video_views"}}, &ins); err == nil {
			for _, d := range ins.Data {
				if d.Name == "total_video_views" && len(d.Values) > 0 {
					v[platform.MetricViews] = d.Values[0].Value
				}
			}
		}
		out = append(out, platform.Snapshot{RemoteID: id, At: f.o.Clock.Now(), Values: v})
	}
	return out, nil
}

func trimPermalink(p string) string {
	if p == "" || strings.HasPrefix(p, "http") {
		return p
	}
	return "https://www.facebook.com" + p
}
