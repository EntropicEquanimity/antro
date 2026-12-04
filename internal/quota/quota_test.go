package quota

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
)

type memRepo map[string]int

func (m memRepo) Get(_ context.Context, p, b, d string) (int, error) { return m[p+b+d], nil }
func (m memRepo) Add(_ context.Context, p, b, d string, n int) error { m[p+b+d] += n; return nil }

func TestSpendAndReset(t *testing.T) {
	la, _ := time.LoadLocation("America/Los_Angeles")
	// 23:30 Pacific: the day rolls over in 30 minutes.
	fc := clock.NewFake(time.Date(2026, 12, 4, 23, 30, 0, 0, la))
	m := NewMeter(memRepo{}, fc)
	m.Define("youtube", Bucket{Name: "videos.insert", Limit: 2, Reset: la})
	ctx := context.Background()
	c := Cost{Bucket: "videos.insert", Units: 1}
	for i := 0; i < 2; i++ {
		if err := m.Spend(ctx, "youtube", c); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Spend(ctx, "youtube", c); !errors.Is(err, ErrExceeded) {
		t.Fatalf("want ErrExceeded, got %v", err)
	}
	if ok, _ := m.Allows(ctx, "youtube", c); ok {
		t.Fatal("Allows should be false")
	}
	r, _ := m.Report(ctx)
	if len(r) != 1 || r[0].Used != 2 || !r[0].ResetsAt.Equal(time.Date(2026, 12, 5, 0, 0, 0, 0, la)) {
		t.Fatalf("report %+v", r)
	}
	fc.Advance(31 * time.Minute)
	if err := m.Spend(ctx, "youtube", c); err != nil {
		t.Fatalf("after reset: %v", err)
	}
	if err := m.Spend(ctx, "youtube", Cost{Bucket: "nope", Units: 1}); err == nil {
		t.Fatal("unknown bucket should fail")
	}
}
