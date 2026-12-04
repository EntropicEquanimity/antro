package uploads

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
)

type pub struct{ fail error }

func (pub) ID() string                          { return "tube" }
func (pub) Mode() platform.Mode                 { return platform.Auto }
func (pub) Capabilities() platform.Capabilities { return platform.Capabilities{} }
func (pub) Validate(_ context.Context, p platform.Post) []platform.Problem {
	if p.Title == "" {
		return []platform.Problem{{Field: "title", Message: "A title is required.", Blocking: true}}
	}
	return nil
}
func (p pub) Upload(_ context.Context, s platform.Session, post platform.Post, prog platform.Progress) (platform.Result, error) {
	prog(5, 10)
	if p.fail != nil {
		return platform.Result{}, p.fail
	}
	prog(10, 10)
	return platform.Result{RemoteID: "vid1", State: "public"}, nil
}
func (pub) UpdateScheduled(context.Context, platform.Session, platform.Post) error { return nil }
func (pub) CancelScheduled(context.Context, platform.Session, platform.Post) error { return nil }

type sessions struct{ checked error }

func (s *sessions) Session(context.Context, string) (platform.Session, store.Account, error) {
	return platform.Session{}, store.Account{DisplayName: "Dev"}, nil
}
func (s *sessions) Check(_ context.Context, _ string, err error) error { s.checked = err; return err }

func setup(t *testing.T, p pub) (*Runner, *sessions, store.Store) {
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.Accounts().Create(context.Background(), store.Account{ID: "a1", BrandID: "brand-a", Platform: "tube", Mode: "auto", Status: "connected"})
	reg := platform.NewRegistry()
	reg.Register(p)
	s := &sessions{}
	return NewRunner(context.Background(), s, reg, db, clock.Real{}, events.NewMemory(), slog.Default()), s, db
}

func wait(t *testing.T, r *Runner, id string) Job {
	for i := 0; i < 200; i++ {
		if j := r.Get(id); j.State == Done || j.State == Failed {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("upload did not finish")
	return Job{}
}

func TestRunner(t *testing.T) {
	r, _, db := setup(t, pub{})
	ctx := context.Background()
	if _, err := r.Start(ctx, "a1", platform.Post{}); !errors.As(err, new(*ErrInvalid)) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
	j, err := r.Start(ctx, "a1", platform.Post{Title: "Devlog"})
	if err != nil {
		t.Fatal(err)
	}
	j = wait(t, r, j.ID)
	if j.State != Done || j.Result.RemoteID != "vid1" || j.Sent != 10 {
		t.Fatalf("%+v", j)
	}
	acts, _ := db.Activity().List(ctx, 5)
	if len(acts) != 1 || acts[0].Verb != "uploaded" {
		t.Fatalf("%+v", acts)
	}
	if len(r.List()) != 1 {
		t.Fatal("list")
	}
}

func TestRunnerFailureIsChecked(t *testing.T) {
	r, s, _ := setup(t, pub{fail: platform.ErrReauth})
	j, err := r.Start(context.Background(), "a1", platform.Post{Title: "x"})
	if err != nil {
		t.Fatal(err)
	}
	j = wait(t, r, j.ID)
	if j.State != Failed || !errors.Is(s.checked, platform.ErrReauth) {
		t.Fatalf("%+v %v", j, s.checked)
	}
}
