// Package instagram publishes Reels, carousels and single images to Instagram
// professional accounts through the Instagram Graph API with Facebook Login.
//
// Instagram has no scheduled publish time, so this is an app-held platform
// (platform.AppPublisher): Upload creates and uploads the media container
// shortly before the release time, and Publish makes the single media_publish
// call on time. Images must be reachable at a public URL, so they are placed
// briefly on the linked Facebook Page as unpublished photos (docs/SPEC.md Q4).
package instagram

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
)

// ID is the registry id.
const ID = "instagram"

// Options configure the module.
type Options struct {
	Core   *meta.Core
	Resume platform.ResumeStore
	Clock  clock.Clock
	// PollEvery and PollFor control how often and how long to wait for
	// Instagram to finish processing a container. Defaults 5 s and 20 min.
	PollEvery, PollFor time.Duration
}

// Instagram implements platform.Platform, OAuthConnector, GrantConnector,
// AppPublisher and StatsSource. The sign-in comes from the embedded meta.Core.
type Instagram struct {
	*meta.Core
	o Options
}

var (
	_ platform.Platform       = (*Instagram)(nil)
	_ platform.GrantConnector = (*Instagram)(nil)
	_ platform.AppPublisher   = (*Instagram)(nil)
	_ platform.StatsSource    = (*Instagram)(nil)
)

// New returns the module.
func New(o Options) *Instagram {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.PollEvery <= 0 {
		o.PollEvery = 5 * time.Second
	}
	if o.PollFor <= 0 {
		o.PollFor = 20 * time.Minute
	}
	return &Instagram{Core: o.Core, o: o}
}

func (*Instagram) ID() string          { return ID }
func (*Instagram) Mode() platform.Mode { return platform.Auto }

// PrepareLead implements platform.AppPublisher (docs/SPEC.md §7.2): containers
// are created about 30 minutes before release and expire after 24 hours.
func (*Instagram) PrepareLead() time.Duration { return 30 * time.Minute }

// Capabilities implements platform.Platform.
func (*Instagram) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		Name: "Instagram",
		Formats: map[platform.Format]string{
			platform.Long:     "Video (posted as a Reel)",
			platform.Short:    "Reel",
			platform.Carousel: "Carousel or image post",
		},
		Hold:         platform.HoldApp,
		CaptionLimit: 2200,
		Fields: []platform.FieldSpec{
			{Key: "share_to_feed", Label: "Also show the Reel in the feed", Kind: "bool", Default: true},
			{Key: "cover_offset_ms", Label: "Cover frame (milliseconds into the video)", Kind: "text", Help: "Optional. Instagram picks a frame if empty."},
			{Key: "collaborators", Label: "Collaborators (usernames, comma separated)", Kind: "text", Help: "Optional. Up to 3 accounts get an invite to co-author the Reel."},
			{Key: "location_id", Label: "Location (Facebook Page ID)", Kind: "text", Help: "Optional."},
			{Key: "is_ai_generated", Label: "Label as made with AI", Kind: "bool", Default: false},
		},
	}
}

var (
	hashtagRE = regexp.MustCompile(`#[\p{L}\p{N}_]+`)
	mentionRE = regexp.MustCompile(`@[A-Za-z0-9._]+`)
)

// Validate implements platform.Publisher.
func (i *Instagram) Validate(_ context.Context, p platform.Post) []platform.Problem {
	var ps []platform.Problem
	bad := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg, Blocking: true}) }
	warn := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg}) }
	if n := utf8.RuneCountInString(p.Description); n > 2200 {
		bad("caption", fmt.Sprintf("Caption is %d characters; Instagram allows 2,200.", n))
	}
	if n := len(hashtagRE.FindAllString(p.Description, -1)); n > 30 {
		bad("caption", fmt.Sprintf("Caption has %d hashtags; Instagram allows 30.", n))
	}
	if n := len(mentionRE.FindAllString(p.Description, -1)); n > 20 {
		bad("caption", fmt.Sprintf("Caption has %d @mentions; Instagram allows 20.", n))
	}
	switch p.Format {
	case platform.Long, platform.Short:
		m := p.Main
		if m.Path == "" {
			m.Path = p.MediaPath
			m.Video = true
		}
		checkFile(bad, "media", m.Path)
		if m.Path != "" && !m.Video {
			bad("media", "A Reel needs a video file.")
		}
		if m.DurationMS > 0 && (m.DurationMS < 3000 || m.DurationMS > 15*60*1000) {
			bad("media", "Reels must be between 3 seconds and 15 minutes long.")
		}
		if p.Format == platform.Short && m.Width > 0 && m.Height > 0 && m.Width*16 > m.Height*9*105/100 {
			warn("media", "This video isn't vertical (9:16); Instagram will crop or letterbox it in the Reels view.")
		}
		if p.Format == platform.Long {
			warn("media", "Instagram publishes every video as a Reel, so a 16:9 video is shown letterboxed.")
		}
		if m.Bytes > 1<<30 {
			bad("media", "The video is larger than 1 GB.")
		}
	case platform.Carousel:
		slides := slidesOf(p)
		switch {
		case len(slides) == 0:
			bad("media", "Add at least one image or video.")
		case len(slides) > 10:
			bad("media", "An Instagram carousel holds up to 10 items.")
		}
		for n, s := range slides {
			field := fmt.Sprintf("slide %d", n+1)
			checkFile(bad, field, s.Path)
			if !s.Video && !isJPEG(s.Path) {
				bad(field, "Instagram only accepts JPEG images. Export this slide as .jpg.")
			}
		}
	default:
		bad("format", "Instagram takes Reels, videos and carousels.")
	}
	if v, ok := p.Fields["cover_offset_ms"]; ok && fmt.Sprint(v) != "" {
		if _, err := atoi(fmt.Sprint(v)); err != nil {
			bad("cover_offset_ms", "Cover frame must be a number of milliseconds.")
		}
	}
	if c := collaborators(p); len(c) > 3 {
		bad("collaborators", "Instagram allows up to 3 collaborators.")
	}
	return ps
}

