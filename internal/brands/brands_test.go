package brands

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
)

func TestBrands(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Service{Store: db, Clock: clock.Real{}}
	b, err := s.Create(ctx, "  Blondie   Games ", "")
	if err != nil || b.Name != "Blondie Games" || b.Color != Palette[2] || b.SortOrder != 2 {
		t.Fatalf("%v %+v", err, b)
	}
	if _, err := s.Create(ctx, "blondie games", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate allowed: %v", err)
	}
	if _, err := s.Create(ctx, "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal("empty name allowed")
	}
	if _, err := s.Create(ctx, "X", "red"); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad color allowed")
	}
	a, err := s.Update(ctx, "brand-a", "Dev Logs", "#ff0000")
	if err != nil || a.Name != "Dev Logs" || a.Color != "#ff0000" {
		t.Fatalf("%v %+v", err, a)
	}
	if _, err := s.Update(ctx, "brand-b", "Dev Logs", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal("rename to an existing name allowed")
	}
	list, _ := db.Brands().List(ctx)
	if len(list) != 3 || list[0].Name != "Dev Logs" {
		t.Fatalf("%+v", list)
	}
}
