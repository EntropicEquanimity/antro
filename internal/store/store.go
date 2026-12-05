// Package store defines the persistence interfaces that domain code depends on.
// Implementations live in subpackages (sqlite today); services never import them.
package store

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a row doesn't exist.
var ErrNotFound = errors.New("not found")

// Store is the entry point to all repositories. New entities add a repository
// method here and a migration in the implementation.
type Store interface {
	Settings() SettingsRepo
	Brands() BrandRepo
	Accounts() AccountRepo
	Credentials() CredentialRepo
	AppSecrets() AppSecretRepo
	Usage() UsageRepo
	UploadSessions() UploadSessionRepo
	Stats() StatsRepo
	Activity() ActivityRepo
	Content() ContentRepo
	Media() MediaRepo
	Posts() PostRepo
	PostEvents() PostEventRepo
	Ping(ctx context.Context) error
	Close() error
}

// SettingsRepo is a small key/value table for app state that isn't configuration
// (first-run flag, last sync times, UI preferences).
type SettingsRepo interface {
	Get(ctx context.Context, key string) (value string, ok bool, err error)
	Set(ctx context.Context, key, value string) error
}

// Brand groups one account per platform.
type Brand struct {
	ID, Name, Color string
	SortOrder       int
	CreatedAt       time.Time
}

// BrandRepo stores brands.
type BrandRepo interface {
	List(ctx context.Context) ([]Brand, error)
	Get(ctx context.Context, id string) (Brand, error)
	Create(ctx context.Context, b Brand) error
	Update(ctx context.Context, b Brand) error
}

// Account statuses.
const (
	StatusConnected    = "connected"
	StatusNeedsReauth  = "needs_reauth"
	StatusNotConnected = "not_connected"
	StatusDisabled     = "disabled"
)

// Account is one platform account belonging to a brand.
type Account struct {
	ID, BrandID, Platform          string
	Handle, DisplayName, AvatarURL string
	PlatformAccountID              string
	Mode, Status                   string
	ConnectedAt, LastSyncAt        *time.Time
}

// AccountRepo stores accounts.
type AccountRepo interface {
	List(ctx context.Context) ([]Account, error)
	Get(ctx context.Context, id string) (Account, error)
	// FindByPlatformID finds the account for a platform's own account id.
	FindByPlatformID(ctx context.Context, platform, platformAccountID string) (Account, error)
	Create(ctx context.Context, a Account) error
	Update(ctx context.Context, a Account) error
	Delete(ctx context.Context, id string) error
}

// Credential is a sealed secret for an account (the vault encrypts it before
// it reaches the store).
type Credential struct {
	AccountID, Kind string
	Ciphertext      []byte
	ExpiresAt       *time.Time
	Scopes          string
	UpdatedAt       time.Time
}

// CredentialRepo stores sealed credentials.
type CredentialRepo interface {
	Get(ctx context.Context, accountID, kind string) (Credential, error)
	Put(ctx context.Context, c Credential) error
	DeleteAll(ctx context.Context, accountID string) error
}

// AppSecretRepo stores sealed app-level secrets (OAuth client ids and secrets).
type AppSecretRepo interface {
	Get(ctx context.Context, name string) (ciphertext []byte, err error)
	Put(ctx context.Context, name string, ciphertext []byte) error
	Delete(ctx context.Context, name string) error
}

// UsageRepo counts API quota units per platform bucket per day.
type UsageRepo interface {
	Get(ctx context.Context, platform, bucket, day string) (int, error)
	Add(ctx context.Context, platform, bucket, day string, units int) error
}

// UploadSessionRepo keeps resumable upload state.
type UploadSessionRepo interface {
	Get(ctx context.Context, key string) (state string, err error)
	Put(ctx context.Context, key, platform, state string) error
	Delete(ctx context.Context, key string) error
}

// StatPoint is one measured value.
type StatPoint struct {
	AccountID, RemoteID, Metric string
	At                          time.Time
	Value                       float64
}

