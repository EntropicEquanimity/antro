// Package youtube publishes to YouTube channels through the YouTube Data API v3.
//
// It knows nothing about antro's database or HTTP server: it is given an
// authorised Session per channel, a quota Spender and a ResumeStore, and talks
// plain REST so tests can point it at a fake server.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/quota"
	"golang.org/x/oauth2"
)

// ID is the registry id.
const ID = "youtube"

// AppSecretName is where the Google OAuth client JSON is kept (sealed).
const AppSecretName = "google-oauth-client"

// Scopes requested at sign-in. force-ssl allows editing scheduled videos;
// yt-analytics.readonly is asked now so analytics (M5) needs no new sign-in.
var Scopes = []string{
	"https://www.googleapis.com/auth/youtube.upload",
	"https://www.googleapis.com/auth/youtube.readonly",
	"https://www.googleapis.com/auth/youtube.force-ssl",
	"https://www.googleapis.com/auth/yt-analytics.readonly",
}

// Quota as published at developers.google.com/youtube/v3/determine_quota_cost
// (checked 2026-12-04): uploads and searches have their own 100-a-day buckets,
// everything else shares 10,000 units. Days reset at midnight Pacific.
var (
	CostInsert    = quota.Cost{Bucket: "videos.insert", Units: 1}
	CostList      = quota.Cost{Bucket: "default", Units: 1}
	CostUpdate    = quota.Cost{Bucket: "default", Units: 50}
	CostThumbnail = quota.Cost{Bucket: "default", Units: 50}
)

// Buckets returns the daily allowances for a fresh Google Cloud project.
func Buckets() []quota.Bucket {
	pt, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		pt = time.FixedZone("PT", -8*3600)
	}
	return []quota.Bucket{
		{Name: "default", Limit: 10000, Reset: pt},
		{Name: "videos.insert", Limit: 100, Reset: pt},
		{Name: "search.list", Limit: 100, Reset: pt},
	}
}

// Options configure the module.
type Options struct {
	// AppConfig returns the Google OAuth client JSON (as downloaded from Google
	// Cloud), or platform.ErrNotConfigured.
	AppConfig func(ctx context.Context) ([]byte, error)
	Quota     quota.Spender
	Resume    platform.ResumeStore
	Clock     clock.Clock
	ChunkSize int64 // upload chunk; multiple of 256 KiB. Default 8 MiB.
	// Base URLs, overridable in tests.
	APIBase string // https://www.googleapis.com/youtube/v3
	// AnalyticsBase is the YouTube Analytics API; it has its own quota, so
	// reports are not counted against the Data API units.
	AnalyticsBase string        // https://youtubeanalytics.googleapis.com/v2
	UploadBase    string        // https://www.googleapis.com/upload/youtube/v3
	Retry         time.Duration // first retry delay; default 2s
}

// YouTube implements platform.Platform, OAuthConnector, Publisher and StatsSource.
type YouTube struct{ o Options }

var (
	_ platform.Platform       = (*YouTube)(nil)
	_ platform.OAuthConnector = (*YouTube)(nil)
	_ platform.Publisher      = (*YouTube)(nil)
	_ platform.StatsSource    = (*YouTube)(nil)
)

// New returns the module.
func New(o Options) *YouTube {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.ChunkSize <= 0 {
		o.ChunkSize = 8 << 20
	}
	if o.AnalyticsBase == "" {
		o.AnalyticsBase = "https://youtubeanalytics.googleapis.com/v2"
	}
	if o.APIBase == "" {
		o.APIBase = "https://www.googleapis.com/youtube/v3"
	}
	if o.UploadBase == "" {
		o.UploadBase = "https://www.googleapis.com/upload/youtube/v3"
	}
	if o.Retry <= 0 {
		o.Retry = 2 * time.Second
	}
	return &YouTube{o: o}
}

func (*YouTube) ID() string          { return ID }
func (*YouTube) Mode() platform.Mode { return platform.Auto }
func (*YouTube) Provider() string    { return "google" }

