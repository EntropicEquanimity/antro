package accounts

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// NormalizeHandle turns what a person pastes (a handle, "@handle" or the
// address of the profile) into the bare handle.
func NormalizeHandle(in string) string {
	h := strings.TrimSpace(in)
	if strings.Contains(h, "://") || strings.Contains(h, "/") {
		raw := h
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		if u, err := url.Parse(raw); err == nil {
			h = strings.Trim(u.Path, "/")
			if i := strings.Index(h, "/"); i >= 0 {
				h = h[:i]
			}
		}
	}
	return strings.TrimLeft(h, "@")
}

// AddManual adds an account on a manual platform (X, TikTok): nothing to sign
// in to, antro only needs to know whose it is. A brand has one account per
// platform; adding one the brand dropped earlier brings it back.
func (s *Service) AddManual(ctx context.Context, platformID, brandID, handle, displayName string) (store.Account, error) {
	p, ok := s.o.Platforms.Get(platformID)
	if !ok {
		return store.Account{}, fmt.Errorf("unknown platform %q", platformID)
	}
	if p.Mode() != platform.Manual {
		return store.Account{}, errors.New(p.Capabilities().Name + " connects with a sign-in, not by typing its handle")
	}
	h := NormalizeHandle(handle)
	if h == "" || strings.ContainsAny(h, " \t?#") {
		return store.Account{}, errors.New("enter the account's handle, like @EntropyMakes, or paste its profile address")
	}
	if _, err := s.o.Store.Brands().Get(ctx, brandID); err != nil {
		return store.Account{}, errors.New("choose a brand for this account")
	}
	all, err := s.o.Store.Accounts().List(ctx)
	if err != nil {
		return store.Account{}, err
	}
	var a store.Account
	found := false
	for _, e := range all {
		if e.BrandID == brandID && e.Platform == platformID {
			if e.Status == store.StatusConnected {
				return e, fmt.Errorf("this brand already has a %s account (%s)", p.Capabilities().Name, e.Handle)
			}
			a, found = e, true
		}
	}
	pid := strings.ToLower(h)
	if !found {
		if e, err := s.o.Store.Accounts().FindByPlatformID(ctx, platformID, pid); err == nil {
			return e, fmt.Errorf("%s is already added to another brand", "@"+h)
		} else if !errors.Is(err, store.ErrNotFound) {
			return store.Account{}, err
		}
		a = store.Account{ID: id.New(), BrandID: brandID, Platform: platformID}
	}
	now := s.o.Clock.Now()
	a.PlatformAccountID, a.Handle, a.Mode = pid, "@"+h, string(platform.Manual)
	a.DisplayName = strings.TrimSpace(displayName)
	if a.DisplayName == "" {
		a.DisplayName = "@" + h
	}
	a.Status, a.ConnectedAt = store.StatusConnected, &now
	if found {
		err = s.o.Store.Accounts().Update(ctx, a)
	} else {
		err = s.o.Store.Accounts().Create(ctx, a)
	}
	if err != nil {
		return store.Account{}, err
	}
	s.log(ctx, "person", "connected", a, "added "+p.Capabilities().Name+" account "+a.Handle)
	return a, nil
}