// StatsRepo stores stat snapshots.
type StatsRepo interface {
	Add(ctx context.Context, points []StatPoint) error
	// Latest returns the newest value of each metric for an account (remoteID "" = account-level).
	Latest(ctx context.Context, accountID, remoteID string) (map[string]StatPoint, error)
}

// Activity is one line in the activity log.
type Activity struct {
	ID                                string
	At                                time.Time
	Actor, Verb, ObjectType, ObjectID string
	Message                           string
}

// ActivityRepo stores the activity log.
type ActivityRepo interface {
	Add(ctx context.Context, a Activity) error
	List(ctx context.Context, limit int) ([]Activity, error)
}

// ContentItem is one thing the person wants to release: a long video, a
// Short or a carousel, with its base metadata. Posts send it to accounts.
type ContentItem struct {
	ID, Kind, Title, Description string
	Tags                         []string
	BrandID                      string // "" = no brand
	Notes, CreatedBy             string
	SourceRef                    string // where an agent made it, e.g. "studio:<project id>"
	CreatedAt, UpdatedAt         time.Time
}

// ContentFilter narrows a content list. Zero values match everything.
type ContentFilter struct {
	Kind      string
	BrandID   string
	Query     string // matches title or description
	SourceRef string
	Limit     int
}

// ContentRepo stores content items.
type ContentRepo interface {
	List(ctx context.Context, f ContentFilter) ([]ContentItem, error)
	Get(ctx context.Context, id string) (ContentItem, error)
	Create(ctx context.Context, c ContentItem) error
	Update(ctx context.Context, c ContentItem) error
	Delete(ctx context.Context, id string) error
}

// Media roles.
const (
	RoleMain      = "main"
	RoleThumbnail = "thumbnail"
	RoleSlide     = "carousel_slide"
)

// Media is one file of a content item, kept in antro's media library.
type Media struct {
	ID, ItemID     string
	Position       int
	Path, Filename string
	Bytes          int64
	SHA256, Mime   string
	Width, Height  int
	DurationMS     int64
	Role           string
	CreatedAt      time.Time
}

// MediaRepo stores media records (the files live in the media library).
type MediaRepo interface {
	ListByItem(ctx context.Context, itemID string) ([]Media, error)
	Get(ctx context.Context, id string) (Media, error)
	Add(ctx context.Context, m Media) error
	Delete(ctx context.Context, id string) error
}

// Post is one content item going to one account.
type Post struct {
	ID, ItemID, AccountID string
	State, ScheduleMode   string
	ReleaseAt             *time.Time
	Title, Caption        string         // "" = inherit from the item
	Settings              map[string]any // platform target fields
	PlatformPostID        string
	Permalink             string
	RemoteState           string
	Error                 string
	Attempts              int
	NextAttemptAt         *time.Time
	ConfirmedAt           *time.Time
	ConfirmedBy           string
	PublishedAt           *time.Time
	CreatedBy             string
	CreatedAt, UpdatedAt  time.Time
	SubmittedBy           string
	SubmittedAt           *time.Time
	AutoApproveAt         *time.Time
	VetoNote, Rationale   string
}

// PostFilter narrows a post list. Zero values match everything.
type PostFilter struct {
	ItemID    string
	AccountID string
	States    []string
	From, To  *time.Time // release_at range
	Limit     int
}

// PostRepo stores posts.
type PostRepo interface {
	List(ctx context.Context, f PostFilter) ([]Post, error)
	Get(ctx context.Context, id string) (Post, error)
	Create(ctx context.Context, p Post) error
	Update(ctx context.Context, p Post) error
	Delete(ctx context.Context, id string) error
	CountByAccount(ctx context.Context, accountID string) (int, error)
}

// PostEvent is one line in a post's timeline.
type PostEvent struct {
	ID, PostID       string
	At               time.Time
	FromState, State string
	Actor, Message   string
}

// PostEventRepo stores post timelines.
type PostEventRepo interface {
	Add(ctx context.Context, e PostEvent) error
	List(ctx context.Context, postID string) ([]PostEvent, error)
}