// Capabilities implements platform.Platform.
func (*YouTube) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		Name:         "YouTube",
		Formats:      map[platform.Format]string{platform.Long: "Video", platform.Short: "Short"},
		Hold:         platform.HoldPlatform,
		CaptionLimit: 5000,
		TitleLimit:   100,
		Fields: []platform.FieldSpec{
			{Key: "privacy", Label: "Visibility", Kind: "choice", Choices: []string{"public", "unlisted", "private"}, Default: "public",
				Help: "Visibility once released. A scheduled video stays private until its release time, then goes public."},
			{Key: "made_for_kids", Label: "Made for kids", Kind: "bool", Required: true, Default: false},
			{Key: "synthetic_media", Label: "Contains altered or synthetic content", Kind: "bool", Default: false},
			{Key: "category_id", Label: "Category", Kind: "choice", Choices: []string{"20", "22", "24", "27", "28"}, Default: "20",
				Labels: []string{"Gaming", "People & Blogs", "Entertainment", "Education", "Science & Technology"}},
			{Key: "notify_subscribers", Label: "Notify subscribers", Kind: "bool", Default: true},
			{Key: "shorts_hashtag", Label: "Add #Shorts to the description", Kind: "bool", Default: false},
			{Key: "default_language", Label: "Language", Kind: "text", Default: "en"},
		},
	}
}

// ---- OAuth

type clientFile struct {
	Installed *clientCfg `json:"installed"`
	Web       *clientCfg `json:"web"`
}

type clientCfg struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AuthURI      string `json:"auth_uri"`
	TokenURI     string `json:"token_uri"`
}

// ParseClientJSON checks a Google OAuth client file and returns its config.
func ParseClientJSON(b []byte) (*oauth2.Config, error) {
	var f clientFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("not a Google OAuth client file: %w", err)
	}
	c := f.Installed
	if c == nil {
		if f.Web != nil {
			return nil, errors.New(`this is a "Web application" client; create a "Desktop app" client instead`)
		}
		return nil, errors.New(`no "installed" section; download the JSON of a "Desktop app" OAuth client`)
	}
	if c.ClientID == "" {
		return nil, errors.New("client_id is missing")
	}
	if c.AuthURI == "" {
		c.AuthURI = "https://accounts.google.com/o/oauth2/auth"
	}
	if c.TokenURI == "" {
		c.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return &oauth2.Config{
		ClientID:     c.ClientID,
		ClientSecret: c.ClientSecret,
		Endpoint:     oauth2.Endpoint{AuthURL: c.AuthURI, TokenURL: c.TokenURI, AuthStyle: oauth2.AuthStyleInParams},
		Scopes:       Scopes,
	}, nil
}

// OAuthConfig implements platform.OAuthConnector.
func (y *YouTube) OAuthConfig(ctx context.Context) (*oauth2.Config, error) {
	if y.o.AppConfig == nil {
		return nil, platform.ErrNotConfigured
	}
	b, err := y.o.AppConfig(ctx)
	if err != nil {
		return nil, err
	}
	return ParseClientJSON(b)
}

