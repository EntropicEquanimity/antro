// Package backup keeps copies of antro's database (docs/SPEC.md §15): one a
// day, the newest seven kept, plus one on demand. Copies made before an
// update (pre-*.db) live in the same folder and are never deleted here.
package backup

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
)

// Kinds, as file name prefixes.
const (
	Daily  = "daily"
	Manual = "manual"
	Update = "pre" // made by the updater; named pre-<version>.db
)

const stamp = "20060102T150405Z"

// Item is one copy on disk.
type Item struct {
	Name  string    `json:"name"`
	Kind  string    `json:"kind"`
	At    time.Time `json:"at"`
	Bytes int64     `json:"bytes"`
	Path  string    `json:"-"`
}

// Service makes and prunes copies.
type Service struct {
	Dir    string
	Keep   int // daily copies kept; default 7
	Clock  clock.Clock
	Copy   func(ctx context.Context, path string) error // writes a consistent copy of the database
	Log    *slog.Logger
	OnFail func(err error) // called when a scheduled copy fails
}

func (s *Service) keep() int {
	if s.Keep <= 0 {
		return 7
	}
	return s.Keep
}

// List returns the copies, newest first.
func (s *Service) List() []Item {
	ents, _ := os.ReadDir(s.Dir)
	var out []Item
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		it := Item{Name: n, Kind: Update, At: info.ModTime(), Bytes: info.Size(), Path: filepath.Join(s.Dir, n)}
		for _, k := range []string{Daily, Manual} {
			if rest, ok := strings.CutPrefix(n, k+"-"); ok {
				if t, err := time.Parse(stamp, strings.TrimSuffix(rest, ".db")); err == nil {
					it.Kind, it.At = k, t
				}
			}
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// Now makes a copy of the given kind (Daily or Manual).
func (s *Service) Now(ctx context.Context, kind string) (Item, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Item{}, err
	}
	at := s.Clock.Now().UTC()
	name := kind + "-" + at.Format(stamp) + ".db"
	path := filepath.Join(s.Dir, name)
	if err := s.Copy(ctx, path); err != nil {
		_ = os.Remove(path)
		return Item{}, fmt.Errorf("backing up the database: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return Item{}, err
	}
	s.prune()
	return Item{Name: name, Kind: kind, At: at, Bytes: info.Size(), Path: path}, nil
}

// prune deletes daily copies beyond the newest Keep.
func (s *Service) prune() {
	n := 0
	for _, it := range s.List() {
		if it.Kind != Daily {
			continue
		}
		if n++; n > s.keep() {
			_ = os.Remove(it.Path)
		}
	}
}

// Due reports whether no daily or manual copy exists from the last 24 hours.
func (s *Service) Due() bool {
	cut := s.Clock.Now().Add(-24 * time.Hour)
	for _, it := range s.List() {
		if (it.Kind == Daily || it.Kind == Manual) && it.At.After(cut) {
			return false
		}
	}
	return true
}

// Run checks every hour (and at once) and makes a daily copy when one is due.
// It returns when ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		if s.Due() {
			if _, err := s.Now(ctx, Daily); err != nil && ctx.Err() == nil {
				s.Log.Warn("daily backup failed", "err", err)
				if s.OnFail != nil {
					s.OnFail(err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}