func slidesOf(p platform.Post) []platform.MediaFile {
	if len(p.Slides) > 0 {
		return p.Slides
	}
	if p.Main.Path != "" {
		return []platform.MediaFile{p.Main}
	}
	return nil
}

func checkFile(bad func(string, string), field, path string) {
	if path == "" {
		bad(field, "File is missing.")
		return
	}
	if fi, err := os.Stat(path); err != nil {
		bad(field, "File not found: "+path)
	} else if fi.Size() == 0 {
		bad(field, "File is empty: "+path)
	}
}

func isJPEG(path string) bool {
	l := strings.ToLower(path)
	return strings.HasSuffix(l, ".jpg") || strings.HasSuffix(l, ".jpeg")
}

func atoi(s string) (int, error) {
	var n int
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

func collaborators(p platform.Post) []string {
	var out []string
	for _, c := range strings.Split(fmt.Sprint(p.Fields["collaborators"]), ",") {
		if c = strings.TrimPrefix(strings.TrimSpace(c), "@"); c != "" && c != "<nil>" {
			out = append(out, c)
		}
	}
	return out
}

// ---- stats

type accountFields struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	Picture  string `json:"profile_picture_url"`
	Media    int    `json:"media_count"`
	Follows  int    `json:"followers_count"`
}

// AccountStats implements platform.StatsSource.
func (i *Instagram) AccountStats(ctx context.Context, s platform.Session) (platform.AccountInfo, platform.Snapshot, error) {
	var f accountFields
	q := url.Values{"fields": {"username,name,profile_picture_url,media_count,followers_count"}}
	if err := i.Graph.Get(ctx, s.Client, s.PlatformAccountID, q, &f); err != nil {
		return platform.AccountInfo{}, platform.Snapshot{}, err
	}
	name := f.Name
	if name == "" {
		name = f.Username
	}
	info := platform.AccountInfo{PlatformAccountID: s.PlatformAccountID, Handle: "@" + f.Username, DisplayName: name, AvatarURL: f.Picture}
	return info, platform.Snapshot{At: i.o.Clock.Now(), Values: map[string]float64{
		platform.MetricFollowers: float64(f.Follows), platform.MetricPosts: float64(f.Media)}}, nil
}

// PostStats implements platform.StatsSource: likes and comments from the
// media, views from insights when Instagram offers them for that media.
func (i *Instagram) PostStats(ctx context.Context, s platform.Session, ids []string) ([]platform.Snapshot, error) {
	var out []platform.Snapshot
	for _, id := range ids {
		var m struct {
			Likes    int `json:"like_count"`
			Comments int `json:"comments_count"`
		}
		if err := i.Graph.Get(ctx, s.Client, id, url.Values{"fields": {"like_count,comments_count"}}, &m); err != nil {
			return out, err
		}
		v := map[string]float64{platform.MetricLikes: float64(m.Likes), platform.MetricComments: float64(m.Comments)}
		var ins struct {
			Data []struct {
				Name   string `json:"name"`
				Values []struct {
					Value float64 `json:"value"`
				} `json:"values"`
			} `json:"data"`
		}
		// Insights are not offered for every media type; their absence is not an error.
		if err := i.Graph.Get(ctx, s.Client, id+"/insights", url.Values{"metric": {"views"}}, &ins); err == nil {
			for _, d := range ins.Data {
				if d.Name == "views" && len(d.Values) > 0 {
					v[platform.MetricViews] = d.Values[0].Value
				}
			}
		} else if errors.Is(err, platform.ErrReauth) {
			return out, err
		}
		out = append(out, platform.Snapshot{RemoteID: id, At: i.o.Clock.Now(), Values: v})
	}
	return out, nil
}
