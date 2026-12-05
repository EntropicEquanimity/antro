package platform

import (
	"context"
	"errors"
	"net/http"
	"time"

	"golang.org/x/oauth2"
)

// ErrNotConfigured means the platform's app credentials (for example the
// Google OAuth client) haven't been set up yet.
var ErrNotConfigured = errors.New("platform app is not set up")

// ErrReauth means the account's sign-in is no longer valid; the person must
// connect it again.
var ErrReauth = errors.New("account needs to be connected again")

// FieldSpec describes one target field of a post.
type FieldSpec struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Kind     string   `json:"kind"` // text, textarea, bool, choice, tags, file, time
	Required bool     `json:"required,omitempty"`
	Max      int      `json:"max,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Labels   []string `json:"labels,omitempty"` // display names for Choices, same order
	Default  any      `json:"default,omitempty"`
	Help     string   `json:"help,omitempty"`
}

// AccountInfo is what a platform reports about an account it can publish to.
type AccountInfo struct {
	PlatformAccountID string
	Handle            string
	DisplayName       string
	AvatarURL         string
}

// OAuthConnector is implemented by platforms that connect accounts through an
// OAuth 2 browser sign-in. antro runs the flow (state, PKCE, loopback
// redirect, token storage); the platform supplies the client and tells antro
// which accounts the sign-in grants.
type OAuthConnector interface {
	// Provider names the OAuth app, e.g. "google". Several platforms may share one (Meta).
	Provider() string
	// OAuthConfig returns the client config without RedirectURL. ErrNotConfigured if not set up.
	OAuthConfig(ctx context.Context) (*oauth2.Config, error)
	// AuthOptions are extra options for the sign-in URL (offline access, consent prompt).
	AuthOptions() []oauth2.AuthCodeOption
	// Discover lists the accounts the signed-in client can publish to.
	Discover(ctx context.Context, client *http.Client) ([]AccountInfo, error)
}

// Grant is one account a sign-in gives access to, with the credentials antro
// keeps for it. Platforms whose sign-in hands out separate tokens per account
// (Meta: one Page token per Page) return these instead of sharing the
// sign-in's own token.
type Grant struct {
	Platform string // registry id of the account's platform, e.g. "instagram"
	Account  AccountInfo
	Token    *oauth2.Token // never refreshed; losing it means ErrReauth
}

// GrantConnector is implemented by OAuth connectors whose sign-in does not
// produce a refresh token. antro still runs the browser flow, then asks the
// platform to turn the sign-in's token into per-account grants. One sign-in may
// grant accounts of several platforms (Instagram and Facebook).
type GrantConnector interface {
	OAuthConnector
	Grants(ctx context.Context, client *http.Client, signIn *oauth2.Token) ([]Grant, error)
}

// Session is an authorised connection to one account. Client adds the
// account's credentials to every request and refreshes them as needed.
type Session struct {
	AccountID         string
	PlatformAccountID string
	Client            *http.Client
}

// MediaFile is one file of a post, with what antro knows about it.
type MediaFile struct {
	Path       string
	Video      bool
	Width      int
	Height     int
	DurationMS int64
	Bytes      int64
}

// Post is what a platform needs to publish one post. It is a plain value; the
// content and post services build it from their own records.
type Post struct {
	Key         string // stable id used for resumable upload state
	Format      Format
	Title       string
	Description string
	Tags        []string
	MediaPath   string
	Main        MediaFile   // the main file (video or single image), when there is one
	Slides      []MediaFile // carousel slides, in order
	Thumbnail   string      // optional image path
	ReleaseAt   *time.Time  // nil = publish right away (or keep at chosen privacy)
	Fields      map[string]any
	RemoteID    string // set once uploaded (for update/cancel)
}

// Problem is a validation finding. Blocking problems stop a release.
type Problem struct {
	Field    string `json:"field"`
	Message  string `json:"message"`
	Blocking bool   `json:"blocking"`
}

// Progress receives upload progress. Implementations must be cheap.
type Progress func(sent, total int64)

// ResumeStore keeps a platform's resumable upload state between attempts.
type ResumeStore interface {
	Load(ctx context.Context, key string) (state string, ok bool)
	Save(ctx context.Context, key, state string)
	Clear(ctx context.Context, key string)
}

// Result is what a successful upload or publish returns.
type Result struct {
	RemoteID  string
	Permalink string
	State     string     // platform's own state, e.g. "private (scheduled)"
	ReleaseAt *time.Time // when the platform will make it public, if it holds the release
	Warnings  []string   // things that went wrong without failing the post (e.g. thumbnail)
	// Prepared means the media is on the platform but not public yet, and
	// RemoteID is the handle Publish needs. Only app-held platforms set it
	// (see AppPublisher); antro releases the post at its release time.
	Prepared bool
}

// Publisher is implemented by platforms antro can publish to itself.
type Publisher interface {
	Validate(ctx context.Context, p Post) []Problem
	Upload(ctx context.Context, s Session, p Post, progress Progress) (Result, error)
	UpdateScheduled(ctx context.Context, s Session, p Post) error
	CancelScheduled(ctx context.Context, s Session, p Post) error
}

// AppPublisher is implemented by platforms that cannot hold a release time
// themselves (Instagram). For a post with a release time, Upload only
// prepares it (uploads the media, returns Result.Prepared with a handle in
// RemoteID); antro calls Publish when the time comes. For a post without a
// release time, Upload does everything.
type AppPublisher interface {
	Publisher
	// PrepareLead is how long before the release time antro prepares the post.
	PrepareLead() time.Duration
	Publish(ctx context.Context, s Session, p Post) (Result, error)
}

// Metric names shared across platforms.
const (
	MetricFollowers = "followers"
	MetricViews     = "views"
	MetricLikes     = "likes"
	MetricComments  = "comments"
	MetricPosts     = "posts"
)

// Snapshot is a set of metric values measured at one time.
type Snapshot struct {
	RemoteID string // "" = account-level
	At       time.Time
	Values   map[string]float64
}

// StatsSource is implemented by platforms antro can read stats from.
type StatsSource interface {
	AccountStats(ctx context.Context, s Session) (AccountInfo, Snapshot, error)
	PostStats(ctx context.Context, s Session, remoteIDs []string) ([]Snapshot, error)
}

// Metrics only some platforms report per day (stored as account-level points
// at the day's midnight UTC).
const (
	MetricViewsDay        = "views_day"
	MetricWatchMinutesDay = "watch_minutes_day"
)

// DayStats are one day's values from a platform's own report.
type DayStats struct {
	Day    time.Time // midnight UTC of the day
	Values map[string]float64
}

// DailyReporter is implemented by platforms that can report a daily history
// (YouTube Analytics), so charts have data from before antro was installed.
type DailyReporter interface {
	DailyStats(ctx context.Context, s Session, from, to time.Time) ([]DayStats, error)
}

// HasProblems reports whether any problem blocks.
func HasProblems(ps []Problem) bool {
	for _, p := range ps {
		if p.Blocking {
			return true
		}
	}
	return false
}
