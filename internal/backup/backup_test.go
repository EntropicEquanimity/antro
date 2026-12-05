package backup

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
)

func svc(t *testing.T, fc *clock.Fake) *Service {
	return &Service{Dir: t.TempDir(), Clock: fc, Log: slog.Default(), Copy: func(_ context.Context, p string) error {
		return os.WriteFile(p, []byte("db"), 0o600)
	}}
}

func TestDailyDueOncePerDayAndPrunesToSeven(t *testing.T) {
	fc := clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	s := svc(t, fc)
	if !s.Due() {
		t.Fatal("first copy is due")
	}
	for i := 0; i < 10; i++ {
		if !s.Due() {
			t.Fatalf("day %d should be due", i)
		}
		if _, err := s.Now(context.Background(), Daily); err != nil {
			t.Fatal(err)
		}
		if s.Due() {
			t.Fatal("not due again straight away")
		}
		fc.Advance(25 * time.Hour)
	}
	if n := len(s.List()); n != 7 {
		t.Fatalf("kept %d daily copies, want 7", n)
	}
}

func TestManualAndUpdateCopiesAreNotPruned(t *testing.T) {
	fc := clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	s := svc(t, fc)
	_ = os.WriteFile(s.Dir+"/pre-v1.db", []byte("x"), 0o600)
	_ = os.Chtimes(s.Dir+"/pre-v1.db", fc.Now().Add(-time.Hour), fc.Now().Add(-time.Hour))
	for i := 0; i < 9; i++ {
		s.Now(context.Background(), Manual)
		fc.Advance(time.Minute)
	}
	if n := len(s.List()); n != 10 {
		t.Fatalf("got %d, want 10 (manual and pre-update copies stay)", n)
	}
	if it := s.List(); it[len(it)-1].Kind != Update {
		t.Fatalf("pre-update copy should list as %q", Update)
	}
}
