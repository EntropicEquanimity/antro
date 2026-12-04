// Package quota tracks platform API quota so antro never starts work the
// platform will refuse. Each platform declares its buckets (limit per day and
// the time zone its day resets in); calls name a bucket and a cost.
package quota

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// ErrExceeded is returned when a call would go over a bucket's daily limit.
var ErrExceeded = errors.New("daily API quota used up")

// Bucket is one daily allowance.
type Bucket struct {
	Name  string // "default", "videos.insert", ...
	Limit int    // units per day
	Reset *time.Location
}

// Cost is what one call spends.
type Cost struct {
	Bucket string
	Units  int
}

// Spender is what platform modules use: check and record in one step.
type Spender interface {
	Spend(ctx context.Context, platform string, c Cost) error
}

// Usage is a bucket's state today.
type Usage struct {
	Platform, Bucket string
	Used, Limit      int
	ResetsAt         time.Time
}

// Meter implements Spender over a store.UsageRepo.
type Meter struct {
	repo    store.UsageRepo
	clock   clock.Clock
	mu      sync.Mutex
	buckets map[string]map[string]Bucket // platform -> bucket name -> bucket
}

// NewMeter returns a meter with no buckets; platforms call Define.
func NewMeter(repo store.UsageRepo, c clock.Clock) *Meter {
	return &Meter{repo: repo, clock: c, buckets: map[string]map[string]Bucket{}}
}

// Define registers a platform's buckets.
func (m *Meter) Define(platform string, bs ...Bucket) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.buckets[platform] == nil {
		m.buckets[platform] = map[string]Bucket{}
	}
	for _, b := range bs {
		if b.Reset == nil {
			b.Reset = time.UTC
		}
		m.buckets[platform][b.Name] = b
	}
}

func (m *Meter) bucket(platform, name string) (Bucket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.buckets[platform][name]
	if !ok {
		return b, fmt.Errorf("quota: unknown bucket %s/%s", platform, name)
	}
	return b, nil
}

func (m *Meter) day(b Bucket) string { return m.clock.Now().In(b.Reset).Format("2006-01-02") }

// Spend records c if it fits today's limit, else returns ErrExceeded. It
// serialises spends so two uploads can't both take the last unit.
func (m *Meter) Spend(ctx context.Context, platform string, c Cost) error {
	b, err := m.bucket(platform, c.Bucket)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	day := m.day(b)
	used, err := m.repo.Get(ctx, platform, b.Name, day)
	if err != nil {
		return err
	}
	if used+c.Units > b.Limit {
		return fmt.Errorf("%w: %s %s needs %d, %d of %d left until %s", ErrExceeded, platform, b.Name, c.Units, b.Limit-used, b.Limit, m.resetsAt(b).Format(time.RFC3339))
	}
	return m.repo.Add(ctx, platform, b.Name, day, c.Units)
}

// Allows reports whether c would fit right now, without spending.
func (m *Meter) Allows(ctx context.Context, platform string, c Cost) (bool, error) {
	b, err := m.bucket(platform, c.Bucket)
	if err != nil {
		return false, err
	}
	used, err := m.repo.Get(ctx, platform, b.Name, m.day(b))
	return used+c.Units <= b.Limit, err
}

// Report lists every bucket's usage today.
func (m *Meter) Report(ctx context.Context) ([]Usage, error) {
	m.mu.Lock()
	var all []Bucket
	var plats []string
	for p, bs := range m.buckets {
		for _, b := range bs {
			all = append(all, b)
			plats = append(plats, p)
		}
	}
	m.mu.Unlock()
	out := make([]Usage, 0, len(all))
	for i, b := range all {
		used, err := m.repo.Get(ctx, plats[i], b.Name, m.day(b))
		if err != nil {
			return nil, err
		}
		out = append(out, Usage{Platform: plats[i], Bucket: b.Name, Used: used, Limit: b.Limit, ResetsAt: m.resetsAt(b)})
	}
	sortUsage(out)
	return out, nil
}

func (m *Meter) resetsAt(b Bucket) time.Time {
	now := m.clock.Now().In(b.Reset)
	y, mo, d := now.Date()
	return time.Date(y, mo, d+1, 0, 0, 0, 0, b.Reset)
}

func sortUsage(u []Usage) {
	for i := 1; i < len(u); i++ {
		for j := i; j > 0 && (u[j].Platform+u[j].Bucket) < (u[j-1].Platform+u[j-1].Bucket); j-- {
			u[j], u[j-1] = u[j-1], u[j]
		}
	}
}
