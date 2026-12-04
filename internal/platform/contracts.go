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

// Session is an authorised connection to one account. Client adds the
// account's credentials to every request and refreshes them as needed.
type Session struct {
	AccountID         string
	PlatformAccountID string
	Client            *http.Client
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
	Thumbnail   string     // optional image path
	ReleaseAt   *time.Time // nil = publish right away (or keep at chosen privacy)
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
}

// Publisher is implemented by platforms antro can publish to itself.
type Publisher interface {
	Validate(ctx context.Context, p Post) []Problem
	Upload(ctx context.Context, s Session, p Post, progress Progress) (Result, error)
	UpdateScheduled(ctx context.Context, s Session, p Post) error
	CancelScheduled(ctx context.Context, s Session, p Post) error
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

// HasProblems reports whether any problem blocks.
func HasProblems(ps []Problem) bool {
	for _, p := range ps {
		if p.Blocking {
			return true
		}
	}
	return false
}
