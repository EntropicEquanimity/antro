package accounts

import (
	"context"
	"errors"
	"os"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// AppSecret returns a sealed app secret in the clear, or
// platform.ErrNotConfigured if it was never set.
func (s *Service) AppSecret(ctx context.Context, name string) ([]byte, error) {
	ct, err := s.o.Store.AppSecrets().Get(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, platform.ErrNotConfigured
	}
	if err != nil {
		return nil, err
	}
	return s.o.Vault.Open(ct)
}

// SetAppSecret seals and stores an app secret. check validates it first.
func (s *Service) SetAppSecret(ctx context.Context, name string, raw []byte, check func([]byte) error) error {
	if check != nil {
		if err := check(raw); err != nil {
			return err
		}
	}
	ct, err := s.o.Vault.Seal(raw)
	if err != nil {
		return err
	}
	if err := s.o.Store.AppSecrets().Put(ctx, name, ct); err != nil {
		return err
	}
	s.mu.Lock()
	s.sessions = map[string]*session{} // sessions hold the old client config
	s.mu.Unlock()
	return nil
}

// HasAppSecret reports whether name is set.
func (s *Service) HasAppSecret(ctx context.Context, name string) bool {
	_, err := s.o.Store.AppSecrets().Get(ctx, name)
	return err == nil
}

// ImportAppSecretFile stores the file at path as app secret name if it exists
// and the secret isn't set yet, so the person can drop the downloaded file in
// the data folder instead of pasting it. The file is left in place; returns
// true when it was imported.
func (s *Service) ImportAppSecretFile(ctx context.Context, name, path string, check func([]byte) error) (bool, error) {
	if s.HasAppSecret(ctx, name) {
		return false, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.SetAppSecret(ctx, name, b, check)
}
