// Package uploads holds helpers shared by everything that sends files to a
// platform: tidying pasted paths, and keeping resumable upload state.
package uploads

import (
	"context"
	"log/slog"

	"github.com/EntropicEquanimity/antro/internal/store"
)

// ResumeStore adapts store.UploadSessionRepo to platform.ResumeStore.
type ResumeStore struct {
	Repo     store.UploadSessionRepo
	Platform string
	Log      *slog.Logger
}

func (s ResumeStore) Load(ctx context.Context, key string) (string, bool) {
	v, err := s.Repo.Get(ctx, key)
	return v, err == nil
}

func (s ResumeStore) Save(ctx context.Context, key, state string) {
	if err := s.Repo.Put(ctx, key, s.Platform, state); err != nil && s.Log != nil {
		s.Log.Warn("saving upload session", "key", key, "err", err)
	}
}

func (s ResumeStore) Clear(ctx context.Context, key string) { _ = s.Repo.Delete(ctx, key) }
