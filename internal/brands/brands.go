// Package brands manages brands: the groups that accounts, release rules and
// veto windows belong to.
package brands

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Palette is used for new brands, in order.
var Palette = []string{"#3ea6ff", "#f2b33d", "#3cc45a", "#ff5c8a", "#a78bfa", "#2dd4bf", "#fb923c", "#94a3b8"}

// ErrInvalid is returned for a bad name or color.
var ErrInvalid = errors.New("invalid brand")

// Service creates and edits brands.
type Service struct {
	Store store.Store
	Clock clock.Clock
}

func cleanName(n string) (string, error) {
	n = strings.Join(strings.Fields(n), " ")
	if n == "" || utf8.RuneCountInString(n) > 60 {
		return "", errors.Join(ErrInvalid, errors.New("a brand name needs 1 to 60 characters"))
	}
	return n, nil
}

func validColor(c string) bool {
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, r := range c[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// Create adds a brand at the end of the list. color "" picks the next palette color.
func (s Service) Create(ctx context.Context, name, color string) (store.Brand, error) {
	name, err := cleanName(name)
	if err != nil {
		return store.Brand{}, err
	}
	list, err := s.Store.Brands().List(ctx)
	if err != nil {
		return store.Brand{}, err
	}
	for _, b := range list {
		if strings.EqualFold(b.Name, name) {
			return store.Brand{}, errors.Join(ErrInvalid, errors.New("a brand with that name already exists"))
		}
	}
	if color == "" {
		color = Palette[len(list)%len(Palette)]
	} else if !validColor(color) {
		return store.Brand{}, errors.Join(ErrInvalid, errors.New("color must look like #3ea6ff"))
	}
	order := 0
	for _, b := range list {
		order = max(order, b.SortOrder+1)
	}
	b := store.Brand{ID: id.New(), Name: name, Color: color, SortOrder: order, CreatedAt: s.Clock.Now()}
	return b, s.Store.Brands().Create(ctx, b)
}

// Update renames or recolors a brand. Empty fields are left as they are.
func (s Service) Update(ctx context.Context, brandID, name, color string) (store.Brand, error) {
	b, err := s.Store.Brands().Get(ctx, brandID)
	if err != nil {
		return b, err
	}
	if name != "" {
		if b.Name, err = cleanName(name); err != nil {
			return b, err
		}
		list, err := s.Store.Brands().List(ctx)
		if err != nil {
			return b, err
		}
		for _, o := range list {
			if o.ID != b.ID && strings.EqualFold(o.Name, b.Name) {
				return b, errors.Join(ErrInvalid, errors.New("a brand with that name already exists"))
			}
		}
	}
	if color != "" {
		if !validColor(color) {
			return b, errors.Join(ErrInvalid, errors.New("color must look like #3ea6ff"))
		}
		b.Color = color
	}
	return b, s.Store.Brands().Update(ctx, b)
}

// UpdateProfile updates a brand's creative/channel profile (niche, audience, tone, languages, notes).
func (s Service) UpdateProfile(ctx context.Context, brandID string, p store.BrandProfile) (store.Brand, error) {
	b, err := s.Store.Brands().Get(ctx, brandID)
	if err != nil {
		return b, err
	}
	p.Niche = strings.TrimSpace(p.Niche)
	p.Audience = strings.TrimSpace(p.Audience)
	p.Tone = strings.TrimSpace(p.Tone)
	p.Notes = strings.TrimSpace(p.Notes)
	b.Profile = p
	return b, s.Store.Brands().Update(ctx, b)
}
