// Package store defines the persistence interfaces that domain code depends on.
// Implementations live in subpackages (sqlite today); services never import them.
package store

import "context"

// Store is the entry point to all repositories. New entities add a repository
// method here and a migration in the implementation.
type Store interface {
	Settings() SettingsRepo
	Ping(ctx context.Context) error
	Close() error
}

// SettingsRepo is a small key/value table for app state that isn't configuration
// (first-run flag, last sync times, UI preferences).
type SettingsRepo interface {
	Get(ctx context.Context, key string) (value string, ok bool, err error)
	Set(ctx context.Context, key, value string) error
}
