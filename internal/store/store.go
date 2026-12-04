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