// AuthOptions asks for a refresh token every time, so reconnecting always works.
func (*YouTube) AuthOptions() []oauth2.AuthCodeOption {
	return []oauth2.AuthCodeOption{oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent select_account")}
}

// Discover implements platform.OAuthConnector: the channel the sign-in chose.
func (y *YouTube) Discover(ctx context.Context, c *http.Client) ([]platform.AccountInfo, error) {
	info, _, _, err := y.channel(ctx, c)
	if err != nil {
		return nil, err
	}
	return []platform.AccountInfo{info}, nil
}

// ---- stats

type channelList struct {
	Items []struct {
		ID      string `json:"id"`
		Snippet struct {
			Title      string `json:"title"`
			CustomURL  string `json:"customUrl"`
			Thumbnails map[string]struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
		} `json:"snippet"`
		Statistics struct {
			ViewCount       string `json:"viewCount"`
			SubscriberCount string `json:"subscriberCount"`
			VideoCount      string `json:"videoCount"`
		} `json:"statistics"`
		ContentDetails struct {
			RelatedPlaylists struct {
				Uploads string `json:"uploads"`
			} `json:"relatedPlaylists"`
		} `json:"contentDetails"`
	} `json:"items"`
}

// channel returns the signed-in channel, its totals and the id of its uploads
// playlist.
func (y *YouTube) channel(ctx context.Context, c *http.Client) (platform.AccountInfo, platform.Snapshot, string, error) {
	var out channelList
	if err := y.get(ctx, c, "/channels?part=snippet,statistics,contentDetails&mine=true", &out); err != nil {
		return platform.AccountInfo{}, platform.Snapshot{}, "", err
	}
	if len(out.Items) == 0 {
		return platform.AccountInfo{}, platform.Snapshot{}, "", errors.New("the account you signed in with has no YouTube channel of its own. If your channel is a Brand Account, pick the channel (not your personal account) in Google's chooser; a Personal-mode Google app can't do that, so use an External app with you as a test user")
	}
	ch := out.Items[0]
	avatar := ""
	for _, k := range []string{"medium", "default", "high"} {
		if t, ok := ch.Snippet.Thumbnails[k]; ok {
			avatar = t.URL
			break
		}
	}
	info := platform.AccountInfo{PlatformAccountID: ch.ID, Handle: ch.Snippet.CustomURL, DisplayName: ch.Snippet.Title, AvatarURL: avatar}
	snap := platform.Snapshot{At: y.o.Clock.Now(), Values: map[string]float64{
		platform.MetricFollowers: num(ch.Statistics.SubscriberCount),
		platform.MetricViews:     num(ch.Statistics.ViewCount),
		platform.MetricPosts:     num(ch.Statistics.VideoCount),
	}}
	return info, snap, ch.ContentDetails.RelatedPlaylists.Uploads, nil
}

// AccountStats implements platform.StatsSource. YouTube updates a channel's
// video and view totals long after a video goes public, so the public uploads
// are counted too and the larger number wins.
func (y *YouTube) AccountStats(ctx context.Context, s platform.Session) (platform.AccountInfo, platform.Snapshot, error) {
	info, snap, uploads, err := y.channel(ctx, s.Client)
	if err != nil {
		return info, snap, err
	}
	if videos, views, ok := y.countUploads(ctx, s, uploads); ok {
		snap.Values[platform.MetricPosts] = max(snap.Values[platform.MetricPosts], videos)
		snap.Values[platform.MetricViews] = max(snap.Values[platform.MetricViews], views)
	}
	return info, snap, nil
}

// maxUploadPages bounds the quota spent counting uploads: 4 pages of 50.
const maxUploadPages = 4

// countUploads counts the public videos in the uploads playlist and sums their
// views. ok is false when the count would be partial: a call failed, or the
// channel has more uploads than are read.
func (y *YouTube) countUploads(ctx context.Context, s platform.Session, playlist string) (videos, views float64, ok bool) {
	if playlist == "" {
		return 0, 0, false
	}
	var ids []string
	token := ""
	for page := 0; page == 0 || token != ""; page++ {
		if page == maxUploadPages {
			return 0, 0, false
		}
		var res struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				Status struct {
					PrivacyStatus string `json:"privacyStatus"`
				} `json:"status"`
				ContentDetails struct {
					VideoID string `json:"videoId"`
				} `json:"contentDetails"`
			} `json:"items"`
		}
		q := url.Values{"part": {"status,contentDetails"}, "maxResults": {"50"}, "playlistId": {playlist}}
		if token != "" {
			q.Set("pageToken", token)
		}
		if err := y.get(ctx, s.Client, "/playlistItems?"+q.Encode(), &res); err != nil {
			return 0, 0, false
		}
		// mine=true also lists private and scheduled videos: those don't count.
		for _, it := range res.Items {
			if it.Status.PrivacyStatus == "public" {
				ids = append(ids, it.ContentDetails.VideoID)
			}
		}
		token = res.NextPageToken
	}
	stats, err := y.PostStats(ctx, s, ids)
	if err != nil {
		return 0, 0, false
	}
	for _, v := range stats {
		views += v.Values[platform.MetricViews]
	}
	return float64(len(ids)), views, true
}

// PostStats implements platform.StatsSource, 50 videos per call.
func (y *YouTube) PostStats(ctx context.Context, s platform.Session, ids []string) ([]platform.Snapshot, error) {
	var out []platform.Snapshot
	for start := 0; start < len(ids); start += 50 {
		end := min(start+50, len(ids))
		var res struct {
			Items []struct {
				ID         string `json:"id"`
				Statistics struct {
					ViewCount    string `json:"viewCount"`
					LikeCount    string `json:"likeCount"`
					CommentCount string `json:"commentCount"`
				} `json:"statistics"`
			} `json:"items"`
		}
		if err := y.get(ctx, s.Client, "/videos?part=statistics&id="+strings.Join(ids[start:end], ","), &res); err != nil {
			return out, err
		}
		now := y.o.Clock.Now()
		for _, v := range res.Items {
			out = append(out, platform.Snapshot{RemoteID: v.ID, At: now, Values: map[string]float64{
				platform.MetricViews: num(v.Statistics.ViewCount), platform.MetricLikes: num(v.Statistics.LikeCount), platform.MetricComments: num(v.Statistics.CommentCount),
			}})
		}
	}
	return out, nil
}

// DailyStats implements platform.DailyReporter with the YouTube Analytics
// API: views and minutes watched per day for the signed-in channel.
func (y *YouTube) DailyStats(ctx context.Context, s platform.Session, from, to time.Time) ([]platform.DayStats, error) {
	q := url.Values{"ids": {"channel==MINE"}, "startDate": {from.UTC().Format("2006-01-02")}, "endDate": {to.UTC().Format("2006-01-02")},
		"metrics": {"views,estimatedMinutesWatched"}, "dimensions": {"day"}, "sort": {"day"}}
	req, err := http.NewRequestWithContext(ctx, "GET", y.o.AnalyticsBase+"/reports?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Rows [][]json.RawMessage `json:"rows"`
	}
	if err := do(s.Client, req, &res); err != nil {
		return nil, err
	}
	var out []platform.DayStats
	for _, r := range res.Rows {
		if len(r) < 3 {
			continue
		}
		var day string
		var views, mins float64
		if json.Unmarshal(r[0], &day) != nil || json.Unmarshal(r[1], &views) != nil || json.Unmarshal(r[2], &mins) != nil {
			continue
		}
		d, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		out = append(out, platform.DayStats{Day: d, Values: map[string]float64{platform.MetricViewsDay: views, platform.MetricWatchMinutesDay: mins}})
	}
	return out, nil
}

// ---- HTTP helpers

func (y *YouTube) spend(ctx context.Context, c quota.Cost) error {
	if y.o.Quota == nil {
		return nil
	}
	return y.o.Quota.Spend(ctx, ID, c)
}

func (y *YouTube) get(ctx context.Context, c *http.Client, path string, out any) error {
	if err := y.spend(ctx, CostList); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", y.o.APIBase+path, nil)
	if err != nil {
		return err
	}
	return do(c, req, out)
}

func (y *YouTube) sendJSON(ctx context.Context, c *http.Client, method, url string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	return do(c, req, out)
}

func do(c *http.Client, req *http.Request, out any) error {
	resp, err := c.Do(req)
	if err != nil {
		return wrapTransport(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return apiError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// APIError is an error response from Google.
type APIError struct {
	Status  int
	Reason  string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("YouTube API %d %s: %s", e.Status, e.Reason, e.Message)
}

func (e *APIError) Unwrap() error {
	switch {
	case e.Reason == "quotaExceeded" || e.Reason == "uploadLimitExceeded":
		return quota.ErrExceeded
	case e.Status == http.StatusUnauthorized:
		return platform.ErrReauth
	}
	return nil
}

func apiError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var g struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	e := &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(b))}
	if json.Unmarshal(b, &g) == nil && g.Error.Message != "" {
		e.Message = g.Error.Message
		if len(g.Error.Errors) > 0 {
			e.Reason = g.Error.Errors[0].Reason
		}
	}
	return e
}

// wrapTransport turns a failed token refresh into ErrReauth.
func wrapTransport(err error) error {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) && (re.ErrorCode == "invalid_grant" || re.Response != nil && re.Response.StatusCode == http.StatusBadRequest) {
		return fmt.Errorf("%w: %v", platform.ErrReauth, err)
	}
	return err
}

func num(s string) float64 {
	var f float64
	fmt.Sscan(s, &f)
	return f
}

// Temporary reports whether retrying later may work (server errors and rate limits).
func (e *APIError) Temporary() bool {
	return e.Status >= 500 || e.Status == http.StatusTooManyRequests
}
